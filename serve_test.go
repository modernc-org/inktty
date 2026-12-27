// Copyright 2026 The Inktty Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"syscall"
	"testing"

	"modernc.org/inktty/internal/ttyd"
)

func TestParseServeArgs(t *testing.T) {
	// A command line in ttyd's style, with long names mixed in.
	cfg, err := parseServeArgs([]string{
		"-I", "inktty.html", "-W", "-O", "--eink=false",
		"-t", "rendererType=canvas",
		"--client-option", "cursorBlink=false",
		"-t", `theme={"background":"#ffffff"}`,
		"-i", "127.0.0.1", "--port=7699", "-s", "TERM", "-m", "3", "-T", "vt100", "-w", "/tmp",
		"bash", "-l", "-W", // after the command: its arguments
	}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	o := cfg.opts
	if cfg.addr != "127.0.0.1:7699" || o.Index != "inktty.html" || !o.Writable || !o.CheckOrigin ||
		o.Signal != syscall.SIGTERM || o.MaxClients != 3 || o.TerminalType != "vt100" || o.Cwd != "/tmp" {
		t.Errorf("got %+v %+v", cfg.addr, o)
	}
	if cfg.eink {
		t.Error("eink with --eink=false")
	}
	if !reflect.DeepEqual(o.Command, []string{"bash", "-l", "-W"}) {
		t.Errorf("command %q", o.Command)
	}
	if got, want := string(o.ClientOptions.JSON()), `{"rendererType":"canvas","cursorBlink":false,"theme":{"background":"#ffffff"}}`; got != want {
		t.Errorf("client options %s, want %s", got, want)
	}

	// Defaults.
	cfg, err = parseServeArgs([]string{"-I", "~/x.html", "bash"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	if o := cfg.opts; cfg.addr != "0.0.0.0:7681" || o.Index != filepath.Join(home, "x.html") || o.Writable ||
		o.CheckOrigin || o.Signal != syscall.SIGHUP || o.MaxClients != 0 || o.TerminalType != "xterm-256color" ||
		o.Page != "" || !cfg.eink {
		t.Errorf("defaults: %+v %+v", cfg.addr, o)
	}

	// Without -I: the built-in page, rewritten.
	cfg, err = parseServeArgs([]string{"bash"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	want, err := builtinPage()
	if err != nil {
		t.Fatal(err)
	}
	if o := cfg.opts; o.Index != "" || o.Page != want {
		t.Errorf("without -I: Index %q, Page of %d bytes, want %d", o.Index, len(o.Page), len(want))
	}

	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"-I", "x"}, "missing start command"},
		{[]string{"-I", "x", "-s", "BOGUS", "bash"}, "invalid signal"},
		{[]string{"-I", "x", "-p", "70000", "bash"}, "invalid port"},
		{[]string{"-I", "x", "-m", "-1", "bash"}, "invalid max clients"},
		{[]string{"-I", "x", "-t", "novalue", "bash"}, "format: key=value"},
		{[]string{"-I", "x", "-i", "/run/x.sock", "bash"}, "not supported"},
		{[]string{"-I", "x", "-i", "::1", "bash"}, "not an IPv4 address"},
		{[]string{"-I", "x", "-i", "nosuchif0", "bash"}, "nosuchif0"},
		{[]string{"-I", "x", "-c", "u:p", "bash"}, "not defined"},
	} {
		if _, err := parseServeArgs(tt.args, io.Discard); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%q: err = %v, want containing %q", tt.args, err, tt.want)
		}
	}
}

func TestEinkOptions(t *testing.T) {
	theme, err := os.ReadFile("theme.json")
	if err != nil {
		t.Fatal(err)
	}
	opts := func(args ...string) string {
		t.Helper()
		cfg, err := parseServeArgs(append(args, "bash"), io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		return string(cfg.opts.ClientOptions.JSON())
	}
	// The -t options serve.sh passes to ttyd, one per line, as
	// -t name=value \ or -t "theme=$theme" \.
	sh, err := os.ReadFile("serve.sh")
	if err != nil {
		t.Fatal(err)
	}
	var serveSh []string
	for _, m := range regexp.MustCompile(`(?m)^\t+-t (\S+) \\$`).FindAllStringSubmatch(string(sh), -1) {
		serveSh = append(serveSh, "-t", strings.Replace(strings.Trim(m[1], `"`), "$theme", string(theme), 1))
	}
	if len(serveSh) != 2*len(einkOptions()) {
		t.Fatalf("serve.sh passes %d -t options to ttyd, want %d: %q", len(serveSh)/2, len(einkOptions()), serveSh)
	}
	def := opts()
	if got := opts(append([]string{"--eink=false"}, serveSh...)...); got != def {
		t.Errorf("serve.sh's options as -t:\n%s\nthe defaults:\n%s", got, def)
	}
	if got := opts(serveSh...); got != def {
		t.Errorf("serve.sh's options and the defaults:\n%s\nthe defaults:\n%s", got, def)
	}
	const head = `{"rendererType":"dom","cursorBlink":false,"disableResizeOverlay":true,"disableLeaveAlert":true,"minimumContrastRatio":7,"theme":{"foreground":"#000000","background":"#ffffff",`
	if !strings.HasPrefix(def, head) {
		t.Errorf("defaults %s, want starting with %s", def, head)
	}

	// -t replaces a default in place, and adds others at the end.
	want := strings.Replace(def, `"dom"`, `"canvas"`, 1)
	want = strings.TrimSuffix(want, "}") + `,"fontSize":20}`
	if got := opts("-t", "rendererType=canvas", "-t", "fontSize=20"); got != want {
		t.Errorf("with -t: %s, want %s", got, want)
	}
	if got := opts("--eink=false"); got != "{}" {
		t.Errorf("--eink=false: %s, want {}", got)
	}

	// ttyd's page merges the theme into its dark one, so the light theme
	// must set every color the dark one sets.
	m := regexp.MustCompile(`theme:\{(foreground:"[^}]*)\}`).FindStringSubmatch(ttyd.Page)
	if m == nil {
		t.Fatal("no default theme in ttyd's page")
	}
	var light map[string]string
	if err := json.Unmarshal(theme, &light); err != nil {
		t.Fatal(err)
	}
	keys := regexp.MustCompile(`(\w+):"#[0-9a-f]{6}"`).FindAllStringSubmatch(m[1], -1)
	if len(keys) != 19 {
		t.Fatalf("ttyd's theme has %d colors, want 19: %s", len(keys), m[1])
	}
	for _, k := range keys {
		if light[k[1]] == "" {
			t.Errorf("theme.json doesn't set %s", k[1])
		}
	}
}

func TestListenAddrInterface(t *testing.T) {
	ifs, err := net.Interfaces()
	if err != nil {
		t.Skip(err)
	}
	for _, ifi := range ifs {
		if ifi.Flags&net.FlagLoopback == 0 {
			continue
		}
		addr, err := listenAddr(ifi.Name, 7699)
		if err != nil {
			t.Skipf("%s: %v", ifi.Name, err)
		}
		host, _, _ := net.SplitHostPort(addr)
		if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() || ip.To4() == nil {
			t.Errorf("listenAddr(%s) = %s", ifi.Name, addr)
		}
		return
	}
	t.Skip("no loopback interface")
}
