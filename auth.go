// Copyright 2026 The Inktty Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

// The login of "inktty serve -auth": a generated passphrase, of which only
// a PBKDF2 hash is kept, and a session cookie signed with HMAC-SHA256. It
// wraps the ttyd.Server handler, which knows nothing of it.

import (
	"bufio"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	authFileHeader = "inktty-auth 1"
	// pbkdf2Iter is OWASP's figure for PBKDF2-HMAC-SHA256.
	pbkdf2Iter = 600000
	// The generated passphrase: 20 characters of 5 bits, in groups of 4.
	secretChars = 20
	// secretAlphabet has 32 characters, without l, o, 0 and 1, which look
	// alike.
	secretAlphabet = "abcdefghijkmnpqrstuvwxyz23456789"

	sessionCookie  = "inktty_session"
	defaultSession = 30 * 24 * time.Hour

	// A client with loginFailsPerClient failed logins within loginWindow
	// may not try again, with the right passphrase neither, until the
	// oldest is older than that. At most loginChecks passphrases are
	// checked at a time; a login beyond that is refused. The passphrase
	// has 100 bits, far too many to guess online, so the limits are there
	// for the CPU that PBKDF2 takes, and there is no limit for all
	// clients together, with which anybody could lock the user out.
	loginWindow         = 15 * time.Minute
	loginFailsPerClient = 5
	loginChecks         = 2
	loginFormLimit      = 4 << 10
)

// authSecret is what an auth file holds.
type authSecret struct {
	iter int
	salt []byte
	hash []byte // PBKDF2-HMAC-SHA256 of the normalized passphrase
	key  []byte // signs session cookies
}

// normalizePassphrase keeps only letters and digits, lowercased, so that
// dashes, spaces and capitals typed with the passphrase don't matter.
func normalizePassphrase(s string) string {
	var b strings.Builder
	for _, c := range strings.ToLower(s) {
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' {
			b.WriteRune(c)
		}
	}
	return b.String()
}

// newAuthSecret makes a passphrase and the secret for it, with iter
// PBKDF2 iterations.
func newAuthSecret(iter int) (passphrase string, s *authSecret, err error) {
	raw := make([]byte, secretChars)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, err
	}
	var b strings.Builder
	for i, c := range raw {
		if i > 0 && i%4 == 0 {
			b.WriteByte('-')
		}
		b.WriteByte(secretAlphabet[c&31]) // 256 is a multiple of 32: no bias
	}
	passphrase = b.String()
	s = &authSecret{iter: iter, salt: make([]byte, 16), key: make([]byte, 32)}
	if _, err := rand.Read(s.salt); err != nil {
		return "", nil, err
	}
	if _, err := rand.Read(s.key); err != nil {
		return "", nil, err
	}
	if s.hash, err = s.derive(passphrase); err != nil {
		return "", nil, err
	}
	return passphrase, s, nil
}

func (s *authSecret) derive(passphrase string) ([]byte, error) {
	return pbkdf2.Key(sha256.New, normalizePassphrase(passphrase), s.salt, s.iter, 32)
}

// check reports whether passphrase is the right one.
func (s *authSecret) check(passphrase string) bool {
	h, err := s.derive(passphrase)
	return err == nil && subtle.ConstantTimeCompare(h, s.hash) == 1
}

func (s *authSecret) marshal() []byte {
	e := base64.RawStdEncoding.EncodeToString
	return []byte(fmt.Sprintf("%s\npbkdf2-sha256 %d %s %s\ncookie-key %s\n",
		authFileHeader, s.iter, e(s.salt), e(s.hash), e(s.key)))
}

