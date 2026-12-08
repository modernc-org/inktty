// Copyright 2026 The Inktty Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package ttyd

import (
	"crypto/tls"
	"errors"
	"net/http"
	"syscall"
	"testing"
)

func TestClientOptions(t *testing.T) {
	var c ClientOptions
	if got := string(c.JSON()); got != "{}" {
		t.Fatalf("empty: %s", got)
	}
	for _, s := range []string{
		"rendererType=canvas",
		"cursorBlink=false",
		"minimumContrastRatio=7",
		"theme={ \"foreground\": \"#000000\",\n \"background\": \"#ffffff\" }",
		"cursorBlink=true", // replaced in place
		"fontFamily=a=b",   // ttyd would send "a"
		"empty=",
		"null=null",
	} {
		if err := c.Set(s); err != nil {
			t.Fatalf("Set(%q): %v", s, err)
		}
	}
	want := `{"rendererType":"canvas","cursorBlink":true,"minimumContrastRatio":7,` +
		`"theme":{"foreground":"#000000","background":"#ffffff"},"fontFamily":"a=b","empty":"","null":null}`
	if got := string(c.JSON()); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}

	for _, s := range []string{"noequals", "=value", ""} {
		if err := c.Set(s); err == nil {
			t.Errorf("Set(%q): no error", s)
		}
	}

	var nilc *ClientOptions
	if got := string(nilc.JSON()); got != "{}" {
		t.Fatalf("nil: %s", got)
	}
}

func TestParseSignal(t *testing.T) {
	for _, tt := range []struct {
		in   string
		want syscall.Signal
	}{
		{"HUP", syscall.SIGHUP},
		{"hup", syscall.SIGHUP},
		{"SIGHUP", syscall.SIGHUP},
		{"sigterm", syscall.SIGTERM},
		{"KILL", syscall.SIGKILL},
		{"1", syscall.SIGHUP},
		{"15", syscall.SIGTERM},
	} {
		got, err := ParseSignal(tt.in)
		if err != nil || got != tt.want {
			t.Errorf("ParseSignal(%q) = %v, %v; want %v", tt.in, got, err, tt.want)
		}
	}
	for _, in := range []string{"", "0", "-1", "100", "SIG", "BOGUS", "SIGBOGUS"} {
		if _, err := ParseSignal(in); !errors.Is(err, errSignal) {
			t.Errorf("ParseSignal(%q): err = %v, want errSignal", in, err)
		}
	}
	if got := SignalName(syscall.SIGHUP); got != "SIGHUP" {
		t.Errorf("SignalName(SIGHUP) = %q", got)
	}
}

func TestSameOrigin(t *testing.T) {
	for _, tt := range []struct {
		origin, host string
		tls          bool
		want         bool
	}{
		{"http://192.168.2.165:7681", "192.168.2.165:7681", false, true},
		{"http://Example.COM:7681", "example.com:7681", false, true},
		{"http://example.com", "example.com", false, true},
		{"http://example.com", "example.com:80", false, true},
		{"http://example.com:80", "example.com", false, true},
		{"https://example.com", "example.com", true, true},
		{"https://example.com", "example.com:443", true, true},
		{"http://[::1]:7681", "[::1]:7681", false, true},

		{"", "example.com", false, false},
		{"null", "example.com", false, false},
		{"http://evil.example:7681", "192.168.2.165:7681", false, false},
		{"http://192.168.2.165:7682", "192.168.2.165:7681", false, false},
		{"http://192.168.2.165", "192.168.2.165:7681", false, false},
		{"https://example.com", "example.com", false, false}, // 443 vs 80
		{"file://example.com", "example.com", false, false},
		{"http://example.com", "", false, false},
		{"http://example.com.evil.example", "example.com", false, false},
	} {
		r := &http.Request{Header: http.Header{}, Host: tt.host}
		if tt.origin != "" {
			r.Header.Set("Origin", tt.origin)
		}
		if tt.tls {
			r.TLS = &tls.ConnectionState{}
		}
		if got := sameOrigin(r); got != tt.want {
			t.Errorf("sameOrigin(Origin %q, Host %q, tls %v) = %v, want %v", tt.origin, tt.host, tt.tls, got, tt.want)
		}
	}
}
