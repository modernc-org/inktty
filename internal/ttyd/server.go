// Copyright 2026 The Inktty Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.
//
// Derived from ttyd 1.7.7, https://github.com/tsl0922/ttyd, which is
// Copyright (c) 2016-2022 Shuanglei Tao and MIT licensed; see LICENSE-TTYD.

// Package ttyd is a Go port of the server side of ttyd 1.7.7. It serves a
// page and, for every WebSocket client, runs a command in a pseudoterminal,
// speaking ttyd's protocol, so ttyd's own page works with it.
//
// Endpoints: "/" serves the page (a file, Options.Index; Options.Page; or
// ttyd's own page, Page), "/token" the client's auth token (always empty:
// there is no -c), and "/ws" the WebSocket, with the subprotocol "tty".
// Messages are binary and start with a command byte:
//
//   - client to server: '0' input, '1' resize (JSON with columns and rows),
//     '2' pause, '3' resume, and '{', the first message: JSON with
//     AuthToken, columns and rows, which starts the command;
//   - server to client: '0' output, '1' window title, '2' client options
//     (JSON).
//
// Differences from ttyd 1.7.7:
//
//   - Pause stops reading the command's output until resume. In ttyd it
//     does nothing: the flag that pty_pause tests is never cleared.
//   - The connection closes with 1000 whenever the command exits. ttyd sends
//     1006 for a nonzero exit code, which a close frame must not carry;
//     Chrome treats it as a protocol error, so ttyd's page doesn't reconnect
//     by itself in either case, and neither does it here.
//   - Output still in the pty when the command exits is sent before the
//     connection closes, for up to drainTimeout.
//   - The command must exist and the working directory must be a directory
//     when the server starts.
//   - The page is sent with Cache-Control: no-cache and a validator,
//     Last-Modified for a file and an ETag for a page in memory, so a
//     reload can get 304 Not Modified and load from the browser's cache.
//     ttyd sends a file with no-store, and its own page with neither, so
//     the whole page every time. The page may only be framed by its own
//     origin (frame-ancestors 'self' and X-Frame-Options).
//   - A page in memory goes gzip-compressed to a client that accepts gzip,
//     as ttyd's own page does, with Vary: Accept-Encoding, which ttyd
//     doesn't send. A file goes uncompressed, as in ttyd.
//   - The log shows request paths escaped, as sent; ttyd's shows them
//     decoded, with a '+' as a space.
//   - Messages are limited: 4 KiB until the command starts, then 1 MiB.
//   - Only these ttyd options exist: -p, -i (an interface name or an IPv4
//     address; no Unix sockets), -I, -W, -O, -t, -T, -s, -w and -m. There
//     is no auth (-c, -H), TLS, base path, -a, -o or -q.
//
// Only Linux is supported for now.
package ttyd

import (
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
)

const (
	// firstMessageLimit is the read limit until the command starts.
	firstMessageLimit = 4 << 10
	// messageLimit is the read limit after that.
	messageLimit = 1 << 20
	// inputBacklogLimit is the most input waiting for the command to read
	// it. A client that sends more is disconnected.
	inputBacklogLimit = 16 << 20
	// readSize is the most output sent in one message, the size libuv
	// suggests to ttyd's read callback.
	readSize = 64 << 10

	// ttyd's keepalive (lws retry policy, -P 5): a ping after 5 s, and a
	// hangup after 12 s without traffic from the client.
	defaultPingInterval  = 5 * time.Second
	defaultHangupTimeout = 12 * time.Second

	// drainTimeout is how long output may still be sent after the command
	// exits.
	drainTimeout = time.Second
	// writeWait bounds control frame writes.
	writeWait = 5 * time.Second
)

// Options configure a Server. The comments name ttyd's options.
type Options struct {
	// Command and its arguments, run for every client. Required.
	Command []string
	// Index is a file served as the page at "/" (-I). It is read on every
	// request.
	Index string
	// Page is the page served at "/" when Index is empty. If both are
	// empty, it is ttyd's own page (Page), as in ttyd without -I.
	Page string
	// Writable lets clients write to the command (-W).
	Writable bool
	// CheckOrigin refuses WebSocket requests whose Origin isn't the
	// server's own (-O).
	CheckOrigin bool
	// ClientOptions are sent to the client (-t).
	ClientOptions *ClientOptions
	// TerminalType is TERM for the command (-T). Default xterm-256color.
	TerminalType string
	// Signal is sent to the command's process group when its client
	// disconnects (-s). Default SIGHUP.
	Signal syscall.Signal
	// Cwd is the command's working directory (-w). Default: the server's.
	Cwd string
	// MaxClients limits the number of clients (-m). 0 means no limit.
	MaxClients int
	// Log receives ttyd's log lines. Default: standard error, with
	// timestamps.
	Log *log.Logger
}

