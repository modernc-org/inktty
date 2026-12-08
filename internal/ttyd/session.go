// Copyright 2026 The Inktty Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.
//
// Derived from ttyd 1.7.7, https://github.com/tsl0922/ttyd, which is
// Copyright (c) 2016-2022 Shuanglei Tao and MIT licensed; see LICENSE-TTYD.

package ttyd

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
)

// Message types, the first byte of a message.
const (
	// client to server
	input          = '0'
	resizeTerminal = '1'
	pause          = '2'
	resume         = '3'
	jsonData       = '{'

	// server to client
	output         = '0'
	setWindowTitle = '1'
	setPreferences = '2'
)

// process is a command running in a pty.
type process struct {
	cmd  *exec.Cmd
	pty  *os.File // the master side
	pid  int
	done chan struct{}  // closed when the process has exited and been reaped
	code int            // valid after done: the exit code, or 128+signal
	sig  syscall.Signal // valid after done: the signal that killed it, or 0
}

func newProcess(cmd *exec.Cmd, pty *os.File) *process {
	p := &process{cmd: cmd, pty: pty, pid: cmd.Process.Pid, done: make(chan struct{})}
	go func() {
		cmd.Wait() // the status is in ProcessState
		p.code = -1
		if cmd.ProcessState != nil {
			p.code, p.sig = exitStatus(cmd.ProcessState)
		}
		close(p.done)
	}()
	return p
}

func (p *process) exited() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// session is one WebSocket client and its process.
type session struct {
	s    *Server
	ws   *websocket.Conn
	ip   string
	proc *process // set by the read loop when the command starts

	// failed is set by the read loop when the command could not start.
	failed bool
	// closing is set when the server has sent its close frame: the read
	// deadline closeWS set is no longer extended.
	closing atomic.Bool

	wmu sync.Mutex // serializes data message writes

	mu      sync.Mutex
	cond    *sync.Cond // signals changes of the fields below
	paused  bool       // the client sent PAUSE
	pending [][]byte   // input not yet written to the pty
	backlog int        // bytes in pending
	closed  bool       // the WebSocket connection is done

	done       chan struct{} // closed with closed
	readerDone chan struct{} // closed when the pty reader returns
}

func newSession(s *Server, ws *websocket.Conn, ip string) *session {
	ss := &session{
		s:          s,
		ws:         ws,
		ip:         ip,
		done:       make(chan struct{}),
		readerDone: make(chan struct{}),
	}
	ss.cond = sync.NewCond(&ss.mu)
	return ss
}

// run reads the client's messages until the connection ends, then cleans
// up.
func (ss *session) run() {
	ws := ss.ws
	hangup := ss.s.hangupTimeout
	ws.SetReadLimit(firstMessageLimit)
	ws.SetReadDeadline(time.Now().Add(hangup))
	extend := func() error {
		if ss.closing.Load() {
			return nil
		}
		return ws.SetReadDeadline(time.Now().Add(hangup))
	}
	ws.SetPongHandler(func(string) error { return extend() })
	go ss.keepalive()
	defer ss.cleanup()

	for {
		_, msg, err := ws.ReadMessage()
		if err != nil {
			return
		}
		extend()
		if len(msg) == 0 {
			continue
		}
		if !ss.handle(msg) {
			return
		}
	}
}

// handle handles one message from the client. It returns false if the
// connection is to be closed.
func (ss *session) handle(msg []byte) bool {
	switch msg[0] {
	case input:
		if !ss.s.opts.Writable || ss.proc == nil {
			break
		}
		if !ss.queueInput(msg[1:]) {
			ss.s.log.Printf("input backlog over %d bytes, closing the connection from %s", inputBacklogLimit, ss.ip)
			ss.closeWS(websocket.ClosePolicyViolation, "input backlog too large")
			return false
		}
	case resizeTerminal:
		if ss.proc == nil {
			break
		}
		if cols, rows, ok := parseSize(msg[1:]); ok {
			if err := ss.proc.resize(cols, rows); err != nil {
				ss.s.log.Printf("resize: %v", err)
			}
		}
	case pause:
		ss.setPaused(true)
	case resume:
		ss.setPaused(false)
	case jsonData:
		if ss.proc != nil || ss.failed {
			break
		}
		cols, rows, _ := parseSize(msg)
		return ss.start(cols, rows)
	default:
		ss.s.log.Printf("ignored unknown message type: %q", msg[0])
	}
	return true
}

// parseSize returns the columns and rows of a JSON message, if both are
// valid terminal dimensions.
func parseSize(b []byte) (cols, rows int, ok bool) {
	var m struct {
		Columns, Rows int
	}
	if json.Unmarshal(b, &m) != nil {
		return 0, 0, false
	}
	if m.Columns <= 0 || m.Columns > 0xffff || m.Rows <= 0 || m.Rows > 0xffff {
		return 0, 0, false
	}
	return m.Columns, m.Rows, true
}

