// Copyright 2026 The Inktty Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package ttyd

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/gorilla/websocket"
)

// The test binary is also the command the server runs: os.Args[0]
// helperArg <mode>.
const helperArg = "inktty-ttyd-helper"

func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == helperArg {
		helper(os.Args[2])
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// helper runs in the pty.
//
//   - info: prints TERM, the working directory and the terminal size, then
//     READY, then the size again on every SIGWINCH. Echoes input lines as
//     "GOT <line>", and exits with N on the line "exit N".
//   - flood: puts the terminal in raw mode and prints lines forever,
//     never reading its input.
//   - bye: prints 256 KiB in lines, then BYE-END, and exits 0 at once.
//   - late-bye: sleeps 300 ms, prints BYE-END and exits 0 at once.
//   - sleep: sleeps for an hour.
func helper(mode string) {
	var mu sync.Mutex
	say := func(format string, a ...interface{}) {
		mu.Lock()
		fmt.Printf(format+"\n", a...)
		mu.Unlock()
	}
	switch mode {
	case "info":
		size := func() {
			var ws winsize
			if err := ioctl(os.Stdin, syscall.TIOCGWINSZ, unsafe.Pointer(&ws)); err != nil {
				say("SIZE error %v", err)
				return
			}
			say("SIZE %d %d", ws.Row, ws.Col)
		}
		wd, _ := os.Getwd()
		say("TERM=%s", os.Getenv("TERM"))
		say("CWD %s", wd)
		size()
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, syscall.SIGWINCH)
		go func() {
			for range ch {
				size()
			}
		}()
		say("READY")
		sc := bufio.NewScanner(os.Stdin)
		for sc.Scan() {
			line := sc.Text()
			if n, ok := strings.CutPrefix(line, "exit "); ok {
				code, _ := strconv.Atoi(n)
				os.Exit(code)
			}
			say("GOT %s", line)
		}
	case "flood":
		var t syscall.Termios
		if err := ioctl(os.Stdin, syscall.TCGETS, unsafe.Pointer(&t)); err != nil {
			say("TCGETS %v", err)
			os.Exit(1)
		}
		t.Iflag &^= syscall.IXON | syscall.ICRNL | syscall.INLCR | syscall.IGNCR | syscall.ISTRIP | syscall.BRKINT
		t.Lflag &^= syscall.ICANON | syscall.ECHO | syscall.ECHONL | syscall.ISIG | syscall.IEXTEN
		t.Cc[syscall.VMIN], t.Cc[syscall.VTIME] = 1, 0
		if err := ioctl(os.Stdin, syscall.TCSETS, unsafe.Pointer(&t)); err != nil {
			say("TCSETS %v", err)
			os.Exit(1)
		}
		line := strings.Repeat("x", 999) + "\n"
		for {
			if _, err := os.Stdout.WriteString(line); err != nil {
				os.Exit(1)
			}
		}
	case "bye":
		line := strings.Repeat("y", 1023) + "\n"
		for i := 0; i < 256; i++ {
			os.Stdout.WriteString(line)
		}
		say("BYE-END")
	case "late-bye":
		time.Sleep(300 * time.Millisecond)
		say("BYE-END")
	case "sleep":
		time.Sleep(time.Hour)
	default:
		say("unknown helper mode %q", mode)
		os.Exit(2)
	}
}

// syncBuffer collects the server's log.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type testServer struct {
	t    *testing.T
	s    *Server
	hs   *httptest.Server
	logs *syncBuffer
}

const page = "<!DOCTYPE html><html><head></head><body>page</body></html>"

