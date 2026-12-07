// Command kindlettyd rewrites ttyd's web page so it can run in the Kindle's
// old Chromium-based browser.
//
// ttyd 1.7.7's page is one HTML file with a single inline script that needs
// ES2020 syntax (optional chaining, nullish coalescing), which older Chromium
// cannot parse, leaving a blank page. kindlettyd:
//
//   - gets the page from a running ttyd (or from a file),
//   - lowers the script's syntax with esbuild (-target, default chrome66),
//   - injects a small ES5 script at the top of <head> that polyfills
//     globalThis and queueMicrotask and, unless -diag=false, reports errors
//     and the browser's feature level as GET /__kindle/... requests, which
//     ttyd prints in its own log.
//
// Then serve the result with ttyd's -I option:
//
//	kindlettyd -url http://127.0.0.1:7681/ -o ttyd-kindle.html
//	ttyd -I ttyd-kindle.html -W -O -t rendererType=canvas -t cursorBlink=false bash
//
// esbuild must be on PATH (or given with -esbuild):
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
)

//go:embed head.html
var headSnippet string

const (
	headTag     = "<head>"
	scriptOpen  = `<script type="text/javascript">`
	scriptClose = "</script>"
	maxPageSize = 16 << 20
)

func main() {
	var (
		url     = flag.String("url", "http://127.0.0.1:7681/", "URL of a running ttyd's page")
		in      = flag.String("in", "", "read the page from this file instead of -url")
		out     = flag.String("o", "ttyd-kindle.html", "output file, for ttyd -I")
		target  = flag.String("target", "chrome66", "esbuild target to lower the script to")
		lower   = flag.Bool("lower", true, "lower the script's syntax; -lower=false only injects the head script")
		diag    = flag.Bool("diag", true, "include the diagnostics reporter (polyfills are always included)")
		esbuild = flag.String("esbuild", "esbuild", "path to the esbuild binary")
	)
	flag.Parse()

	if err := run(*url, *in, *out, *target, *esbuild, *lower, *diag); err != nil {
		fmt.Fprintln(os.Stderr, "kindlettyd:", err)
		os.Exit(1)
	}
}

func run(url, in, out, target, esbuild string, lower, diag bool) error {
	page, err := readPage(url, in)
	if err != nil {
		return err
	}

	result, err := rewrite(page, headScript(diag), func(js string) (string, error) {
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
	fmt.Fprintf(os.Stderr, "kindlettyd: wrote %s (%d bytes, lower=%v target=%s diag=%v)\n",
		out, len(result), lower, target, diag)
	fmt.Fprintf(os.Stderr, "next: ttyd -I %s -W -O -t rendererType=canvas -t cursorBlink=false bash\n", out)
	return nil
}

func headScript(diag bool) string {
	if diag {
		return headSnippet
	}
	return strings.Replace(headSnippet, "/*DIAG*/true", "false", 1)
}

func readPage(url, in string) (string, error) {
	var r io.Reader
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
	if strings.Contains(page, "/__kindle/") {
		return "", errors.New("page was already rewritten by kindlettyd; use ttyd's own page as input")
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
	tmp, err := os.CreateTemp(filepath.Dir(name), ".kindlettyd-*")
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
