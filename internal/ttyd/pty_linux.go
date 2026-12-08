// Copyright 2026 The Inktty Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.
//
// Derived from ttyd 1.7.7, https://github.com/tsl0922/ttyd, which is
// Copyright (c) 2016-2022 Shuanglei Tao and MIT licensed; see LICENSE-TTYD.

package ttyd

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"unsafe"
)

const ptySupported = true

// winsize is struct winsize of <sys/ioctl.h>.
type winsize struct {
	Row, Col, Xpixel, Ypixel uint16
}

// ioctl calls ioctl(2) on f's descriptor without changing its blocking mode,
// so f stays in Go's poller: a Close then ends a blocked Read or Write.
// (File.Fd would put f into blocking mode.)
func ioctl(f *os.File, req uintptr, arg unsafe.Pointer) error {
	rc, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var errno syscall.Errno
	if err := rc.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(arg))
	}); err != nil {
		return err
	}
	if errno != 0 {
		return errno
	}
	return nil
}

// openPTY opens a pseudoterminal pair. The master is in Go's poller; the
// slave is a blocking descriptor, as the child must get it.
func openPTY() (master, slave *os.File, err error) {
	master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	defer func() {
		if err != nil {
			master.Close()
		}
	}()

	var unlock int32 // unlockpt(3)
	if err := ioctl(master, syscall.TIOCSPTLCK, unsafe.Pointer(&unlock)); err != nil {
		return nil, nil, fmt.Errorf("unlockpt: %w", err)
	}
	var n uint32 // ptsname(3)
	if err := ioctl(master, syscall.TIOCGPTN, unsafe.Pointer(&n)); err != nil {
		return nil, nil, fmt.Errorf("ptsname: %w", err)
	}
	name := fmt.Sprintf("/dev/pts/%d", n)
	// Opened with syscall.Open, not os.OpenFile, so the descriptor stays
	// blocking: O_NONBLOCK would be shared with the child's stdio.
	fd, err := syscall.Open(name, syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, &os.PathError{Op: "open", Path: name, Err: err}
	}
	return master, os.NewFile(uintptr(fd), name), nil
}

// setSize sets the terminal size of the pty whose master is f.
func setSize(f *os.File, cols, rows int) error {
	ws := winsize{Row: uint16(rows), Col: uint16(cols)}
	return ioctl(f, syscall.TIOCSWINSZ, unsafe.Pointer(&ws))
}

// startProcess runs argv in a new session whose controlling terminal is a
// new pty of cols x rows, as ttyd's pty_spawn does with forkpty(3). path is
// argv[0] resolved by exec.LookPath.
func startProcess(path string, argv, env []string, dir string, cols, rows int) (*process, error) {
	master, slave, err := openPTY()
	if err != nil {
		return nil, err
	}
	defer slave.Close()

	if err := setSize(master, cols, rows); err != nil {
		master.Close()
		return nil, fmt.Errorf("set terminal size: %w", err)
	}

	cmd := &exec.Cmd{
		Path:   path,
		Args:   argv,
		Env:    env,
		Dir:    dir,
		Stdin:  slave,
		Stdout: slave,
		Stderr: slave,
		// Setsid makes the child a session and process group leader, and
		// Setctty makes the pty, its fd 0, the controlling terminal.
		SysProcAttr: &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0},
	}
	if err := cmd.Start(); err != nil {
		master.Close()
		return nil, err
	}

	return newProcess(cmd, master), nil
}

// resize sets the process's terminal size, which sends it SIGWINCH.
func (p *process) resize(cols, rows int) error { return setSize(p.pty, cols, rows) }

// kill sends sig to the process group of the process, as ttyd does.
func (p *process) kill(sig syscall.Signal) error { return syscall.Kill(-p.pid, sig) }

// exitStatus returns the exit code, 128+signal for a process killed by a
// signal, and the signal, or 0.
func exitStatus(ps *os.ProcessState) (code int, sig syscall.Signal) {
	ws, ok := ps.Sys().(syscall.WaitStatus)
	switch {
	case !ok:
		return ps.ExitCode(), 0
	case ws.Signaled():
		return 128 + int(ws.Signal()), ws.Signal()
	default:
		return ws.ExitStatus(), 0
	}
}
