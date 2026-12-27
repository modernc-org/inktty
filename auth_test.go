// Copyright 2026 The Inktty Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// testIter keeps the tests fast; the real files use pbkdf2Iter.
const testIter = 1000

func TestAuthSecret(t *testing.T) {
	pass, s, err := newAuthSecret(testIter)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[a-km-np-z2-9]{4}(-[a-km-np-z2-9]{4}){4}$`).MatchString(pass) {
		t.Fatalf("passphrase %q", pass)
	}
	path := filepath.Join(t.TempDir(), "auth")
	if err := writeAuthFile(path, s); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, %v", fi.Mode(), err)
	}
	s2, err := readAuthFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{pass, strings.ToUpper(pass), strings.ReplaceAll(pass, "-", ""), strings.ReplaceAll(pass, "-", " ")} {
		if !s2.check(p) {
			t.Errorf("check(%q) = false", p)
		}
	}
	// Another first character: "x" unless the passphrase starts with it.
	first := "x"
	if pass[0] == 'x' {
		first = "y"
	}
	for _, p := range []string{"", pass[:len(pass)-1], pass + "a", first + pass[1:]} {
		if s2.check(p) {
			t.Errorf("check(%q) = true", p)
		}
	}

	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := readAuthFile(path); err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Errorf("group readable: err = %v", err)
	}
	bad := filepath.Join(t.TempDir(), "bad")
	if err := os.WriteFile(bad, []byte("inktty-auth 1\npbkdf2-sha256 1 AAAA AAAA\ncookie-key AAAA\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readAuthFile(bad); err == nil {
		t.Error("bad file: no error")
	}
}

func TestSessionToken(t *testing.T) {
	_, s, err := newAuthSecret(testIter)
	if err != nil {
		t.Fatal(err)
	}
	_, other, err := newAuthSecret(testIter)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	tok := s.sessionToken(now.Add(time.Hour))
	if !s.validToken(tok, now) {
		t.Error("fresh token invalid")
	}
	if s.validToken(tok, now.Add(time.Hour)) {
		t.Error("expired token valid")
	}
	if other.validToken(tok, now) {
		t.Error("token valid with another key")
	}
	// A later expiry with the old signature.
	parts := strings.Split(tok, ".")
	forged := parts[0] + ".1900000000." + parts[2]
	if s.validToken(forged, now) {
		t.Error("forged expiry valid")
	}
	for _, bad := range []string{"", "v1", "v1..", "v2." + parts[1] + "." + parts[2], tok + "x"} {
		if s.validToken(bad, now) {
			t.Errorf("validToken(%q) = true", bad)
		}
	}
}

func TestParseOrigin(t *testing.T) {
	for in, want := range map[string]string{
		"https://PC.example.ts.net":      "https://pc.example.ts.net",
		"https://pc.example.ts.net/":     "https://pc.example.ts.net",
		"https://pc.example.ts.net:443":  "https://pc.example.ts.net",
		"https://pc.example.ts.net:8443": "https://pc.example.ts.net:8443",
		"http://127.0.0.1:7681":          "http://127.0.0.1:7681",
		"http://host:80":                 "http://host",
	} {
		if got, err := parseOrigin(in); err != nil || got != want {
			t.Errorf("parseOrigin(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "null", "pc.example.ts.net", "ftp://host", "https://host/path", "https://host?q", "https://u@host"} {
		if _, err := parseOrigin(in); err == nil {
			t.Errorf("parseOrigin(%q): no error", in)
		}
	}
}

// authTest is an authHandler in front of a handler that answers "next".
type authTest struct {
	t    *testing.T
	a    *authHandler
	pass string
	now  time.Time
}

const testOrigin = "https://pc.example.ts.net"

func newAuthTest(t *testing.T) *authTest {
	pass, s, err := newAuthSecret(testIter)
	if err != nil {
		t.Fatal(err)
	}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "next") })
	at := &authTest{t: t, pass: pass, now: time.Unix(1_800_000_000, 0)}
	at.a = newAuthHandler(s, testOrigin, time.Hour, next, log.New(io.Discard, "", 0))
	at.a.now = func() time.Time { return at.now }
	return at
}

// do sends a request from 192.0.2.1 and returns the response's status,
// body and cookies.
func (at *authTest) do(method, path, origin, form string, cookies []*http.Cookie, ws bool) (int, string, []*http.Cookie) {
	var body io.Reader
	if form != "" {
		body = strings.NewReader(form)
	}
	r := httptest.NewRequest(method, path, body)
	r.RemoteAddr = "192.0.2.1:1234"
	if form != "" {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	if ws {
		r.Header.Set("Upgrade", "websocket")
		r.Header.Set("Connection", "Upgrade")
	}
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	at.a.ServeHTTP(w, r)
	res := w.Result()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b), res.Cookies()
}

func (at *authTest) login(pass, origin string) (int, string, []*http.Cookie) {
	return at.do("POST", "/login", origin, "passphrase="+url.QueryEscape(pass), nil, false)
}

func TestAuthHandler(t *testing.T) {
	at := newAuthTest(t)

	// Without a session: the login page at /, 401 elsewhere.
	if code, body, _ := at.do("GET", "/", "", "", nil, false); code != 200 || !strings.Contains(body, `action="/login"`) {
		t.Errorf("GET /: %d %q", code, body)
	}
	if code, body, _ := at.do("GET", "/?inkttyTab=2", "", "", nil, false); code != 200 || !strings.Contains(body, `action="/login"`) {
		t.Errorf("GET /?inkttyTab=2: %d %q", code, body)
	}
	for _, p := range []string{"/token", "/__inktty/0/start/ok", "/x"} {
		if code, body, _ := at.do("GET", p, "", "", nil, false); code != 401 || body == "next" {
			t.Errorf("GET %s: %d %q", p, code, body)
		}
	}
	if code, body, _ := at.do("POST", "/", testOrigin, "", nil, false); code != 401 || body == "next" {
		t.Errorf("POST /: %d %q", code, body)
	}
	if code, _, _ := at.do("GET", "/ws", testOrigin, "", nil, true); code != 401 {
		t.Errorf("WebSocket without a session: %d", code)
	}
	if code, _, _ := at.do("GET", "/favicon.ico", "", "", nil, false); code != 404 {
		t.Errorf("favicon: %d", code)
	}

	// Logins from another origin, or without one, are refused.
	for _, o := range []string{"", "https://evil.example", "http://pc.example.ts.net"} {
		if code, _, c := at.login(at.pass, o); code != 403 || len(c) != 0 {
			t.Errorf("login from origin %q: %d, cookies %v", o, code, c)
		}
	}
	if code, _, c := at.login("wrong", testOrigin); code != 401 || len(c) != 0 {
		t.Errorf("wrong passphrase: %d, cookies %v", code, c)
	}

	code, _, cookies := at.login(strings.ToUpper(strings.ReplaceAll(at.pass, "-", " ")), testOrigin)
	if code != 303 || len(cookies) != 1 {
		t.Fatalf("login: %d, cookies %v", code, cookies)
	}
	c := cookies[0]
	if c.Name != sessionCookie || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.MaxAge != 3600 || c.Path != "/" {
		t.Errorf("cookie %+v", c)
	}
	if code, _, _ := at.do("GET", "/login", "", "", cookies, false); code != 303 {
		t.Errorf("GET /login with a session: %d, want a redirect to /", code)
	}
	if code, body, _ := at.do("GET", "/login", "", "", nil, false); code != 200 || !strings.Contains(body, `action="/login"`) {
		t.Errorf("GET /login without a session: %d %q", code, body)
	}

	// With the session.
	for _, p := range []string{"/", "/token", "/?inkttyTab=2"} {
		if code, body, _ := at.do("GET", p, "", "", cookies, false); code != 200 || body != "next" {
			t.Errorf("GET %s with a session: %d %q", p, code, body)
		}
	}
	if code, body, _ := at.do("GET", "/ws", testOrigin, "", cookies, true); body != "next" {
		t.Errorf("WebSocket with a session: %d %q", code, body)
	}
	for _, o := range []string{"", "https://evil.example"} {
		if code, _, _ := at.do("GET", "/ws", o, "", cookies, true); code != 403 {
			t.Errorf("WebSocket from origin %q: %d", o, code)
		}
	}
	// The upgrader takes "websocket" in a token list too.
	r := httptest.NewRequest("GET", "/ws", nil)
	r.Header.Set("Upgrade", "foo, WebSocket")
	r.Header.Set("Origin", "https://evil.example")
	r.AddCookie(cookies[0])
	w := httptest.NewRecorder()
	at.a.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Errorf("WebSocket in a token list, from another origin: %d", w.Code)
	}

	// The session ends.
	at.now = at.now.Add(time.Hour)
	if code, _, _ := at.do("GET", "/token", "", "", cookies, false); code != 401 {
		t.Errorf("expired session: %d", code)
	}
	at.now = at.now.Add(-time.Hour)

	// Logout clears the cookie, from the right origin only.
	if code, _, _ := at.do("POST", "/logout", "https://evil.example", "", cookies, false); code != 403 {
		t.Errorf("logout from another origin: %d", code)
	}
	code, _, out := at.do("POST", "/logout", testOrigin, "", cookies, false)
	if code != 303 || len(out) != 1 || out[0].Name != sessionCookie || out[0].MaxAge >= 0 {
		t.Errorf("logout: %d, cookies %v", code, out)
	}
}

func TestLoginLimits(t *testing.T) {
	at := newAuthTest(t)
	for i := 0; i < loginFailsPerClient; i++ {
		if code, _, _ := at.login("wrong", testOrigin); code != 401 {
			t.Fatalf("failure %d: %d", i, code)
		}
	}
	// Blocked now, the right passphrase too.
	if code, _, c := at.login(at.pass, testOrigin); code != 429 || len(c) != 0 {
		t.Errorf("after %d failures: %d, cookies %v", loginFailsPerClient, code, c)
	}
	// Another client isn't.
	r := httptest.NewRequest("POST", "/login", strings.NewReader("passphrase="+url.QueryEscape(at.pass)))
	r.RemoteAddr = "192.0.2.2:1234"
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", testOrigin)
	w := httptest.NewRecorder()
	at.a.ServeHTTP(w, r)
	if w.Code != 303 {
		t.Errorf("another client: %d", w.Code)
	}
	// The window passes.
	at.now = at.now.Add(loginWindow)
	if code, _, _ := at.login(at.pass, testOrigin); code != 303 {
		t.Errorf("after the window: %d", code)
	}

	// Behind a local proxy, X-Forwarded-For names the client.
	at = newAuthTest(t)
	proxied := func(xff, pass string) int {
		r := httptest.NewRequest("POST", "/login", strings.NewReader("passphrase="+url.QueryEscape(pass)))
		r.RemoteAddr = "127.0.0.1:5555"
		r.Header.Set("X-Forwarded-For", xff)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", testOrigin)
		w := httptest.NewRecorder()
		at.a.ServeHTTP(w, r)
		return w.Code
	}
	for i := 0; i < loginFailsPerClient; i++ {
		if code := proxied("203.0.113.9", "wrong"); code != 401 {
			t.Fatalf("proxied failure %d: %d", i, code)
		}
	}
	if code := proxied("203.0.113.9", at.pass); code != 429 {
		t.Errorf("proxied client after %d failures: %d", loginFailsPerClient, code)
	}
	if code := proxied("203.0.113.10", at.pass); code != 303 {
		t.Errorf("another proxied client: %d", code)
	}

	// Too many checks at a time.
	at = newAuthTest(t)
	for i := 0; i < loginChecks; i++ {
		at.a.checks <- struct{}{}
	}
	if code, _, c := at.login(at.pass, testOrigin); code != 429 || len(c) != 0 {
		t.Errorf("busy: %d, cookies %v", code, c)
	}
	<-at.a.checks
	if code, _, _ := at.login(at.pass, testOrigin); code != 303 {
		t.Errorf("a slot free: %d", code)
	}
}

func TestClient(t *testing.T) {
	for _, tt := range []struct {
		remote, xff, name, via string
	}{
		{"192.0.2.1:1", "", "192.0.2.1", ""},
		{"192.0.2.1:1", "203.0.113.9", "192.0.2.1", ""}, // not from a local proxy: ignored
		{"127.0.0.1:1", "", "127.0.0.1", ""},
		{"127.0.0.1:1", "203.0.113.9", "203.0.113.9", "127.0.0.1"},
		{"127.0.0.1:1", "6.6.6.6, 203.0.113.9", "203.0.113.9", "127.0.0.1"},
		{"[::1]:1", "2001:db8::1", "2001:db8::1", "::1"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = tt.remote
		if tt.xff != "" {
			r.Header.Set("X-Forwarded-For", tt.xff)
		}
		if name, via := client(r); name != tt.name || via != tt.via {
			t.Errorf("client(%s, %q) = %s, %s; want %s, %s", tt.remote, tt.xff, name, via, tt.name, tt.via)
		}
	}
}

func TestParseServeArgsAuth(t *testing.T) {
	_, s, err := newAuthSecret(testIter)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "auth")
	if err := writeAuthFile(path, s); err != nil {
		t.Fatal(err)
	}
	cfg, err := parseServeArgs([]string{"-I", "x", "-O", "--auth", path, "--origin", "https://PC.example.ts.net/", "bash"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.auth == nil || cfg.origin != "https://pc.example.ts.net" || cfg.session != defaultSession || cfg.opts.CheckOrigin {
		t.Errorf("got auth %v origin %q session %v check origin %v", cfg.auth != nil, cfg.origin, cfg.session, cfg.opts.CheckOrigin)
	}
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"-I", "x", "--auth", path, "bash"}, "needs --origin"},
		{[]string{"-I", "x", "--origin", "https://h", "bash"}, "only used with --auth"},
		{[]string{"-I", "x", "--auth", path, "--origin", "h", "bash"}, "want scheme"},
		{[]string{"-I", "x", "--auth", path, "--origin", "https://h", "--session", "1s", "bash"}, "too short"},
		{[]string{"-I", "x", "--auth", path + ".missing", "--origin", "https://h", "bash"}, "no such file"},
	} {
		if _, err := parseServeArgs(tt.args, io.Discard); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%q: err = %v, want containing %q", tt.args, err, tt.want)
		}
	}
}
