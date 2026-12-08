// Copyright 2026 The Inktty Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !linux

package ttyd

import "syscall"

// signals maps signal names, without "SIG", to signals. The server runs
// only on Linux; elsewhere this is just enough for ParseSignal.
var signals = map[string]syscall.Signal{
	"HUP":  syscall.SIGHUP,
	"INT":  syscall.SIGINT,
	"KILL": syscall.SIGKILL,
	"TERM": syscall.SIGTERM,
}

const maxSignal = 31
