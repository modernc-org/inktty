// Copyright 2026 The Inktty Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	_ "embed"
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

Serves ttyd 1.7.7's page, rewritten by inktty and built in, or the page
-I names, and runs the command for every client, in a pseudoterminal,
speaking ttyd 1.7.7's protocol. The options are a subset of ttyd's, with
the same names. Linux only.

  -p, --port N             port to listen on (default 7681, 0 picks one)
  -i, --interface IF       network interface, such as lo, or IPv4 address
                           to listen on (default: all interfaces)
  -I, --index FILE         serve this page, such as one inktty wrote with
                           other flags, instead of the built-in one
  -W, --writable           let clients write to the command
  -O, --check-origin       refuse WebSocket requests from other origins
  -t, --client-option K=V  send a client option, such as cursorBlink=false
                           (repeatable)
  -T, --terminal-type T    TERM for the command (default xterm-256color)
  -s, --signal SIG         signal sent to the command when its client goes
                           away (default HUP)
  -w, --cwd DIR            working directory for the command
  -m, --max-clients N      most clients at a time (default 0: no limit)

Unlike ttyd, which sends only the client options given with -t, it also
sends these for e-ink by default:

  rendererType=dom           xterm's DOM renderer, which needs much
                             less memory than its canvas renderer
  cursorBlink=false          no redraws for a blinking cursor
  disableResizeOverlay=true  nor for a size overlay on every resize
  disableLeaveAlert=true     no "Leave site?" dialog on a reload
  minimumContrastRatio=7     darken text that has too little contrast
  theme={...}                black on white (inktty's theme.json)

-t replaces any of them, and the page's URL query overrides them, such
as ?rendererType=canvas.

  --eink=false             send only the -t options, as ttyd does

Login (not in ttyd), for a server reachable from the internet, such as
behind Tailscale Funnel. Without --auth, the server is for a LAN: it
refuses every request that came through a proxy, such as tailscaled for
Funnel.

  --auth FILE              require a login with the passphrase that
                           "inktty passwd FILE" made
  --origin URL             the address browsers use, such as
                           https://pc.example.ts.net (required with
                           --auth); only pages from it may log in and open
                           the WebSocket, which replaces -O
  --session D              how long a login lasts (default 720h)