// start runs the command in a pty of cols x rows, ttyd's default 80x24 if
// they are 0, and starts sending its output. It returns false if the
// connection is to be closed.
func (ss *session) start(cols, rows int) bool {
	s := ss.s
	if cols == 0 || rows == 0 {
		cols, rows = 80, 24
	}
	p, err := startProcess(s.path, s.opts.Command, s.env, s.opts.Cwd, cols, rows)
	if err != nil {
		s.log.Printf("pty_spawn: %v", err)
		ss.failed = true
		// Show why, then close with 1000: ttyd's page reconnects at once
		// after any other code, which would fail again in a loop.
		ss.write(append([]byte{output}, fmt.Sprintf("\r\ncannot start %s: %v\r\n", s.command, err)...))
		ss.closeWS(websocket.CloseNormalClosure, "")
		return true
	}
	s.log.Printf("started process, pid: %d", p.pid)
	ss.proc = p
	ss.ws.SetReadLimit(messageLimit)

	if ss.write(s.title) != nil || ss.write(s.prefs) != nil {
		s.log.Printf("failed to send initial message to %s", ss.ip)
		return false
	}
	go ss.readPTY()
	go ss.writePTY()
	go ss.waitProcess()
	return true
}

// write sends one data message.
func (ss *session) write(b []byte) error {
	ss.wmu.Lock()
	defer ss.wmu.Unlock()
	return ss.ws.WriteMessage(websocket.BinaryMessage, b)
}

// closeWS starts the close handshake. The read loop ends when the client
// answers, or at the read deadline set here.
func (ss *session) closeWS(code int, text string) {
	ss.closing.Store(true)
	ss.ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, text), time.Now().Add(writeWait))
	ss.ws.SetReadDeadline(time.Now().Add(writeWait))
}

// keepalive pings the client until the session ends.
func (ss *session) keepalive() {
	t := time.NewTicker(ss.s.pingInterval)
	defer t.Stop()
	for {
		select {
		case <-ss.done:
			return
		case <-t.C:
			ss.ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(writeWait))
		}
	}
}

func (ss *session) setPaused(paused bool) {
	ss.mu.Lock()
	ss.paused = paused
	ss.mu.Unlock()
	ss.cond.Broadcast()
}

// waitResumed waits while the client has paused the output. It returns
// false if the session is closed.
func (ss *session) waitResumed() bool {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	for ss.paused && !ss.closed {
		ss.cond.Wait()
	}
	return !ss.closed
}

// readPTY sends the command's output to the client, one read at a time,
// until the pty is hung up or closed, or the session is closed. It never
// reads while the client has paused the output.
func (ss *session) readPTY() {
	defer close(ss.readerDone)
	buf := make([]byte, 1+readSize)
	buf[0] = output
	for ss.waitResumed() {
		n, err := ss.proc.pty.Read(buf[1:])
		if n > 0 && ss.write(buf[:1+n]) != nil {
			return
		}
		if err != nil {
			// EIO once no process has the pty open any more.
			return
		}
	}
}

// queueInput adds input for writePTY. It returns false if that would put
// more than inputBacklogLimit bytes in the queue.
//
// The read loop must never block on the pty: while the command doesn't
// read, it may be blocked writing output that waits for the client's
// RESUME, which only the read loop can see.
func (ss *session) queueInput(b []byte) bool {
	if len(b) == 0 {
		return true
	}
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if ss.backlog+len(b) > inputBacklogLimit {
		return false
	}
	ss.pending = append(ss.pending, b)
	ss.backlog += len(b)
	ss.cond.Broadcast()
	return true
}

// nextInput waits for input. It returns nil if the session is closed.
func (ss *session) nextInput() []byte {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	for len(ss.pending) == 0 && !ss.closed {
		ss.cond.Wait()
	}
	if ss.closed {
		return nil
	}
	b := ss.pending[0]
	ss.pending[0] = nil
	ss.pending = ss.pending[1:]
	ss.backlog -= len(b)
	return b
}

// writePTY writes queued input to the pty.
func (ss *session) writePTY() {
	for {
		b := ss.nextInput()
		if b == nil {
			return
		}
		if _, err := ss.proc.pty.Write(b); err != nil {
			return
		}
	}
}

// waitProcess waits for the command to exit. Then it lets the pty reader
// send what is left, for up to drainTimeout, closes the connection with
// 1000 if it is still open, and closes the pty.
func (ss *session) waitProcess() {
	p := ss.proc
	<-p.done

	ss.mu.Lock()
	closed := ss.closed
	ss.mu.Unlock()
	if closed {
		if p.sig != 0 {
			ss.s.log.Printf("process killed with signal %d, pid: %d", int(p.sig), p.pid)
		} else {
			ss.s.log.Printf("process exited with code %d, pid: %d", p.code, p.pid)
		}
	} else {
		ss.s.log.Printf("process exited with code %d, pid: %d", p.code, p.pid)
		t := time.NewTimer(drainTimeout)
		select {
		case <-ss.readerDone:
		case <-ss.done:
		case <-t.C:
		}
		t.Stop()
		ss.closeWS(websocket.CloseNormalClosure, "")
	}
	// Ends a blocked Read or Write.
	p.pty.Close()
}

// cleanup runs when the read loop ends: it closes the session and sends
// the signal to a command that is still running, as ttyd does.
func (ss *session) cleanup() {
	ss.mu.Lock()
	ss.closed = true
	ss.pending = nil
	ss.mu.Unlock()
	ss.cond.Broadcast()
	close(ss.done)

	if p := ss.proc; p != nil && !p.exited() {
		ss.s.log.Printf("killing process, pid: %d", p.pid)
		if err := p.kill(ss.s.opts.Signal); err != nil {
			ss.s.log.Printf("kill %d: %v", p.pid, err)
		}
	}
	ss.ws.Close()
}