// newServer starts a Server running the helper in mode. o.Command and
// o.Index are set here; opt, if not nil, adjusts the Server before it
// serves.
func newServer(t *testing.T, mode string, o Options, opt func(*Server)) *testServer {
	t.Helper()
	index := filepath.Join(t.TempDir(), "index.html")
	if err := os.WriteFile(index, []byte(page), 0o644); err != nil {
		t.Fatal(err)
	}
	logs := &syncBuffer{}
	o.Command = []string{os.Args[0], helperArg, mode}
	o.Index = index
	o.Log = log.New(logs, "", 0)
	s, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	if opt != nil {
		opt(s)
	}
	ts := &testServer{t: t, s: s, hs: httptest.NewServer(s), logs: logs}
	t.Cleanup(func() {
		ts.hs.Close()
		if !s.Close(5 * time.Second) {
			t.Errorf("sessions still running")
		}
		if t.Failed() {
			t.Logf("server log:\n%s", logs.String())
		}
	})
	return ts
}

func (ts *testServer) wsURL() string { return "ws" + strings.TrimPrefix(ts.hs.URL, "http") + "/ws" }

// waitLog waits until the server log contains s.
func (ts *testServer) waitLog(s string) { ts.t.Helper(); ts.waitLogN(s, 1) }

// waitLogN waits until the server log contains s n times.
func (ts *testServer) waitLogN(s string, n int) {
	ts.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for strings.Count(ts.logs.String(), s) < n {
		if time.Now().After(deadline) {
			ts.t.Fatalf("server log has %q fewer than %d times", s, n)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

type message struct {
	typ  byte
	data []byte
}

// client is a WebSocket client like ttyd's page.
type client struct {
	t      *testing.T
	ws     *websocket.Conn
	msgs   chan message
	err    error // why the reader stopped, valid after msgs is closed
	out    bytes.Buffer
	title  string
	prefs  string
	pings  chan struct{}
	noPong bool // set before dial returns: don't answer pings
}

func (ts *testServer) dial(header http.Header) (*client, *http.Response, error) {
	d := websocket.Dialer{Subprotocols: []string{"tty"}}
	ws, resp, err := d.Dial(ts.wsURL(), header)
	if err != nil {
		return nil, resp, err
	}
	c := &client{t: ts.t, ws: ws, msgs: make(chan message, 1024), pings: make(chan struct{}, 1024)}
	ws.SetPingHandler(func(data string) error {
		select {
		case c.pings <- struct{}{}:
		default:
		}
		if c.noPong {
			return nil
		}
		return ws.WriteControl(websocket.PongMessage, []byte(data), time.Now().Add(time.Second))
	})
	ts.t.Cleanup(func() { ws.Close() })
	return c, resp, nil
}

// connect dials, failing the test on error, and starts reading.
func (ts *testServer) connect() *client {
	ts.t.Helper()
	c, _, err := ts.dial(nil)
	if err != nil {
		ts.t.Fatal(err)
	}
	c.read()
	return c
}

func (c *client) read() {
	go func() {
		defer close(c.msgs)
		for {
			_, b, err := c.ws.ReadMessage()
			if err != nil {
				c.err = err
				return
			}
			if len(b) == 0 {
				c.err = fmt.Errorf("empty message")
				return
			}
			c.msgs <- message{b[0], b[1:]}
		}
	}()
}

func (c *client) send(cmd byte, data string) {
	c.t.Helper()
	// A server that stops reading must fail the test, not hang it.
	c.ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if err := c.ws.WriteMessage(websocket.BinaryMessage, append([]byte{cmd}, data...)); err != nil {
		c.t.Fatal(err)
	}
}

// start sends the first message, as ttyd's page does on open.
func (c *client) start(cols, rows int) {
	c.t.Helper()
	b, _ := json.Marshal(map[string]interface{}{"AuthToken": "", "columns": cols, "rows": rows})
	if err := c.ws.WriteMessage(websocket.BinaryMessage, b); err != nil {
		c.t.Fatal(err)
	}
}

// next returns the next message, or false at the end or after timeout.
func (c *client) next(timeout time.Duration) (message, bool) {
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case m, ok := <-c.msgs:
		if !ok {
			return message{}, false
		}
		switch m.typ {
		case output:
			c.out.Write(m.data)
		case setWindowTitle:
			c.title = string(m.data)
		case setPreferences:
			c.prefs = string(m.data)
		default:
			c.t.Fatalf("unknown message type %q", m.typ)
		}
		return m, true
	case <-t.C:
		return message{}, false
	}
}

// expect reads until the output contains s.
func (c *client) expect(s string) {
	c.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(c.out.String(), s) {
		if _, ok := c.next(time.Until(deadline)); !ok {
			c.t.Fatalf("output has no %q (reader: %v); output:\n%q", s, c.err, tail(c.out.String()))
		}
	}
}

// expectClose reads until the connection ends and returns the close code.
func (c *client) expectClose() int {
	c.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, ok := c.next(time.Until(deadline)); ok {
			continue
		}
		select {
		case _, ok := <-c.msgs:
			if ok {
				continue
			}
		default:
			c.t.Fatalf("connection not closed")
		}
		var ce *websocket.CloseError
		if errors.As(c.err, &ce) {
			return ce.Code
		}
		c.t.Fatalf("connection ended without a close frame: %v", c.err)
	}
}

func tail(s string) string {
	if len(s) > 300 {
		return "..." + s[len(s)-300:]
	}
	return s
}

func TestHTTP(t *testing.T) {
	ts := newServer(t, "info", Options{}, nil)
	get := func(method, path string) (*http.Response, string) {
		t.Helper()
		req, _ := http.NewRequest(method, ts.hs.URL+path, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}

	resp, body := get("GET", "/")
	if resp.StatusCode != 200 || body != page {
		t.Fatalf("GET /: %s %q", resp.Status, body)
	}
	for k, v := range map[string]string{
		"Content-Type":            "text/html; charset=utf-8",
		"Cache-Control":           "no-cache",
		"Content-Security-Policy": "frame-ancestors 'self'",
		"X-Frame-Options":         "SAMEORIGIN",
	} {
		if got := resp.Header.Get(k); got != v {
			t.Errorf("GET / %s: %q, want %q", k, got, v)
		}
	}
	if resp, body = get("GET", "/?inkttyTab=2"); resp.StatusCode != 200 || body != page {
		t.Errorf("GET /?inkttyTab=2: %s", resp.Status)
	}
	if resp, body = get("HEAD", "/"); resp.StatusCode != 200 || body != "" {
		t.Errorf("HEAD /: %s %q", resp.Status, body)
	}
	if resp, _ = get("POST", "/"); resp.StatusCode != 405 {
		t.Errorf("POST /: %s", resp.Status)
	}
	if resp, body = get("GET", "/token"); resp.StatusCode != 200 || body != `{"token": ""}` ||
		resp.Header.Get("Content-Type") != "application/json;charset=utf-8" {
		t.Errorf("GET /token: %s %q %q", resp.Status, body, resp.Header.Get("Content-Type"))
	}
	for _, p := range []string{"/index.html", "//", "/__inktty/1/start/x", "/ws/"} {
		if resp, _ = get("GET", p); resp.StatusCode != 404 {
			t.Errorf("GET %s: %s", p, resp.Status)
		}
	}
	ts.waitLog("HTTP /__inktty/1/start/x - 127.0.0.1\n")
	if resp, _ = get("GET", "/a%0Ab"); resp.StatusCode != 404 {
		t.Errorf("GET /a%%0Ab: %s", resp.Status)
	}
	ts.waitLog("HTTP /a%0Ab - 127.0.0.1\n")
}

func TestSession(t *testing.T) {
	t.Setenv("TERM", "dumb")
	var opts ClientOptions
	opts.Set("rendererType=canvas")
	opts.Set("cursorBlink=false")
	ts := newServer(t, "info", Options{Writable: true, ClientOptions: &opts}, nil)
	c := ts.connect()
	c.start(100, 30)
	c.expect("READY")

	host, _ := os.Hostname()
	if want := strings.Join(ts.s.opts.Command, " ") + " (" + host + ")"; c.title != want {
		t.Errorf("title %q, want %q", c.title, want)
	}
	if want := `{"rendererType":"canvas","cursorBlink":false}`; c.prefs != want {
		t.Errorf("prefs %q, want %q", c.prefs, want)
	}
	for _, s := range []string{"TERM=xterm-256color\r\n", "SIZE 30 100\r\n"} {
		if !strings.Contains(c.out.String(), s) {
			t.Errorf("output has no %q", s)
		}
	}
	ts.waitLog("WS   /ws - 127.0.0.1, clients: 1\n")
	ts.waitLog("started process, pid: ")

	c.send(input, "hello\r")
	c.expect("GOT hello\r\n")
	c.send(resizeTerminal, `{"columns":50,"rows":20}`)
	c.expect("SIZE 20 50\r\n")
	c.send(resizeTerminal, `{"columns":0,"rows":20}`) // ignored
	c.send('x', "")                                   // ignored, logged
	c.send(input, "exit 3\r")
	if code := c.expectClose(); code != websocket.CloseNormalClosure {
		t.Errorf("close code %d, want 1000", code)
	}
	ts.waitLog("process exited with code 3, pid: ")
	ts.waitLog("WS closed from 127.0.0.1, clients: 0\n")
	ts.waitLog("ignored unknown message type: 'x'\n")
}

func TestDefaults(t *testing.T) {
	cwd := t.TempDir()
	ts := newServer(t, "info", Options{TerminalType: "vt100", Cwd: cwd}, nil)
	c := ts.connect()
	c.ws.WriteMessage(websocket.BinaryMessage, []byte(`{"AuthToken":""}`))
	c.expect("READY")
	for _, s := range []string{"TERM=vt100\r\n", "SIZE 24 80\r\n", "CWD " + cwd + "\r\n"} {
		if !strings.Contains(c.out.String(), s) {
			t.Errorf("output has no %q:\n%s", s, c.out.String())
		}
	}
	if c.prefs != "{}" {
		t.Errorf("prefs %q", c.prefs)
	}
}

func TestReadOnly(t *testing.T) {
	ts := newServer(t, "info", Options{}, nil)
	c := ts.connect()
	c.start(80, 24)
	c.expect("READY")
	c.send(input, "hello\r")
	time.Sleep(300 * time.Millisecond)
	c.send(resizeTerminal, `{"columns":50,"rows":20}`)
	c.expect("SIZE 20 50\r\n")
	if strings.Contains(c.out.String(), "hello") {
		t.Fatalf("input reached a read-only command:\n%s", c.out.String())
	}
}

// Output still in the pty when the command exits must reach the client.
func TestDrainOnExit(t *testing.T) {
	ts := newServer(t, "bye", Options{}, nil)
	c := ts.connect()
	c.start(80, 24)
	if code := c.expectClose(); code != websocket.CloseNormalClosure {
		t.Errorf("close code %d, want 1000", code)
	}
	if n := strings.Count(c.out.String(), strings.Repeat("y", 1023)+"\r\n"); n != 256 || !strings.HasSuffix(c.out.String(), "BYE-END\r\n") {
		t.Fatalf("got %d of 256 lines; output ends %q", n, tail(c.out.String()))
	}
	ts.waitLog("process exited with code 0, pid: ")
}

// The same while the client has paused the output when the command exits:
// it may resume within drainTimeout.
func TestDrainOnExitPaused(t *testing.T) {
	ts := newServer(t, "late-bye", Options{}, nil)
	c := ts.connect()
	c.start(80, 24)
	c.send(pause, "")
	ts.waitLog("process exited with code 0, pid: ")
	time.Sleep(drainTimeout / 4)
	c.send(resume, "")
	if code := c.expectClose(); code != websocket.CloseNormalClosure {
		t.Errorf("close code %d, want 1000", code)
	}
	if !strings.HasSuffix(c.out.String(), "BYE-END\r\n") {
		t.Fatalf("output %q, want BYE-END", c.out.String())
	}
}

func TestClientGone(t *testing.T) {
	for _, tt := range []struct {
		name string
		sig  syscall.Signal
		want string
	}{
		{"default", 0, "process killed with signal 1, pid: "},
		{"TERM", syscall.SIGTERM, "process killed with signal 15, pid: "},
	} {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			ts := newServer(t, "sleep", Options{Signal: tt.sig}, nil)
			c := ts.connect()
			c.start(80, 24)
			for c.prefs == "" {
				if _, ok := c.next(10 * time.Second); !ok {
					t.Fatal("no preferences")
				}
			}
			c.ws.Close()
			ts.waitLog("killing process, pid: ")
			ts.waitLog(tt.want)
			ts.waitLog("WS closed from 127.0.0.1, clients: 0\n")
		})
	}
}