`

// theme is the light xterm theme of the e-ink client options. It sets
// every color ttyd's dark default theme sets, because ttyd's page merges a
// theme into the one it has.
//
//go:embed theme.json
var theme string

// einkOptions returns the client options "inktty serve" sends unless
// --eink=false, as -t arguments, which may replace any of them.
//
//   - The DOM renderer took about 5 MB per terminal in Chrome at the
//     Kindle Scribe 3's size, where the canvas renderer took about 185 MB,
//     and it was faster there.
//   - No cursor blink, and no size overlay on every resize, such as when
//     the on-screen keyboard opens: each would be a needless e-ink redraw.
//   - No "Leave site?" dialog, which ttyd's page opens on a reload once
//     something was typed. On the device a reload hung the browser, and
//     this dialog is the likely cause.
//   - minimumContrastRatio makes xterm darken any text color, truecolor
//     included, that has less contrast with its cell's background (7 is
//     WCAG AAA).
func einkOptions() []string {
	return []string{
		"rendererType=dom",
		"cursorBlink=false",
		"disableResizeOverlay=true",
		"disableLeaveAlert=true",
		"minimumContrastRatio=7",
		"theme=" + theme,
	}
}

// optionArgs collects -t arguments, checked as ttyd.ClientOptions.Set
// checks them.
type optionArgs []string

func (a *optionArgs) String() string { return strings.Join(*a, " ") }

func (a *optionArgs) Set(s string) error {
	if err := new(ttyd.ClientOptions).Set(s); err != nil {
		return err
	}
	*a = append(*a, s)
	return nil
}

// serveConfig is what "inktty serve" was asked to do.
type serveConfig struct {
	addr string // host:port to listen on
	opts ttyd.Options
	eink bool // the e-ink client options are sent

	// With --auth.
	auth    *authSecret
	origin  string // as parseOrigin returns it
	session time.Duration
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
		optArgs     optionArgs
		eink        bool
		term        string
		sig         string
		cwd         string
		maxClients  int
		authFile    string
		origin      string
		session     time.Duration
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
		fs.Var(&optArgs, n, "")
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
	fs.BoolVar(&eink, "eink", true, "")
	fs.StringVar(&authFile, "auth", "", "")
	fs.StringVar(&origin, "origin", "", "")
	fs.DurationVar(&session, "session", defaultSession, "")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}

	if fs.NArg() == 0 {
		return nil, errors.New("missing start command")
	}
	// -t replaces a default in place, so the defaults keep their order.
	var copts ttyd.ClientOptions
	if eink {
		optArgs = append(einkOptions(), optArgs...)
	}
	for _, s := range optArgs {
		if err := copts.Set(s); err != nil {
			return nil, err
		}
	}
	var page string
	if index == "" {
		var err error
		if page, err = builtinPage(); err != nil {
			return nil, err
		}
	}
	// As ttyd does for -I.
	for _, p := range []*string{&index, &authFile} {
		if strings.HasPrefix(*p, "~/") {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, err
			}
			*p = filepath.Join(home, (*p)[2:])
		}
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
	var secret *authSecret
	switch {
	case authFile != "":
		if origin == "" {
			return nil, errors.New("--auth needs --origin, the address browsers use, such as https://pc.example.ts.net")
		}
		if origin, err = parseOrigin(origin); err != nil {
			return nil, err
		}
		if session < time.Minute {
			return nil, fmt.Errorf("--session %v: too short", session)
		}
		if secret, err = readAuthFile(authFile); err != nil {
			return nil, err
		}
		// The login checks the WebSocket's origin against --origin. ttyd's
		// check compares it with the Host header, which a proxy in front,
		// such as tailscaled, may change, and the request's scheme, which
		// is http behind a proxy that terminates TLS.
		checkOrigin = false
	case origin != "":
		return nil, errors.New("--origin is only used with --auth")
	}

	return &serveConfig{
		auth:    secret,
		origin:  origin,
		session: session,
		addr:    addr,
		eink:    eink,
		opts: ttyd.Options{
			Command:       fs.Args(),
			Index:         index,
			Page:          page,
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

// serveHandler returns the handler "inktty serve" runs: srv behind the
// login with --auth, else behind lanOnly.
func serveHandler(cfg *serveConfig, srv http.Handler, logger *log.Logger) http.Handler {
	if cfg.auth != nil {
		return newAuthHandler(cfg.auth, cfg.origin, cfg.session, srv, logger)
	}
	return &lanOnly{next: srv, log: logger}
}

// proxyHeaders are request headers that reverse proxies add. tailscaled
// 1.106.6 (ipn/ipnlocal/serve.go, addProxyForwardedHeaders and
// addTailscaleIdentityHeaders) sets X-Forwarded-Host and X-Forwarded-For
// on every request it forwards for Tailscale Serve and Funnel, and
// Tailscale-Funnel-Request on Funnel's, and drops clients' copies of
// these.
var proxyHeaders = []string{
	"Forwarded",
	"X-Forwarded-For",
	"X-Forwarded-Host",
	"X-Forwarded-Proto",
	"X-Real-Ip",
	"Tailscale-Funnel-Request",
}

// lanOnly refuses requests that came through a reverse proxy. Without
// --auth, "inktty serve" is for a LAN, and a proxy may put it on the
// internet, such as Tailscale Funnel forwarding to it on loopback. ttyd's
// -O doesn't help there: it keeps other sites' pages out of the
// WebSocket, but a client that isn't a browser sends any Origin it likes.
// A proxy that adds none of proxyHeaders gets through.
type lanOnly struct {
	next http.Handler
	log  *log.Logger
}

const lanOnlyText = `inktty serve: this request came through a proxy, and the server has no login.
Without --auth it is for a LAN only. To reach it through a proxy, such as
Tailscale Funnel, start it with --auth and --origin.
`

func (h *lanOnly) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	for _, k := range proxyHeaders {
		if _, ok := r.Header[k]; ok {
			h.log.Printf("refuse to serve %s through a proxy (%s) without --auth - %s", r.URL.EscapedPath(), k, r.RemoteAddr)
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, lanOnlyText)
			return
		}
	}
	h.next.ServeHTTP(w, r)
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
	if cfg.opts.Index == "" {
		logger.Printf(" Page: built in, ttyd 1.7.7's, rewritten by inktty (%d bytes)", len(cfg.opts.Page))
	}
	if cfg.eink {
		logger.Printf(" Client options: e-ink defaults, then -t")
	} else {
		logger.Printf(" Client options: -t only (--eink=false)")
	}
	logger.Printf(" Listening on port: %d (%s)", ln.Addr().(*net.TCPAddr).Port, ln.Addr())

	handler := serveHandler(cfg, srv, logger)
	if cfg.auth != nil {
		logger.Printf(" Login: on, origin %s, sessions last %v", cfg.origin, cfg.session)
	} else {
		logger.Printf(" Login: off, so requests through a proxy are refused")
	}

	hs := &http.Server{
		Handler:           handler,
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