// writeAuthFile writes s to path, readable by its owner only, through a
// temporary file and a rename.
func writeAuthFile(path string, s *authSecret) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".inktty-auth-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // after the rename, there is nothing to remove
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(s.marshal()); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// readAuthFile reads an auth file. Like ssh with its keys, it refuses one
// that others than its owner may read or write.
func readAuthFile(path string) (*authSecret, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s: group or others may access it (mode %v); chmod 600 it", path, fi.Mode().Perm())
	}
	bad := func(what string) error { return fmt.Errorf("%s: not an inktty auth file: %s", path, what) }
	d := base64.RawStdEncoding.DecodeString
	sc := bufio.NewScanner(f)
	var lines []string
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(lines) != 3 || lines[0] != authFileHeader {
		return nil, bad("header")
	}
	kdf := strings.Fields(lines[1])
	if len(kdf) != 4 || kdf[0] != "pbkdf2-sha256" {
		return nil, bad("kdf")
	}
	s := &authSecret{}
	if s.iter, err = strconv.Atoi(kdf[1]); err != nil || s.iter < 1 {
		return nil, bad("iterations")
	}
	if s.salt, err = d(kdf[2]); err != nil || len(s.salt) < 16 {
		return nil, bad("salt")
	}
	if s.hash, err = d(kdf[3]); err != nil || len(s.hash) != 32 {
		return nil, bad("hash")
	}
	key := strings.Fields(lines[2])
	if len(key) != 2 || key[0] != "cookie-key" {
		return nil, bad("cookie key")
	}
	if s.key, err = d(key[1]); err != nil || len(s.key) < 32 {
		return nil, bad("cookie key")
	}
	return s, nil
}

// sessionToken returns a session cookie's value: its expiry, signed.
func (s *authSecret) sessionToken(expiry time.Time) string {
	exp := strconv.FormatInt(expiry.Unix(), 10)
	return "v1." + exp + "." + base64.RawURLEncoding.EncodeToString(s.sign(exp))
}

func (s *authSecret) sign(exp string) []byte {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte("inktty-session\x00" + exp))
	return m.Sum(nil)
}

// validToken reports whether tok is a session token of s that hasn't
// expired at now.
func (s *authSecret) validToken(tok string, now time.Time) bool {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 || parts[0] != "v1" {
		return false
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || now.Unix() >= exp {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	return err == nil && hmac.Equal(sig, s.sign(parts[1]))
}

// parseOrigin checks an -origin value and returns it as scheme://host,
// lowercased, without a default port.
func parseOrigin(s string) (string, error) {
	u, err := url.Parse(s)
	if err != nil {
		return "", fmt.Errorf("-origin %s: %v", s, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || u.User != nil ||
		u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("-origin %s: want scheme://host[:port], such as https://pc.example.ts.net", s)
	}
	host := strings.ToLower(u.Host)
	if u.Scheme == "https" {
		host = strings.TrimSuffix(host, ":443")
	} else {
		host = strings.TrimSuffix(host, ":80")
	}
	return u.Scheme + "://" + host, nil
}

// loginLimiter counts failed logins.
type loginLimiter struct {
	mu    sync.Mutex
	fails map[string][]time.Time // per client, oldest first
}

func prune(ts []time.Time, now time.Time) []time.Time {
	i := 0
	for i < len(ts) && now.Sub(ts[i]) >= loginWindow {
		i++
	}
	return ts[i:]
}

// blocked reports whether client may not try to log in at now.
func (l *loginLimiter) blocked(client string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	f := prune(l.fails[client], now)
	if len(f) == 0 {
		delete(l.fails, client)
	} else {
		l.fails[client] = f
	}
	return len(f) >= loginFailsPerClient
}

func (l *loginLimiter) fail(client string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.fails) > 10000 { // bounded memory
		for c, f := range l.fails {
			if f = prune(f, now); len(f) == 0 {
				delete(l.fails, c)
			}
		}
		if len(l.fails) > 10000 {
			l.fails = map[string][]time.Time{}
		}
	}
	l.fails[client] = append(l.fails[client], now)
}

func (l *loginLimiter) succeed(client string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fails, client)
}

// authHandler serves the login and passes requests with a valid session
// to next.
type authHandler struct {
	secret  *authSecret
	origin  string // as parseOrigin returns it
	session time.Duration
	next    http.Handler
	log     *log.Logger
	limit   loginLimiter
	checks  chan struct{} // a slot per passphrase check
	now     func() time.Time
}

func newAuthHandler(secret *authSecret, origin string, session time.Duration, next http.Handler, lg *log.Logger) *authHandler {
	return &authHandler{
		secret:  secret,
		origin:  origin,
		session: session,
		next:    next,
		log:     lg,
		limit:   loginLimiter{fails: map[string][]time.Time{}},
		checks:  make(chan struct{}, loginChecks),
		now:     time.Now,
	}
}

// client names the client for the log and the login limits. Behind a
// proxy on the same machine, such as tailscaled for Funnel, the peer is
// loopback, and the proxy's X-Forwarded-For, if any, names the client:
// its last entry, the one the proxy added.
func client(r *http.Request) (name string, via string) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		if xff := r.Header.Values("X-Forwarded-For"); len(xff) != 0 {
			parts := strings.Split(xff[len(xff)-1], ",")
			if c := strings.TrimSpace(parts[len(parts)-1]); c != "" {
				return c, host
			}
		}
	}
	return host, ""
}

