// Copyright 2026 The Inktty Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Command inktty rewrites ttyd's web page for e-ink e-reader browsers that
// have no physical keyboard, such as the one on the Kindle Scribe 3.
//
// ttyd 1.7.7's page is one HTML file with a single inline script. The Kindle
// Scribe 3 browser (Chrome 122 or newer by feature checks) has no
// WebAssembly, and xterm's image addon, bundled in that script, reads the
// global WebAssembly while the bundle loads, so the script dies and the page
// stays blank. inktty:
//
//   - takes ttyd 1.7.7's page, which is built in (internal/ttyd), or gets
//     a page from a running ttyd or from a file,
//   - with -lower, lowers the script's syntax with esbuild (-target, default
//     chrome66), for browsers older than the ES2020 the bundle needs; the
//     Kindle Scribe 3 does not need it,
//   - injects a small ES5 script at the top of <head> that polyfills
//     globalThis and queueMicrotask, stubs WebAssembly (see head.html) and,
//     unless -diag=false, reports errors and the browser's feature level as
//     GET /__inktty/... requests, which ttyd prints in its own log,
//   - unless -toolbar=false, injects a second ES5 script (toolbar.js) that
//     adds a bar with keys the on-screen keyboard lacks (Esc, Shift+Tab,
//     Tab, arrows, Ctrl-C, Enter) and terminal tabs.
//
// "inktty serve" is inktty's own port of ttyd's server, which takes the
// same options (see internal/ttyd; Linux only). Without -I it serves the
// built-in page, rewritten with the default flags, so it needs no file.
// Unlike ttyd, it sends client options for e-ink by default, such as a
// black on white theme and no cursor blink; -t replaces any of them, and
// --eink=false drops them. serve.sh runs it so, where -W makes the shell
// writable and -O refuses WebSockets from other sites' pages:
//
//	inktty serve -W -O bash
//
// To serve a page rewritten with other flags, or with ttyd, write it to a
// file and use -I:
//
//	inktty -diag=false -o inktty.html
//	inktty serve -I inktty.html -W -O bash
//	ttyd -I inktty.html -W -O bash
//
// ttyd needs the e-ink client options as -t options, which
// INKTTY_SERVER=ttyd ./serve.sh passes.
//
// Run "inktty serve -h" for its options. With --auth it requires a login
// with a passphrase, which "inktty passwd <file>" makes, for remote access
// behind a proxy such as Tailscale Funnel (see auth.go and README.md).
//
// With -lower, esbuild must be on PATH (or given with -esbuild):
//
//	go install github.com/evanw/esbuild/cmd/esbuild@v0.25.12
package main

import (
	"bytes"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"modernc.org/inktty/internal/ttyd"
)

var (
	//go:embed head.html
	headSnippet string

	//go:embed toolbar.js
	toolbarJS string
)

