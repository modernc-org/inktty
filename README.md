# inktty

inktty makes the web terminal of [ttyd](https://github.com/tsl0922/ttyd)
usable in the built-in browser of the Kindle Scribe (3rd generation), and in
similar e-reader browsers that have no physical keyboard.

**Status:** proof of concept. On the device, the terminal, the light
theme, the key and tab bar, the fit above the on-screen keyboard, the DOM
renderer, 8 tabs and drag scrolling are tested. `serve.sh` alone is for a
trusted LAN only; the login for remote access (see Remote access) is new
and not tested on the device yet.

## What it does

ttyd serves its terminal as one HTML page. inktty takes that page from a
running ttyd, changes it, and writes a file that ttyd then serves with its
`-I` option. `inktty serve`, a Go port of ttyd's server, can serve it
instead (see below).

- **No blank page.** The Kindle Scribe 3 browser has no WebAssembly.
  xterm.js's image addon, which is part of ttyd's page, reads the global
  `WebAssembly` while the page loads, so the whole script fails and the
  page stays blank. inktty adds a stub that lets the page load. Images in
  the terminal (sixel) stay unavailable, so keep ttyd's `enableSixel` off.
- **Key bar.** A bar at the bottom of the screen has the keys the on-screen
  keyboard lacks: Esc, Shift+Tab, Tab, the arrows (in vim order: left,
  down, up, right), Ctrl-C and Enter. Pressing a key doesn't move the
  focus, so the on-screen keyboard stays as it is.
- **On-screen keyboard.** On the Kindle Scribe 3 the keyboard covers the
  bottom of the window rather than shrinking it. While it is open, the bar
  sits above it and the terminal shrinks to the part still visible, so no
  row stays hidden; when it closes, the terminal grows back. Each change
  resizes the terminal, and full-screen programs redraw.
- **Tabs.** The browser has no tabs, so the bar has its own. "+" opens
  another terminal with its own shell and the lowest free number, a hidden
  tab that prints something gets a `*`, and the close button closes the
  current tab after a second tap. Closing a tab, or reloading the page,
  ends its shell. There are at most 8 tabs, as many as were tested on the
  device with the DOM renderer (with xterm.js's canvas renderer, its
  browser ran out of memory at the 5th). `?inkttyMaxTabs=<n>` in the
  page's URL sets another limit.
- **Drag scrolling.** Dragging the terminal up or down with a finger or
  the pen scrolls it, as a mouse wheel would: through the scrollback in a
  shell, with wheel events in programs that use the mouse (vim with
  `mouse` set, mc), and with the arrow keys in other full-screen programs
  (less). Tapping still clicks.
- **Light theme.** `serve.sh` starts the server with a black on white
  theme and makes xterm.js darken text that has too little contrast. It
  also turns off the cursor blink and ttyd's size overlay, to save e-ink
  redraws, and the "Leave site?" dialog on reloads.
- **DOM renderer.** `serve.sh` uses xterm.js's DOM renderer. In Chrome at
  the device's size it took about 5 MB per terminal, where the canvas
  renderer took about 185 MB, and it was faster. `?rendererType=canvas` in
  the page's URL switches back.
- **Diagnostics.** The device's browser has no developer tools, so the page
  reports script errors and the browser's features back to the server,
  as requests that show up in its log.

## Requirements

- ttyd 1.7.7. Other versions are not tested. inktty refuses a page whose
  structure it doesn't recognize.
- Go 1.24 or newer to build inktty.
- Linux, for `inktty serve`.
- esbuild, only for `-lower` (see Options).

## Usage

Build inktty:

```sh
git clone https://gitlab.com/cznic/inktty.git
cd inktty
go build
```

Get ttyd's page from a ttyd that runs on loopback, read-only, with a command
that does nothing, so no shell is exposed (`lo` is Linux's loopback
interface):

```sh
ttyd -i lo -p 7699 true &
./inktty -url http://127.0.0.1:7699/
kill %1
```

This writes `inktty.html`. Serve it:

```sh
./serve.sh
```

and open `http://<your computer's LAN address>:7681/` in the e-reader's
browser. Arguments to `serve.sh` go to the server, for example
`./serve.sh -p 7682`.

### `inktty serve`

`serve.sh` serves the page with `inktty serve`, a Go port of ttyd 1.7.7's
server (`internal/ttyd`), so ttyd is needed only once, to get the page.
It takes a subset of ttyd's options, with the same names. `serve.sh` runs
it like this:

```sh
./inktty serve -I inktty.html -W -O \
	-t rendererType=dom -t cursorBlink=false -t disableLeaveAlert=true \
	-t disableResizeOverlay=true -t minimumContrastRatio=7 \
	-t "theme=$(cat theme.json)" bash
```

`./inktty serve -h` lists the options. It is new and not tested on the
device yet; `INKTTY_SERVER=ttyd ./serve.sh` runs ttyd instead, with the
same options. The differences from ttyd are listed in the package
documentation of `internal/ttyd`.

### Remote access

To reach the shell from anywhere, over public Wi-Fi or a phone's hotspot,
`inktty serve` can require a login, and [Tailscale
Funnel](https://tailscale.com/kb/1223/funnel) can give it a public HTTPS
address. The e-reader needs no app or VPN for that, the router no port
forward, and you no domain of your own. Funnel's relay forwards the
encrypted connection; TLS ends in tailscaled on your computer, so
Tailscale doesn't see the traffic.

1. Make a passphrase. Only a hash of it is stored, so write it down now:

   ```sh
   ./inktty passwd ~/.config/inktty/auth
   ```

2. Install Tailscale on the computer and log in (`tailscale up`). Devuan
   has no systemd, so start `tailscaled` from an init script of your own;
   community scripts exist, none is tested here.

3. Publish port 7681 with Funnel. The first time, the command tells you
   how to turn on HTTPS certificates and Funnel for your tailnet. It
   prints the public address, `https://<computer>.<tailnet>.ts.net/`:

   ```sh
   tailscale funnel --bg 7681
   ```

4. Serve on loopback only, with the login. The origin is that address:

   ```sh
   ./serve.sh -i lo --auth ~/.config/inktty/auth \
   	--origin https://<computer>.<tailnet>.ts.net
   ```

5. Open the address in the e-reader's browser, log in, and bookmark it.

Dashes, spaces and capitals don't matter in the passphrase. A login lasts
30 days in that browser (`--session` changes it), or until you log out at
`/logout`. `./inktty passwd -f ~/.config/inktty/auth` makes a new
passphrase and ends every session; restart the server after it.
`tailscale funnel status` shows what is published, and
`tailscale funnel reset` stops it.

## Options

```
-url URL        a running ttyd's page (default http://127.0.0.1:7681/)
-in FILE        read the page from FILE instead of -url
-o FILE         output file (default inktty.html)
-toolbar=false  leave out the key and tab bar
-diag=false     leave out the diagnostics reporter
-lower          rewrite the page's script into older JavaScript with esbuild
-target T       esbuild target for -lower (default chrome66)
-esbuild PATH   the esbuild binary (default esbuild, from PATH)
```

ttyd's page uses JavaScript syntax that needs Chrome 80 or newer. `-lower`
is meant for older browsers.
The Kindle Scribe 3 doesn't need it, and it is not tested on an old browser.

## Diagnostics

Each report is a request for `/__inktty/<seq>/<kind>/<text>`, which ttyd
(and `inktty serve`) logs as `HTTP /__inktty/... - <address>` and answers
with 404. The reports
include script errors, the browser's user agent and feature level, the
window size, and tabs opened and closed. They go only to the server of
the page. `-diag=false` turns them off.

## Security

**`serve.sh` without `--auth` is insecure.** Its server, `inktty serve`
or ttyd, listens on all interfaces with no authentication and no TLS, and
the `-W` option makes the shell writable: anyone who can reach the port
gets a shell as the user who runs `serve.sh`. Use it only on a LAN you
trust, don't forward the port, and stop it when you're done.

With `--auth` (see Remote access):

- The Funnel address is public: anyone can find it (TLS certificates are
  published in Certificate Transparency logs) and reach the login page.
  Everything else needs a session: the terminal page, `/token`, the
  WebSocket and the reports.
- The passphrase is generated, 100 random bits. The auth file holds a
  PBKDF2-SHA256 hash of it and the key that signs session cookies, and
  the server refuses the file if others than its owner may read it.
- The session cookie is `HttpOnly`, `Secure` (with an https origin) and
  `SameSite=Strict`. Logins, logouts and WebSockets must come from the
  `--origin` page. A client gets 5 failed logins per 15 minutes; behind
  a proxy on loopback, such as tailscaled, the client is the last address
  in `X-Forwarded-For`.
- A logout ends the session in that browser only; a stolen cookie stays
  good until it expires or `inktty passwd -f` changes the key.
- Whoever logs in gets a shell as the user who runs the server. A
  dedicated user without sudo limits what a stolen session can do.

## Trademarks

Kindle and Kindle Scribe are trademarks of Amazon.com, Inc. or its
affiliates. inktty is not affiliated with or endorsed by Amazon.

## License

BSD-style; see [LICENSE](LICENSE). `internal/ttyd` is derived from ttyd,
which is MIT licensed; see [internal/ttyd/LICENSE-TTYD](internal/ttyd/LICENSE-TTYD).