func (a *authHandler) logf(r *http.Request, format string, args ...any) {
	name, via := client(r)
	if via != "" {
		name += " via " + via
	}
	a.log.Printf("auth: "+format+" - %s", append(args, name)...)
}

func (a *authHandler) validSession(r *http.Request) bool {
	c, err := r.Cookie(sessionCookie)
	return err == nil && a.secret.validToken(c.Value, a.now())
}

// whyNoSession says, for the log, why r has no valid session.
func whyNoSession(r *http.Request) string {
	if _, err := r.Cookie(sessionCookie); err != nil {
		return "no cookie"
	}
	return "cookie invalid or expired"
}

func (a *authHandler) sameOrigin(r *http.Request) bool {
	o, err := parseOrigin(r.Header.Get("Origin"))
	return err == nil && o == a.origin
}

// isWebSocket reports whether r asks for a WebSocket upgrade, as the
// upgrader sees it: "websocket" anywhere in any Upgrade header.
func isWebSocket(r *http.Request) bool {
	for _, v := range r.Header.Values("Upgrade") {
		for _, t := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(t), "websocket") {
				return true
			}
		}
	}
	return false
}

func (a *authHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/login":
		a.serveLogin(w, r)
		return
	case "/logout":
		a.serveLogout(w, r)
		return
	}
	if !a.validSession(r) {
		if r.URL.Path == "/" && (r.Method == http.MethodGet || r.Method == http.MethodHead) && !isWebSocket(r) {
			a.logf(r, "login form: %s, Sec-Fetch-Site %q", whyNoSession(r), r.Header.Get("Sec-Fetch-Site"))
			a.page(w, http.StatusOK, loginForm(""))
			return
		}
		if r.URL.Path == "/favicon.ico" { // browsers ask for it by themselves
			http.NotFound(w, r)
			return
		}
		a.logf(r, "401 %s", r.URL.EscapedPath())
		http.Error(w, "401 unauthorized: log in at /", http.StatusUnauthorized)
		return
	}
	// The WebSocket carries the shell: only the page's own origin may
	// open it. The browser sends the cookie with any site's request.
	if isWebSocket(r) && !a.sameOrigin(r) {
		a.logf(r, "403 WebSocket from origin %q", r.Header.Get("Origin"))
		http.Error(w, "403 forbidden: origin", http.StatusForbidden)
		return
	}
	a.next.ServeHTTP(w, r)
}

