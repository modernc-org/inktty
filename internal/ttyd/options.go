// Copyright 2026 The Inktty Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.
//
// Derived from ttyd 1.7.7, https://github.com/tsl0922/ttyd, which is
// Copyright (c) 2016-2022 Shuanglei Tao and MIT licensed; see LICENSE-TTYD.

package ttyd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"syscall"
)

// ClientOptions holds ttyd's client options (-t key=value) in the order
// they were first set. It implements flag.Value.
//
// A value that is valid JSON is sent as that JSON, anything else as a JSON
// string: "cursorBlink=false" sends false, "rendererType=canvas" sends
// "canvas". Setting a key again replaces its value in place.
//
// Unlike ttyd, a value may contain "=": ttyd cuts the value at a second "=".
type ClientOptions struct {
	keys []string
	vals map[string]json.RawMessage
}

// Set parses and adds one "key=value" option.
func (c *ClientOptions) Set(s string) error {
	key, value, ok := strings.Cut(s, "=")
	if !ok || key == "" {
		return fmt.Errorf("invalid client option %q, format: key=value", s)
	}

	var raw json.RawMessage
	var b bytes.Buffer
	if json.Valid([]byte(value)) && json.Compact(&b, []byte(value)) == nil {
		raw = b.Bytes()
	} else {
		raw, _ = json.Marshal(value) // a string cannot fail
	}

	if c.vals == nil {
		c.vals = map[string]json.RawMessage{}
	}
	if _, ok := c.vals[key]; !ok {
		c.keys = append(c.keys, key)
	}
	c.vals[key] = raw
	return nil
}

// String returns the options as "key=value" pairs, separated by spaces.
func (c *ClientOptions) String() string {
	if c == nil {
		return ""
	}
	var a []string
	for _, k := range c.keys {
		a = append(a, k+"="+string(c.vals[k]))
	}
	return strings.Join(a, " ")
}

// JSON returns the options as a JSON object, in the order they were first
// set. ttyd sends it to the client in its SET_PREFERENCES message.
func (c *ClientOptions) JSON() []byte {
	var b bytes.Buffer
	b.WriteByte('{')
	if c != nil {
		for i, k := range c.keys {
			if i > 0 {
				b.WriteByte(',')
			}
			kb, _ := json.Marshal(k) // a string cannot fail
			b.Write(kb)
			b.WriteByte(':')
			b.Write(c.vals[k])
		}
	}
	b.WriteByte('}')
	return b.Bytes()
}

// errSignal is returned by ParseSignal for an unknown signal.
var errSignal = errors.New("invalid signal")

// ParseSignal returns the signal named s, which is a name such as "HUP" or
// "SIGHUP" (in any case), or a number, as ttyd's -s option takes it.
func ParseSignal(s string) (syscall.Signal, error) {
	name := strings.ToUpper(s)
	if sig, ok := signals[strings.TrimPrefix(name, "SIG")]; ok {
		return sig, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 || n > maxSignal {
		return 0, fmt.Errorf("%w: %q", errSignal, s)
	}
	return syscall.Signal(n), nil
}

// SignalName returns the name of sig, such as "SIGHUP", or "SIG<n>".
func SignalName(sig syscall.Signal) string {
	for name, v := range signals {
		if v == sig {
			return "SIG" + name
		}
	}
	return fmt.Sprintf("SIG%d", int(sig))
}
