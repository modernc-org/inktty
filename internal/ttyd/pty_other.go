// Copyright 2026 The Inktty Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !linux

package ttyd

import (
	"errors"
	"os"
	"syscall"
)

const ptySupported = false

func startProcess(path string, argv, env []string, dir string, cols, rows int) (*process, error) {
	return nil, errors.ErrUnsupported
}

func (p *process) resize(cols, rows int) error { return errors.ErrUnsupported }

func (p *process) kill(sig syscall.Signal) error { return errors.ErrUnsupported }

func exitStatus(ps *os.ProcessState) (code int, sig syscall.Signal) { return ps.ExitCode(), 0 }