// expectQuiet reads messages until none arrives for quiet, and fails if
// that takes over 10 s. It returns how many there were: those already sent
// or in the socket buffers.
func (c *client) expectQuiet(quiet time.Duration) int {
	c.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	n := 0
	for {
		if _, ok := c.next(quiet); !ok {
			return n
		}
		n++
		if time.Now().After(deadline) {
			c.t.Fatalf("output didn't stop: %d messages in 10 s", n)
		}
	}
}

func TestPauseResume(t *testing.T) {
	ts := newServer(t, "flood", Options{}, nil)
	c := ts.connect()
	c.start(80, 24)
	c.expect("xxxx")
	c.send(pause, "")
	n := c.expectQuiet(300 * time.Millisecond)
	t.Logf("%d messages after pause, then 300 ms quiet", n)
	c.send(resume, "")
	if _, ok := c.next(5 * time.Second); !ok {
		t.Fatal("no output after resume")
	}
}

// Input the command doesn't read must not keep the server from seeing a
// resume: the command may be blocked on output that waits for it.
func TestInputBacklogWhilePaused(t *testing.T) {
	ts := newServer(t, "flood", Options{Writable: true}, nil)
	c := ts.connect()
	c.start(80, 24)
	c.expect("xxxx")
	c.send(pause, "")
	c.expectQuiet(300 * time.Millisecond)
	chunk := strings.Repeat("i", 1<<10)
	for i := 0; i < 4<<10; i++ { // 4 MiB, more than the kernel buffers
		c.send(input, chunk)
	}
	c.send(resume, "")
	if _, ok := c.next(5 * time.Second); !ok {
		t.Fatal("no output after resume")
	}
}

