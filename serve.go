// Copyright 2026 The Inktty Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"modernc.org/inktty/internal/ttyd"
)

const serveUsage = `usage: inktty serve [options] <command> [<arguments...>]

Serves the page inktty wrote (-I) and runs the command for every client,
in a pseudoterminal, speaking ttyd 1.7.7's protocol. The options are a
subset of ttyd's, with the same names. Linux only.

  -p, --port N             port to listen on (default 7681, 0 picks one)
  -i, --interface IF       network interface, such as lo, or IPv4 address
                           to listen on (default: all interfaces)
  -I, --index FILE         the page to serve, such as inktty.html (required)
  -W, --writable           let clients write to the command
  -O, --check-origin       refuse WebSocket requests from other origins
  -t, --client-option K=V  send a client option, such as cursorBlink=false
                           (repeatable)
  -T, --terminal-type T    TERM for the command (default xterm-256color)
  -s, --signal SIG         signal sent to the command when its client goes
                           away (default HUP)
  -w, --cwd DIR            working directory for the command
  -m, --max-clients N      most clients at a time (default 0: no limit)
`

// serveConfig is what "inktty serve" was asked to do.
type serveConfig struct {
	addr string // host:port to listen on
	opts ttyd.Options
}

// parseServeArgs parses the arguments of "inktty serve".
func parseServeArgs(args []string, stderr io.Writer) (*serveConfig, error) {
	fs := flag.NewFlagSet("inktty serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, serveUsage) }

	var (
		port        int
		iface       string
		index       string
		writable    bool
		checkOrigin bool
		copts       ttyd.ClientOptions
		term        string
		sig         string
		cwd         string
		maxClients  int
	)
	// Each option has ttyd's short and long name.
	for _, n := range []string{"p", "port"} {
		fs.IntVar(&port, n, 7681, "")
	}
	for _, n := range []string{"i", "interface"} {
		fs.StringVar(&iface, n, "", "")
	}
	for _, n := range []string{"I", "index"} {
		fs.StringVar(&index, n, "", "")
	}
	for _, n := range []string{"W", "writable"} {
		fs.BoolVar(&writable, n, false, "")
	}
	for _, n := range []string{"O", "check-origin"} {
		fs.BoolVar(&checkOrigin, n, false, "")
	}
	for _, n := range []string{"t", "client-option"} {
		fs.Var(&copts, n, "")
	}
	for _, n := range []string{"T", "terminal-type"} {
		fs.StringVar(&term, n, "xterm-256color", "")
	}
	for _, n := range []string{"s", "signal"} {
		fs.StringVar(&sig, n, "HUP", "")
	}
	for _, n := range []string{"w", "cwd"} {
		fs.StringVar(&cwd, n, "", "")
	}
	for _, n := range []string{"m", "max-clients"} {
		fs.IntVar(&maxClients, n, 0, "")
	}
	if err := fs.Parse(args); err != nil {
		return nil, err
	}

	if fs.NArg() == 0 {
		return nil, errors.New("missing start command")
	}
	if index == "" {
		return nil, errors.New("missing -I: the page to serve, such as inktty.html")
	}
	// As ttyd does for -I.
	if strings.HasPrefix(index, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		index = filepath.Join(home, index[2:])
	}
	if port < 0 || port > 65535 {
		return nil, fmt.Errorf("invalid port %d", port)
	}
	if maxClients < 0 {
		return nil, fmt.Errorf("invalid max clients %d", maxClients)
	}
	closeSig, err := ttyd.ParseSignal(sig)
	if err != nil {
		return nil, err
	}
	addr, err := listenAddr(iface, port)
	if err != nil {
		return nil, err
	}

	return &serveConfig{
		addr: addr,
		opts: ttyd.Options{
			Command:       fs.Args(),
			Index:         index,
			Writable:      writable,
			CheckOrigin:   checkOrigin,
			ClientOptions: &copts,
			TerminalType:  term,
			Signal:        closeSig,
			Cwd:           cwd,
			MaxClients:    maxClients,
		},
	}, nil
}

// listenAddr returns the address to listen on for ttyd's -i and -p: all
// interfaces, an IPv4 address, or the first IPv4 address of a network
// interface. Like ttyd without -6, it uses IPv4 only.
func listenAddr(iface string, port int) (string, error) {
	p := strconv.Itoa(port)
	if iface == "" {
		return net.JoinHostPort("0.0.0.0", p), nil
	}
	if strings.HasSuffix(iface, ".sock") || strings.HasSuffix(iface, ".socket") {
		return "", fmt.Errorf("-i %s: Unix domain sockets are not supported", iface)
	}
	if ip := net.ParseIP(iface); ip != nil {
		if ip.To4() == nil {
			return "", fmt.Errorf("-i %s: not an IPv4 address", iface)
		}
		return net.JoinHostPort(ip.String(), p), nil
	}
	ifi, err := net.InterfaceByName(iface)
	if err != nil {
		return "", fmt.Errorf("-i %s: %w", iface, err)
	}
	addrs, err := ifi.Addrs()
	if err != nil {
		return "", fmt.Errorf("-i %s: %w", iface, err)
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil {
			return net.JoinHostPort(n.IP.String(), p), nil
		}
	}
	return "", fmt.Errorf("-i %s: the interface has no IPv4 address", iface)
}

// serveMain runs "inktty serve" and returns the exit code.
func serveMain(args []string) int {
	cfg, err := parseServeArgs(args, os.Stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintln(os.Stderr, "inktty serve:", err)
		return 2
	}
	if err := serve(cfg); err != nil {
		fmt.Fprintln(os.Stderr, "inktty serve:", err)
		return 1
	}
	return 0
}

func serve(cfg *serveConfig) error {
	logger := log.New(os.Stderr, "", log.LstdFlags|log.Lmicroseconds)
	cfg.opts.Log = logger
	srv, err := ttyd.New(cfg.opts)
	if err != nil {
		return err
	}

	ln, err := net.Listen("tcp4", cfg.addr)
	if err != nil {
		return err
	}
	logger.Printf("inktty serve (ttyd 1.7.7 protocol)")
	srv.LogConfig()
	logger.Printf(" Listening on port: %d (%s)", ln.Addr().(*net.TCPAddr).Port, ln.Addr())

	hs := &http.Server{
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          logger,
	}

	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	go func() {
		sig := <-sigs
		logger.Printf("received signal: %v, exiting...", sig)
		logger.Printf("send ^C to force exit.")
		go func() {
			<-sigs
			os.Exit(1)
		}()
		hs.Close()
	}()

	err = hs.Serve(ln)
	if !srv.Close(5 * time.Second) {
		logger.Printf("some connections did not close in time")
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
