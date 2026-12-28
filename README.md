# inktty

[![Go Reference](https://pkg.go.dev/badge/modernc.org/inktty.svg)](https://pkg.go.dev/modernc.org/inktty)

The repository you are currently viewing might be a mirror. Please review the guidelines below based on where you are viewing this:

| Platform | Role | Contributing Guidelines |
| :--- | :--- | :--- |
| **GitLab** | **Primary Source** | This is the canonical repository (`cznic/inktty`), where development happens. |
| **GitHub** | **Mirror** | This is a mirror (`modernc-org/inktty`). We **do accept** Issues and Pull Requests here for your convenience! <br> *Note: PRs submitted here will be manually merged into the GitLab source, so please allow extra time for processing.* |

![heart](sponsors/heart.png "heart")
[Github Sponsors Account](https://github.com/sponsors/j-modernc-org) /  j-modernc-org

---

inktty makes the web terminal of [ttyd](https://github.com/tsl0922/ttyd)
usable in the built-in browser of the Kindle Scribe (3rd generation), and
in similar e-reader browsers that have no physical keyboard. It can also
serve the terminal itself, with a login, so that you can reach your
computer's shell from the e-reader away from home.

**Status:** an early release. Used and tested on a Kindle
Scribe 3, at home and remotely through Tailscale Funnel. Linux only (see
Requirements).

<img src="screenshot.png" alt="mc in the Kindle Scribe 3's browser, with the key and tab bar above the on-screen keyboard" width="500">

*mc in the Kindle Scribe 3's browser, served by `inktty serve` through
Tailscale Funnel, with the key and tab bar above the on-screen keyboard.*

## What it does

ttyd serves its terminal as one HTML page. inktty has ttyd 1.7.7's page
built in and changes it, and `inktty serve`, a Go port of ttyd's server,
serves the changed page. inktty can also write it to a file, which ttyd
serves with its `-I` option.

- **No blank page.** The Kindle Scribe 3 browser has no WebAssembly.
  xterm.js's image addon, part of ttyd's page, reads the global
  `WebAssembly` while the page loads, so the whole script fails and the
  page stays blank. inktty adds a stub that lets the page load. Images in
  the terminal (sixel) stay unavailable, so keep ttyd's `enableSixel` off.
- **Key bar.** A bar at the bottom of the screen has the keys the
  on-screen keyboard lacks: Esc, Shift+Tab, Tab, the arrows (in vim
  order: left, down, up, right), Ctrl-C and Enter. Pressing a key doesn't
  move the focus, so the on-screen keyboard stays as it is.
- **On-screen keyboard.** On the Kindle Scribe 3 the keyboard covers the
  bottom of the window instead of shrinking it. While it is open, the bar
  sits above it and the terminal shrinks to the part still visible; when
  it closes, the terminal grows back.
- **Tabs.** The browser has no tabs, so the bar has its own. "+" opens
  another terminal with its own shell, a hidden tab that prints something
  gets a `*`, and the close button closes the current tab after a second
  tap. Closing a tab, or reloading the page, ends its shell. There are at
  most 8 tabs; `?inkttyMaxTabs=<n>` in the page's URL sets another limit.
- **Drag scrolling.** Dragging the terminal up or down with a finger or
  the pen scrolls it, as a mouse wheel would: through the scrollback in a
  shell, with wheel events in programs that use the mouse (vim with
  `mouse` set, mc), and with the arrow keys in other full-screen programs
  (less). Tapping still clicks.
- **E-ink settings.** `inktty serve` gives the terminal a black on
  white theme and makes xterm.js darken text that has too little
  contrast. It turns off the cursor blink and ttyd's size overlay, to
  save redraws, and the "Leave site?" dialog on reloads. It uses
  xterm.js's DOM renderer, which in Chrome at the device's size took
  about 5 MB per terminal, where the canvas renderer took about 185 MB.
  `?rendererType=canvas` in the page's URL switches back. Its `-t`
  option changes any of these settings, and `--eink=false` leaves them
  all out, as ttyd does.
- **Login.** `inktty serve --auth` requires a passphrase, for remote
  access (see below).
- **Diagnostics.** The device's browser has no developer tools, so the
  page reports script errors and the browser's features to the server, as
  requests that show up in its log.

## Requirements

- Linux. `inktty serve`, and with it the login, runs only on Linux. The
  rest of inktty builds anywhere Go does, and ttyd can serve the page it
  writes, but only Linux is tested.
- Go 1.24 or newer, to build inktty.
- ttyd itself only to serve the page with ttyd instead of `inktty serve`,
  or to rewrite the page of a running ttyd (`-url`). Versions other than
  1.7.7 are not tested; inktty refuses a page whose structure it doesn't
  recognize.
- For remote access, Tailscale, with Funnel.
- esbuild, only for `-lower` (see Options).

## Usage

Build inktty:

```sh
git clone https://gitlab.com/cznic/inktty.git
cd inktty
go build
```

The examples below use `serve.sh`, from the repository. The program is
all it needs, so `go install modernc.org/inktty@latest` works too:
`inktty serve -W -O bash` does what `./serve.sh` does, and takes the
same arguments before `bash`. That serves the terminal with the e-ink
settings, on all interfaces and without a login (see Security).

### On a LAN you trust

```sh
./serve.sh
```

Then open `http://<your computer's LAN address>:7681/` in the e-reader's
browser. This has no login: see Security.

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

2. Install Tailscale on the computer and log in (`tailscale up`). On a
   system without systemd, such as Devuan, start `tailscaled` from an
   init script of your own.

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

### `inktty serve` and `serve.sh`

`serve.sh` runs `inktty serve`, a Go port of ttyd 1.7.7's server
(`internal/ttyd`), with `bash` as the command, `-W` (a writable shell)
and `-O` (WebSockets only from its own page). It serves the page built
into inktty, so after a change to inktty, `go build` is all it takes.
Its arguments go to the server, before the command, for example
`./serve.sh -p 7682`, or `./serve.sh -I page.html` to serve a page
inktty wrote with other options. `inktty serve` takes a subset of
ttyd's options, with the same names, the login options and
`--eink=false`; `./inktty serve -h` lists them, and the e-ink settings.
The server's other differences from ttyd are listed in the package
documentation of `internal/ttyd`.

`INKTTY_SERVER=ttyd ./serve.sh` serves the page with ttyd instead, with
the same settings but without the login. ttyd needs the page in a file:
`./inktty` writes it to `inktty.html`.

## Options

The options of `inktty`, which writes the page to a file. It starts from
ttyd 1.7.7's page, built in, unless `-url` or `-in` is given:

```
-url URL        rewrite the page of a running ttyd, such as http://127.0.0.1:7681/
-in FILE        rewrite the page in FILE
-o FILE         output file (default inktty.html)
-toolbar=false  leave out the key and tab bar
-diag=false     leave out the diagnostics reporter
-lower          rewrite the page's script into older JavaScript with esbuild
-target T       esbuild target for -lower (default chrome66)
-esbuild PATH   the esbuild binary (default esbuild, from PATH)
```

ttyd's page uses JavaScript syntax that needs Chrome 80 or newer. `-lower`
is meant for older browsers. The Kindle Scribe 3 doesn't need it, and it
is not tested on an old browser.

## Diagnostics

Each report is a request for `/__inktty/<seq>/<kind>/<text>`, which
`inktty serve` and ttyd log as `HTTP /__inktty/... - <address>` and
answer with 404. The reports include script errors, the browser's user
agent and feature level, the window size, and tabs opened and closed.
They go only to the server of the page. `-diag=false` turns them off.

## Security

The page is a shell on your computer, as the user who runs the server.

**Without `--auth`, `serve.sh` is for a LAN you trust only.** The server
listens on all interfaces with no authentication and no TLS, and the
`-W` option makes the shell writable: anyone who can reach the port gets
the shell. Don't forward the port, and stop the server when you're done.

Without `--auth`, `inktty serve` refuses every request that came through
a proxy, with a message that says to use `--auth`. So if Tailscale
Funnel is still on, the public address gets that message instead of
your shell. It recognizes a proxy by the headers it adds, such as
`X-Forwarded-For`, which tailscaled adds to every request. A proxy that
adds none, and a port forward, aren't detected.

With `--auth`, behind Tailscale Funnel:

- The address is public: anyone can find it (TLS certificates are
  published in Certificate Transparency logs) and reach the login page.
  Everything else needs a session: the terminal page, `/token`, the
  WebSocket and the reports.
- The passphrase is generated, 100 random bits. The auth file holds a
  PBKDF2-SHA256 hash of it and the key that signs session cookies, and
  the server refuses the file if others than its owner may read it.
- The session cookie is `HttpOnly`, `Secure` and `SameSite=Lax`, so a
  link from another site, such as a favorite on the browser's home page,
  still finds you logged in. Logins, logouts and WebSockets must come
  from the `--origin` page, so another site can open the terminal page
  but can't read it or type into the shell.
- A client gets 5 failed logins per 15 minutes. Behind a proxy on
  loopback, such as tailscaled, the client is the last address in
  `X-Forwarded-For`.
- A logout ends the session in that browser only. A stolen cookie stays
  good until it expires or `inktty passwd -f` changes the key.
- Whoever logs in gets the shell. Running the server as a dedicated user
  without sudo limits what a stolen session can do.

## Trademarks

Kindle and Kindle Scribe are trademarks of Amazon.com, Inc. or its
affiliates. inktty is not affiliated with or endorsed by Amazon.

## License

BSD-style; see [LICENSE](LICENSE). `internal/ttyd` is derived from ttyd,
which is MIT licensed; see
[internal/ttyd/LICENSE-TTYD](internal/ttyd/LICENSE-TTYD).

`internal/ttyd/index.html` is ttyd 1.7.7's page, unchanged. It bundles
xterm.js, preact and other packages, under the MIT and Apache 2.0
licenses; [internal/ttyd/THIRD-PARTY.txt](internal/ttyd/THIRD-PARTY.txt)
lists them, with their license texts.