func TestMaxClients(t *testing.T) {
	ts := newServer(t, "sleep", Options{MaxClients: 1}, nil)
	c1 := ts.connect()
	ts.waitLog("clients: 1\n")
	if _, resp, err := ts.dial(nil); err == nil || resp == nil || resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("second client: %v %v", err, resp)
	}
	ts.waitLog("refuse to serve WS client due to the --max-clients option.\n")
	c1.ws.Close()
	ts.waitLog("WS closed from 127.0.0.1, clients: 0\n")
	ts.connect()
	ts.waitLog("WS   /ws - 127.0.0.1, clients: 1\n")
}

func TestCheckOrigin(t *testing.T) {
	ts := newServer(t, "sleep", Options{CheckOrigin: true}, nil)
	for _, tt := range []struct {
		origin string
		ok     bool
	}{
		{"", false},
		{"http://evil.example", false},
		{ts.hs.URL, true},
	} {
		h := http.Header{}
		if tt.origin != "" {
			h.Set("Origin", tt.origin)
		}
		c, resp, err := ts.dial(h)
		if tt.ok {
			if err != nil {
				t.Errorf("Origin %q: %v", tt.origin, err)
				continue
			}
			c.ws.Close()
			continue
		}
		if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
			t.Errorf("Origin %q: %v %v, want 403", tt.origin, err, resp)
		}
	}
}