func (a *authHandler) serveLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		if a.validSession(r) { // a bookmark of the form, say
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		a.page(w, http.StatusOK, loginForm(""))
		return
	}
	// Login CSRF: a form on another site could log the browser in.
	if !a.sameOrigin(r) {
		a.logf(r, "403 login from origin %q", r.Header.Get("Origin"))
		http.Error(w, "403 forbidden: origin", http.StatusForbidden)
		return
	}
	name, _ := client(r)
	now := a.now()
	if a.limit.blocked(name, now) {
		a.logf(r, "429 login refused: too many failed logins")
		a.page(w, http.StatusTooManyRequests, loginForm("Too many failed logins. Try again in a quarter of an hour."))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, loginFormLimit)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "400 bad request", http.StatusBadRequest)
		return
	}
	select {
	case a.checks <- struct{}{}:
	default:
		a.logf(r, "429 login refused: busy")
		a.page(w, http.StatusTooManyRequests, loginForm("Busy. Try again in a moment."))
		return
	}
	ok := a.secret.check(r.PostForm.Get("passphrase"))
	<-a.checks
	if !ok {
		a.limit.fail(name, now)
		a.logf(r, "login failed (Host %q, X-Forwarded-For %q)", r.Host, r.Header.Values("X-Forwarded-For"))
		a.page(w, http.StatusUnauthorized, loginForm("Wrong passphrase."))
		return
	}
	a.limit.succeed(name)
	a.logf(r, "login ok (Host %q, X-Forwarded-For %q)", r.Host, r.Header.Values("X-Forwarded-For"))
	// Lax, not Strict: a browser doesn't send a Strict cookie when a link
	// on another site leads to the page, such as a favorite on the
	// browser's home page, so the user had to log in again. Lax sends it
	// with such a top-level GET, never with another site's POST,
	// subrequest or frame, and the login, the logout and the WebSocket
	// check the Origin anyway. Another site can open the page, but can't
	// read it or type into the shell.
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    a.secret.sessionToken(now.Add(a.session)),
		Path:     "/",
		MaxAge:   int(a.session / time.Second),
		HttpOnly: true,
		Secure:   strings.HasPrefix(a.origin, "https:"),
		SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (a *authHandler) serveLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		a.page(w, http.StatusOK, logoutForm)
		return
	}
	if !a.sameOrigin(r) {
		a.logf(r, "403 logout from origin %q", r.Header.Get("Origin"))
		http.Error(w, "403 forbidden: origin", http.StatusForbidden)
		return
	}
	// The cookie is gone from this browser; others keep theirs until they
	// expire or "inktty passwd" changes the cookie key.
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   strings.HasPrefix(a.origin, "https:"),
		SameSite: http.SameSiteLaxMode,
	})
	a.logf(r, "logout")
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// page sends one of the login pages. They have no script, and may not be
// framed or cached.
func (a *authHandler) page(w http.ResponseWriter, code int, body string) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	// Not no-referrer: with it, a form's POST carries "Origin: null", and
	// the login would refuse it.
	h.Set("Referrer-Policy", "same-origin")
	w.WriteHeader(code)
	fmt.Fprint(w, body)
}

// Large, black on white, for e-ink.
const pageHead = `<!DOCTYPE html>
<html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width">
<title>inktty</title>
<style>
body{font:28px sans-serif;color:#000;background:#fff;margin:2em}
input,button{font:inherit;color:#000;background:#fff;border:2px solid #000;padding:.3em;margin:.3em 0}
input{width:100%;box-sizing:border-box}
p.msg{font-weight:bold}
</style></head><body>
`

func loginForm(msg string) string {
	var m string
	if msg != "" {
		m = `<p class="msg">` + html.EscapeString(msg) + "</p>\n"
	}
	return pageHead + m + `<form method="post" action="/login">
<label for="p">Passphrase</label>
<input id="p" type="password" name="passphrase" autocomplete="current-password" autocapitalize="none" autocorrect="off" spellcheck="false" autofocus>
<button type="submit">Log in</button>
</form>
</body></html>
`
}

const logoutForm = pageHead + `<form method="post" action="/logout">
<button type="submit">Log out</button>
</form>
</body></html>
`

const passwdUsage = `usage: inktty passwd [-f] <file>

Makes a passphrase for "inktty serve -auth <file>", shows it once, and
writes only a hash of it to file, with a new key for session cookies, so
that every session made before ends. -f replaces an existing file.
`

// passwdMain runs "inktty passwd" and returns the exit code.
func passwdMain(args []string) int {
	force := false
	if len(args) > 0 && args[0] == "-f" {
		force = true
		args = args[1:]
	}
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		fmt.Fprint(os.Stderr, passwdUsage)
		return 2
	}
	path := args[0]
	if _, err := os.Lstat(path); err == nil && !force {
		fmt.Fprintf(os.Stderr, "inktty passwd: %s exists; -f replaces it, which ends every session\n", path)
		return 1
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(os.Stderr, "inktty passwd:", err)
		return 1
	}
	passphrase, s, err := newAuthSecret(pbkdf2Iter)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0o700)
	}
	if err == nil {
		err = writeAuthFile(path, s)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "inktty passwd:", err)
		return 1
	}
	fmt.Printf("inktty passwd: wrote %s. The passphrase, shown only now:\n\n\t%s\n\n"+
		"Dashes, spaces and capitals don't matter when you type it.\n", path, passphrase)
	return 0
}
