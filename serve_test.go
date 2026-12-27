// Copyright 2026 The Inktty Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
)

func TestParseServeArgs(t *testing.T) {
	// serve.sh's command line, ttyd style, with long names mixed in.
	cfg, err := parseServeArgs([]string{
		"-I", "inktty.html", "-W", "-O",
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
		o.Page != "" {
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