func TestNoSubprotocol(t *testing.T) {
	ts := newServer(t, "sleep", Options{}, nil)
	_, resp, err := websocket.DefaultDialer.Dial(ts.wsURL(), nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("%v %v, want 400", err, resp)
	}
}

func TestFirstMessageLimit(t *testing.T) {
	ts := newServer(t, "sleep", Options{}, nil)
	c := ts.connect()
	c.ws.WriteMessage(websocket.BinaryMessage, []byte(`{"pad":"`+strings.Repeat("p", 8<<10)+`"}`))
	if code := c.expectClose(); code != websocket.CloseMessageTooBig {
		t.Errorf("close code %d, want 1009", code)
	}
	if strings.Contains(ts.logs.String(), "started process") {
		t.Error("process started")
	}
}

func TestKeepalive(t *testing.T) {
	ts := newServer(t, "sleep", Options{}, func(s *Server) {
		s.pingInterval = 50 * time.Millisecond
		s.hangupTimeout = 400 * time.Millisecond
	})

	// A client that answers pings stays.
	c := ts.connect()
	c.start(80, 24)
	time.Sleep(time.Second)
	if len(c.pings) < 5 {
		t.Errorf("%d pings in 1 s", len(c.pings))
	}
	if strings.Contains(ts.logs.String(), "killing process") {
		t.Fatal("connection dropped")
	}
	c.ws.Close()
	ts.waitLog("WS closed from 127.0.0.1, clients: 0\n")

	// One that doesn't is hung up on, and its command gets the signal.
	c2, _, err := ts.dial(nil)
	if err != nil {
		t.Fatal(err)
	}
	c2.noPong = true
	c2.read()
	c2.start(80, 24)
	ts.waitLogN("started process", 2)
	ts.waitLogN("WS closed from 127.0.0.1, clients: 0\n", 2)
	ts.waitLogN("process killed with signal 1, pid: ", 2)
}

