// Copyright 2026 The Inktty Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"modernc.org/inktty/internal/ttyd"
)

func upper(js string) (string, error) { return strings.ToUpper(js), nil }

func same(js string) (string, error) { return js, nil }

func TestRewrite(t *testing.T) {
	page := `<!DOCTYPE html><html><head><title>t</title></head><body><script type="text/javascript">a?.b</script></body></html>`
	got, err := rewrite(page, "<!--H-->", upper)
	if err != nil {
		t.Fatal(err)
	}
	want := `<!DOCTYPE html><html><head><!--H--><title>t</title></head><body><script type="text/javascript">A?.B</script></body></html>`
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestRewriteErrors(t *testing.T) {
	ok := `<head></head><script type="text/javascript">x</script>`
	tests := []struct {
		name, page string
		transform  func(string) (string, error)
		wantErr    string
	}{
		{"no head", `<script type="text/javascript">x</script>`, upper, "exactly one <head>"},
		{"two heads", `<head><head>` + ok[6:], upper, "exactly one <head>"},
		{"no script", `<head></head>`, upper, "exactly one <script"},
		{"two scripts", ok + `<script type="text/javascript">y</script>`, upper, "exactly one <script"},
		{"unclosed", `<head></head><script type="text/javascript">x`, upper, "not closed"},
		{"script before head", `<script type="text/javascript">x</script><head>`, upper, "before <head>"},
		{"already rewritten", strings.Replace(ok, ">x<", ">'"+reportPath+"'<", 1), upper, "already rewritten"},
		{"closing tag in output", ok, func(string) (string, error) { return "'</SCRIPT>'", nil }, "</script"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := rewrite(tt.page, "", tt.transform)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
			}
		})
	}
}

// Every combination of the flags must leave reportPath in the output, or a
// rewritten page could be rewritten again.
func TestRewriteTwiceRefused(t *testing.T) {
	page := `<html><head></head><body><script type="text/javascript">x</script></body></html>`
	for _, diag := range []bool{false, true} {
		for _, toolbar := range []bool{false, true} {
			out, err := rewrite(page, headScript(diag, toolbar), same)
			if err != nil {
				t.Fatalf("diag=%v toolbar=%v: %v", diag, toolbar, err)
			}
			if _, err := rewrite(out, headScript(diag, toolbar), same); err == nil || !strings.Contains(err.Error(), "already rewritten") {
				t.Fatalf("diag=%v toolbar=%v: second rewrite: err = %v", diag, toolbar, err)
			}
		}
	}
}

func TestHeadScriptDiagToggle(t *testing.T) {
	if !strings.Contains(headScript(true, false), "var diag = /*DIAG*/true;") {
		t.Fatal("diag=true snippet lost its marker")
	}
	off := headScript(false, false)
	if !strings.Contains(off, "var diag = false;") {
		t.Fatal("diag=false did not disable the reporter")
	}
	for _, s := range []string{"window.globalThis = window", "window.queueMicrotask = function", "window.WebAssembly = {"} {
		if !strings.Contains(off, s) {
			t.Fatalf("polyfill %q missing with diag=false", s)
		}
	}
}

func TestHeadScriptToolbarToggle(t *testing.T) {
	const marker = "bar.id = 'inktty-bar';"
	if !strings.Contains(toolbarJS, marker) {
		t.Fatalf("toolbar.js lost %q", marker)
	}
	if s := headScript(true, true); !strings.Contains(s, marker) || !strings.HasPrefix(s, headSnippet) {
		t.Fatal("toolbar=true: toolbar.js missing or head.html not first")
	}
	if strings.Contains(headScript(true, false), marker) {
		t.Fatal("toolbar=false still has the toolbar")
	}
}

// scripts returns the JavaScript of head.html and toolbar.js.
func scripts(t *testing.T) map[string]string {
	t.Helper()
	const open, close = "<script>", "</script>"
	h := strings.TrimSpace(headSnippet)
	if !strings.HasPrefix(h, open) || !strings.HasSuffix(h, close) || strings.Count(h, open) != 1 {
		t.Fatalf("head.html must be exactly one %s...%s block", open, close)
	}
	return map[string]string{
		"head.html":  h[len(open) : len(h)-len(close)],
		"toolbar.js": toolbarJS,
	}
}

// The HTML parser must see each injected script as plain script data: no
// end tag inside, and no "<!--" or "<script", which switch it to the
// escaped states.
func TestScriptsHTMLSafe(t *testing.T) {
	for name, js := range scripts(t) {
		l := strings.ToLower(js)
		for _, bad := range []string{"</script", "<!--", "<script"} {
			if strings.Contains(l, bad) {
				t.Errorf("%s contains %q", name, bad)
			}
		}
	}
}

// The injected scripts must parse as ES5, to run in browsers that cannot
// parse ttyd's bundle. Needs node with the acorn module (Debian: node-acorn).
func TestScriptsES5(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not found")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := exec.CommandContext(ctx, node, "-e", "require('acorn')").Run(); err != nil {
		t.Skip("node has no acorn module")
	}
	b, err := json.Marshal(scripts(t))
	if err != nil {
		t.Fatal(err)
	}
	const prog = `
const acorn = require('acorn');
const srcs = JSON.parse(require('fs').readFileSync(0, 'utf8'));
let bad = 0;
for (const [name, src] of Object.entries(srcs)) {
	try {
		acorn.parse(src, {ecmaVersion: 5, sourceType: 'script'});
	} catch (e) {
		console.log(name + ': ' + e.message);
		bad++;
	}
}
process.exit(bad ? 1 : 0);
`
	cmd := exec.CommandContext(ctx, node, "-e", prog)
	cmd.Stdin = strings.NewReader(string(b))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("not ES5: %v\n%s", err, out)
	}
}

// The built-in page is ttyd's page with both scripts inserted, and inktty
// without -url and -in writes the same.
func TestBuiltinPage(t *testing.T) {
	got, err := builtinPage()
	if err != nil {
		t.Fatal(err)
	}
	head := headScript(true, true)
	i := strings.Index(ttyd.Page, headTag) + len(headTag)
	if want := ttyd.Page[:i] + head + ttyd.Page[i:]; got != want {
		t.Fatalf("builtinPage: %d bytes, want %d", len(got), len(want))
	}

	out := filepath.Join(t.TempDir(), "inktty.html")
	if err := run("", "", out, "chrome66", "esbuild", false, true, true); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(out); err != nil || string(b) != got {
		t.Fatalf("run: %d bytes, %v; want %d bytes", len(b), err, len(got))
	}

	if _, err := readPage("http://127.0.0.1:1/", "x.html"); err == nil || !strings.Contains(err.Error(), "not both") {
		t.Fatalf("readPage with -url and -in: %v", err)
	}
}