// Server is an http.Handler that serves ttyd's endpoints.
type Server struct {
	opts     Options
	path     string // Command[0] resolved by exec.LookPath
	command  string // Command joined with spaces, as ttyd shows it
	title    []byte // the SET_WINDOW_TITLE message
	prefs    []byte // the SET_PREFERENCES message
	env      []string
	log      *log.Logger
	upgrader websocket.Upgrader

	// Keepalive: tests shorten these.
	pingInterval  time.Duration
	hangupTimeout time.Duration

	page *memPage // the page, unless opts.Index is set

	mu       sync.Mutex
	clients  int // connections counted against MaxClients
	sessions map[*session]struct{}
	closed   bool
	wg       sync.WaitGroup // running sessions
}

// New checks o and returns a Server.
func New(o Options) (*Server, error) {
	if !ptySupported {
		return nil, fmt.Errorf("ttyd: %w on %s", errors.ErrUnsupported, runtime.GOOS)
	}
	if len(o.Command) == 0 || o.Command[0] == "" {
		return nil, errors.New("ttyd: missing start command")
	}
	path, err := exec.LookPath(o.Command[0])
	if err != nil {
		return nil, fmt.Errorf("ttyd: %w", err)
	}
	var page *memPage
	if o.Index != "" {
		if fi, err := os.Stat(o.Index); err != nil {
			return nil, fmt.Errorf("ttyd: index page: %w", err)
		} else if fi.IsDir() {
			return nil, fmt.Errorf("ttyd: index page %s is a directory", o.Index)
		}
	} else {
		if o.Page == "" {
			o.Page = Page
		}
		if page, err = newMemPage(o.Page); err != nil {
			return nil, fmt.Errorf("ttyd: page: %w", err)
		}
	}
	if o.Cwd != "" {
		if fi, err := os.Stat(o.Cwd); err != nil {
			return nil, fmt.Errorf("ttyd: working directory: %w", err)
		} else if !fi.IsDir() {
			return nil, fmt.Errorf("ttyd: working directory %s is not a directory", o.Cwd)
		}
	}
	if o.MaxClients < 0 {
		return nil, fmt.Errorf("ttyd: invalid max clients %d", o.MaxClients)
	}
	if o.TerminalType == "" {
		o.TerminalType = "xterm-256color"
	}
	if o.Signal == 0 {
		o.Signal = syscall.SIGHUP
	}
	if o.Log == nil {
		o.Log = log.New(os.Stderr, "", log.LstdFlags|log.Lmicroseconds)
	}

	hostname, _ := os.Hostname()
	command := strings.Join(o.Command, " ")
	s := &Server{
		opts:     o,
		path:     path,
		command:  command,
		title:    append([]byte{setWindowTitle}, fmt.Sprintf("%s (%s)", command, hostname)...),
		prefs:    append([]byte{setPreferences}, o.ClientOptions.JSON()...),
		env:      environ(o.TerminalType),
		log:      o.Log,
		page:     page,
		sessions: map[*session]struct{}{},

		pingInterval:  defaultPingInterval,
		hangupTimeout: defaultHangupTimeout,

		upgrader: websocket.Upgrader{
			ReadBufferSize:  4 << 10,
			WriteBufferSize: readSize + 16,
			Subprotocols:    []string{"tty"},
			// ServeHTTP checks the origin itself, with ttyd's rule.
			CheckOrigin: func(*http.Request) bool { return true },
		},
	}
	return s, nil
}

// environ returns the server's environment with TERM set to term.
func environ(term string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "TERM=") {
			env = append(env, kv)
		}
	}
	return append(env, "TERM="+term)
}

// LogConfig logs the configuration, as ttyd does when it starts.
func (s *Server) LogConfig() {
	o := s.opts
	s.log.Printf("tty configuration:")
	s.log.Printf("  start command: %s", s.command)
	s.log.Printf("  close signal: %s (%d)", SignalName(o.Signal), int(o.Signal))
	s.log.Printf("  terminal type: %s", o.TerminalType)
	if o.CheckOrigin {
		s.log.Printf("  check origin: true")
	}
	if o.MaxClients > 0 {
		s.log.Printf("  max clients: %d", o.MaxClients)
	}
	if o.Index != "" {
		s.log.Printf("  custom index.html: %s", o.Index)
	}
	if o.Cwd != "" {
		s.log.Printf("  working directory: %s", o.Cwd)
	}
	if !o.Writable {
		s.log.Printf("The --writable option is not set, will start in readonly mode")
	}
}

// ServeHTTP serves the page, the token and the WebSocket.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/ws" {
		s.serveWS(w, r)
		return
	}

	// ttyd logs every HTTP request, before routing. EscapedPath keeps
	// control characters out of the log.
	s.log.Printf("HTTP %s - %s", r.URL.EscapedPath(), remoteIP(r))
	switch r.URL.Path {
	case "/":
		s.servePage(w, r)
	case "/token":
		s.serveToken(w, r)
	default:
		http.NotFound(w, r)
	}
}