func TestServerClose(t *testing.T) {
	ts := newServer(t, "sleep", Options{}, nil)
	c := ts.connect()
	c.start(80, 24)
	ts.waitLog("started process")
	ts.hs.Close()
	if !ts.s.Close(5 * time.Second) {
		t.Fatal("Close timed out")
	}
	if code := c.expectClose(); code != websocket.CloseGoingAway {
		t.Errorf("close code %d, want 1001", code)
	}
	ts.waitLog("killing process, pid: ")
}

func TestNewErrors(t *testing.T) {
	dir := t.TempDir()
	index := filepath.Join(dir, "index.html")
	os.WriteFile(index, []byte(page), 0o644)
	for _, tt := range []struct {
		name string
		o    Options
		want string
	}{
		{"no command", Options{Index: index}, "missing start command"},
		{"bad command", Options{Command: []string{"/nonexistent/inktty"}, Index: index}, "no such file"},
		{"index missing", Options{Command: []string{"true"}, Index: index + ".x"}, "no such file"},
		{"index is a dir", Options{Command: []string{"true"}, Index: dir}, "is a directory"},
		{"cwd missing", Options{Command: []string{"true"}, Index: index, Cwd: dir + "/x"}, "no such file"},
		{"cwd is a file", Options{Command: []string{"true"}, Index: index, Cwd: index}, "not a directory"},
		{"max clients", Options{Command: []string{"true"}, Index: index, MaxClients: -1}, "max clients"},
	} {
		if _, err := New(tt.o); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: err = %v, want containing %q", tt.name, err, tt.want)
		}
	}
}

// Without Index, the server serves Options.Page, or else ttyd's own page,
// and doesn't log a custom index.html.
func TestPageInMemory(t *testing.T) {
	for _, tt := range []struct {
		page, want string
	}{
		{"", Page},
		{page, page},
	} {
		var logs bytes.Buffer
		s, err := New(Options{Command: []string{"true"}, Page: tt.page, Log: log.New(&logs, "", 0)})
		if err != nil {
			t.Fatal(err)
		}
		s.LogConfig()
		if strings.Contains(logs.String(), "index.html") {
			t.Errorf("log:\n%s", logs.String())
		}
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
		if rec.Code != 200 || rec.Body.String() != tt.want {
			t.Errorf("Page %.20q: GET /: %d, %d bytes, want %d", tt.page, rec.Code, rec.Body.Len(), len(tt.want))
		}
		if got := rec.Header().Get("Content-Security-Policy"); got != "frame-ancestors 'self'" {
			t.Errorf("Content-Security-Policy %q", got)
		}
	}
}