const (
	headTag     = "<head>"
	scriptOpen  = `<script type="text/javascript">`
	scriptClose = "</script>"
	maxPageSize = 16 << 20

	// reportPath is the path prefix of the head script's reports. A page
	// that contains it was already rewritten.
	reportPath = "/__inktty/"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "serve" {
		os.Exit(serveMain(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "passwd" {
		os.Exit(passwdMain(os.Args[2:]))
	}

	var (
		url     = flag.String("url", "", "get the page from a running ttyd at this URL, such as http://127.0.0.1:7681/, instead of the built-in one")
		in      = flag.String("in", "", "read the page from this file instead of the built-in one")
		out     = flag.String("o", "inktty.html", "output file, for ttyd -I")
		target  = flag.String("target", "chrome66", "esbuild target to lower the script to")
		lower   = flag.Bool("lower", false, "lower the script's syntax with esbuild to -target (for browsers older than ES2020)")
		diag    = flag.Bool("diag", true, "include the diagnostics reporter (polyfills are always included)")
		toolbar = flag.Bool("toolbar", true, "include the key and tab bar")
		esbuild = flag.String("esbuild", "esbuild", "path to the esbuild binary")
	)
	flag.Parse()

	if err := run(*url, *in, *out, *target, *esbuild, *lower, *diag, *toolbar); err != nil {
		fmt.Fprintln(os.Stderr, "inktty:", err)
		os.Exit(1)
	}
}

func run(url, in, out, target, esbuild string, lower, diag, toolbar bool) error {
	page, err := readPage(url, in)
	if err != nil {
		return err
	}

	result, err := rewrite(page, headScript(diag, toolbar), func(js string) (string, error) {
		if !lower {
			return js, nil
		}
		return lowerJS(esbuild, target, js)
	})
	if err != nil {
		return err
	}

	if err := writeFile(out, result); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "inktty: wrote %s (%d bytes, lower=%v diag=%v toolbar=%v)\n",
		out, len(result), lower, diag, toolbar)
	fmt.Fprintf(os.Stderr, "next: serve it with inktty serve -I %s -W bash, or ttyd -I %s -W bash\n", out, out)
	return nil
}

// headScript returns what rewrite inserts after <head>: head.html, with the
// reporter disabled unless diag, followed by toolbar.js if toolbar.
func headScript(diag, toolbar bool) string {
	s := headSnippet
	if !diag {
		s = strings.Replace(s, "/*DIAG*/true", "false", 1)
	}
	if toolbar {
		s += "<script>\n" + toolbarJS + "</script>\n"
	}
	return s
}

// builtinPage returns ttyd's page, built in, rewritten with the default
// flags: what "inktty serve" serves without -I.
func builtinPage() (string, error) {
	return rewrite(ttyd.Page, headScript(true, true), func(js string) (string, error) { return js, nil })
}

// readPage returns the page from the file in, from a ttyd at url, or, if
// both are empty, ttyd's page built into inktty.
func readPage(url, in string) (string, error) {
	var r io.Reader
	switch {
	case in != "" && url != "":
		return "", errors.New("use -in or -url, not both")
	case in == "" && url == "":
		return ttyd.Page, nil
	}
	if in != "" {
		f, err := os.Open(in)
		if err != nil {
			return "", err
		}
		defer f.Close()
		r = f
	} else {
		client := &http.Client{Timeout: 30 * time.Second}
		// Go's transport asks for gzip and decompresses transparently.
		resp, err := client.Get(url)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("GET %s: %s", url, resp.Status)
		}
		r = resp.Body
	}

	b, err := io.ReadAll(io.LimitReader(r, maxPageSize+1))
	if err != nil {
		return "", err
	}
	if len(b) > maxPageSize {
		return "", fmt.Errorf("page larger than %d bytes", maxPageSize)
	}
	return string(b), nil
}

// rewrite inserts head right after <head> and replaces the body of the
// page's single inline script with transform(script).
func rewrite(page, head string, transform func(string) (string, error)) (string, error) {
	if n := strings.Count(page, headTag); n != 1 {
		return "", fmt.Errorf("expected exactly one %s in the page, found %d", headTag, n)
	}
	if n := strings.Count(page, scriptOpen); n != 1 {
		return "", fmt.Errorf("expected exactly one %s in the page, found %d", scriptOpen, n)
	}
	if strings.Contains(page, reportPath) {
		return "", errors.New("page was already rewritten by inktty; use ttyd's own page as input")
	}

	headEnd := strings.Index(page, headTag) + len(headTag)
	jsStart := strings.Index(page, scriptOpen) + len(scriptOpen)
	if jsStart < headEnd {
		return "", errors.New("inline script found before <head>")
	}
	n := strings.Index(page[jsStart:], scriptClose)
	if n < 0 {
		return "", errors.New("inline script is not closed")
	}
	jsEnd := jsStart + n

	js, err := transform(page[jsStart:jsEnd])
	if err != nil {
		return "", err
	}
	// The browser would end the script at the first "</script".
	if strings.Contains(strings.ToLower(js), "</script") {
		return "", errors.New(`transformed script contains "</script"`)
	}

	var b strings.Builder
	b.Grow(len(page) + len(head) + len(js))
	b.WriteString(page[:headEnd])
	b.WriteString(head)
	b.WriteString(page[headEnd:jsStart])
	b.WriteString(js)
	b.WriteString(page[jsEnd:])
	return b.String(), nil
}

func lowerJS(esbuild, target, js string) (string, error) {
	cmd := exec.Command(esbuild, "--loader=js", "--target="+target, "--minify", "--log-level=warning")
	cmd.Stdin = strings.NewReader(js)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("esbuild: %v\n%s", err, stderr.String())
	}
	if stderr.Len() > 0 {
		fmt.Fprintf(os.Stderr, "esbuild warnings:\n%s", stderr.String())
	}
	return strings.TrimRight(stdout.String(), "\n"), nil
}

func writeFile(name, data string) error {
	tmp, err := os.CreateTemp(filepath.Dir(name), ".inktty-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.WriteString(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), name)
}