func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func allowGetHead(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	w.Header().Set("Allow", "GET, HEAD")
	http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
	return false
}

// setPageHeaders sets the headers of every page response.
func setPageHeaders(h http.Header) {
	h.Set("Content-Type", "text/html; charset=utf-8")
	// Revalidate every time: a regenerated page must not wait for a
	// heuristic cache expiry.
	h.Set("Cache-Control", "no-cache")
	// Only the page itself may frame it (tabs are frames of the page).
	h.Set("Content-Security-Policy", "frame-ancestors 'self'")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("X-Content-Type-Options", "nosniff")
}

func (s *Server) servePage(w http.ResponseWriter, r *http.Request) {
	if !allowGetHead(w, r) {
		return
	}
	if s.page != nil {
		s.page.serve(w, r)
		return
	}
	f, err := os.Open(s.opts.Index)
	if err != nil {
		s.log.Printf("index page: %v", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		s.log.Printf("index page: %v", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}

	setPageHeaders(w.Header())
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

func (s *Server) serveToken(w http.ResponseWriter, r *http.Request) {
	if !allowGetHead(w, r) {
		return
	}
	const body = `{"token": ""}`
	h := w.Header()
	h.Set("Content-Type", "application/json;charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Length", fmt.Sprint(len(body)))
	if r.Method == http.MethodGet {
		w.Write([]byte(body))
	}
}

// sameOrigin reports whether r's Origin header names the host and port of
// its Host header. ttyd's -O rule, except that a default port (80 for http,
// 443 for https) may also be written out on either side.
func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	oport := u.Port()
	switch {
	case oport != "":
	case strings.EqualFold(u.Scheme, "http"):
		oport = "80"
	case strings.EqualFold(u.Scheme, "https"):
		oport = "443"
	default:
		return false
	}

	host, hport, err := net.SplitHostPort(r.Host)
	if err != nil {
		host, hport = r.Host, "80"
		if r.TLS != nil {
			hport = "443"
		}
	}
	return host != "" && strings.EqualFold(u.Hostname(), strings.Trim(host, "[]")) && oport == hport
}

func (s *Server) serveWS(w http.ResponseWriter, r *http.Request) {
	ip := remoteIP(r)
	if s.opts.CheckOrigin && !sameOrigin(r) {
		s.log.Printf("refuse to serve WS client from different origin due to the --check-origin option.")
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
		return
	}
	if !hasTTY(websocket.Subprotocols(r)) {
		s.log.Printf("refuse to serve WS client without the tty subprotocol: %s", ip)
		http.Error(w, "missing WebSocket subprotocol tty", http.StatusBadRequest)
		return
	}
	n, ok := s.acquire()
	if !ok {
		s.log.Printf("refuse to serve WS client due to the --max-clients option.")
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}

	ws, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		// Upgrade has answered the request.
		s.log.Printf("WS upgrade from %s: %v", ip, err)
		s.release()
		return
	}

	ss := newSession(s, ws, ip)
	if !s.track(ss) {
		ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseGoingAway, ""), time.Now().Add(writeWait))
		ws.Close()
		s.release()
		return
	}

	s.log.Printf("WS   %s - %s, clients: %d", r.URL.EscapedPath(), ip, n)
	ss.run()
	s.untrack(ss)
	s.log.Printf("WS closed from %s, clients: %d", ip, s.release())
}

func hasTTY(protocols []string) bool {
	for _, p := range protocols {
		if p == "tty" {
			return true
		}
	}
	return false
}

// acquire counts a client against MaxClients. It returns the new count,
// or false if the limit is reached.
func (s *Server) acquire() (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.opts.MaxClients > 0 && s.clients >= s.opts.MaxClients {
		return s.clients, false
	}
	s.clients++
	return s.clients, true
}

// release undoes acquire and returns the new count.
func (s *Server) release() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clients--
	return s.clients
}

func (s *Server) track(ss *session) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	s.sessions[ss] = struct{}{}
	s.wg.Add(1)
	return true
}

func (s *Server) untrack(ss *session) {
	s.mu.Lock()
	delete(s.sessions, ss)
	s.mu.Unlock()
	s.wg.Done()
}

// Close closes every WebSocket connection with 1001 (going away), which
// sends Options.Signal to their commands as when a client disconnects, and
// refuses new ones. It waits until the connections are done, or until
// timeout, and reports whether they all were. It doesn't wait for the
// commands to exit. Stop the http.Server first.
func (s *Server) Close(timeout time.Duration) bool {
	s.mu.Lock()
	s.closed = true
	var all []*session
	for ss := range s.sessions {
		all = append(all, ss)
	}
	s.mu.Unlock()

	for _, ss := range all {
		ss.closeWS(websocket.CloseGoingAway, "server is shutting down")
	}

	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(timeout):
		return false
	}
}
