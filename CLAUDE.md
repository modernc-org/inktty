# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

inktty (module `modernc.org/inktty`) makes ttyd's web terminal usable in the
built-in browser of the Kindle Scribe 3rd generation, and in similar
e-reader browsers without a physical keyboard. It rewrites the page that
ttyd 1.7.7 serves, and the result is served with `ttyd -I`, or with
`inktty serve`, a Go port of ttyd 1.7.7's server side (`internal/ttyd`,
Linux only). README.md covers usage.

- Keep "Kindle" out of names: it's Amazon's trademark. Saying the project
  targets the Kindle Scribe is fine.
- Check claims against sources, code or tests, and say what is verified and
  what is not. Several facts below are marked as hypotheses.
- `serve.sh` is an insecure, LAN-only proof of concept by design. Remote
  access comes later (see Security).

## Build and test

```sh
go build                                     # writes ./inktty
go test ./...
go test -run 'TestRewriteErrors/unclosed' -v # one subtest
gofmt -l . && go vet ./...
```

- The tests need neither ttyd nor esbuild. `TestScriptsES5` parses the
  injected scripts with acorn at ES5. It runs only if `node` has the
  `acorn` module (Debian: `node-acorn`) and skips otherwise.
- `internal/ttyd`'s session tests need Linux. They run the test binary
  itself in a pty as the command (`helper` in `session_linux_test.go`),
  and take about 3 s.
- `head.html` and `toolbar.js` are embedded with `go:embed`, so rebuild
  after changing them.
- `inktty` and `inktty.html` are build output. `.private/` holds local notes
  and is never committed (`.gitignore`).
- To get ttyd's page without exposing a shell, run ttyd on loopback,
  read-only, with a harmless command, on a free port:
  `ttyd -i lo -p 7699 true`, then `./inktty -url http://127.0.0.1:7699/`.
  If the port belongs to a running `serve.sh`, you get an already rewritten
  page, which inktty refuses.
- No test in the repo runs the scripts in a browser. After changing them,
  test in headless Chrome:
  - `--js-flags=--jitless` makes `WebAssembly` undefined, as on the Kindle.
    `--js-flags=--no-expose-wasm` does not (Chrome 156).
  - `--window-size=993,1209 --force-device-scale-factor=2` matches the
    Kindle's viewport.
  - `--virtual-time-budget` with `--dump-dom` doesn't wait for WebSocket
    data, so the terminal looks empty. Drive the page over the DevTools
    protocol and read `window.term`'s buffer instead.
  - For input tests, run a program as ttyd's command that puts the pty in
    raw mode and prints the hex of what it reads. ttyd needs `-W` for
    input.

## Code map

- `main.go`: `run()` calls `readPage`, then
  `rewrite(page, headScript(diag, toolbar), transform)`, then `writeFile`
  (a temp file and rename). `rewrite` is a pure string function. The
  transform (identity, or esbuild with `-lower`) is where the tests plug
  in.
- `head.html`: an ES5 script inserted right after `<head>`. It holds the
  polyfills, the `WebAssembly` stub and the diagnostics reporter.
- `toolbar.js`: ES5, inserted after `head.html` unless `-toolbar=false`. It
  holds the key and tab bar.
- `serve.go`: `inktty serve`. `parseServeArgs` maps ttyd's option names
  (short and long) to `ttyd.Options`, `listenAddr` resolves `-i`/`-p`, and
  `serve` runs an `http.Server` until SIGINT or SIGTERM.
- `internal/ttyd`: the port of ttyd's server. Its package comment lists
  the protocol and every difference from ttyd 1.7.7. `server.go` has
  `Options`, `New`, the HTTP endpoints and the origin check;
  `session.go` one WebSocket client and its process; `pty_linux.go` the
  pty and the spawn; `options.go` `-t` and `-s` parsing. `LICENSE-TTYD` is
  ttyd's MIT license; files derived from ttyd say so in their header.
- `serve.sh`: runs ttyd with `inktty.html` and the e-ink options.
- `theme.json`: the light xterm theme `serve.sh` passes with `-t`.

Invariants:

- `rewrite` matches the literal strings `<head>` and
  `<script type="text/javascript">`. It refuses a page with any number of
  them other than one, the script before `<head>`, an unclosed script, an
  already rewritten page, or transformed JS containing `</script`. Tags
  spelled differently are not counted, so a page that doesn't match
  exactly is refused, not half rewritten.
- "Already rewritten" means the page contains `reportPath` (`/__inktty/`).
  `head.html` contains it with or without diag, so keep it there.
  `TestRewriteTwiceRefused` covers all flag combinations.
- The injected scripts must stay ES5 (`TestScriptsES5`), contain no
  `</script`, `<!--` or `<script` (`TestScriptsHTMLSafe`), and stay ASCII:
  write `\u` escapes.
- `-diag=false` is a text replacement of the `/*DIAG*/true` marker in
  `head.html` (`TestHeadScriptDiagToggle`).
- `internal/ttyd` must keep working with ttyd 1.7.7's page as it is: same
  endpoints, messages, binary frames and first message. Behavior that
  differs from ttyd goes in the package comment.
- The session's read loop never blocks on the pty. Input goes through a
  queue (`queueInput`, `writePTY`): a command that doesn't read may be
  blocked on output that waits for the client's RESUME
  (`TestInputBacklogWhilePaused`).
- Auth and TLS, when they come, wrap the `ttyd.Server` handler in the main
  package; `internal/ttyd` keeps only what ttyd itself does.

## Why ttyd's page needs rewriting

Checked in ttyd 1.7.7's page and source (github.com/tsl0922/ttyd, tag 1.7.7):

- The page is one HTML file with a single inline
  `<script type="text/javascript">` of about 722 KB (xterm.js 5.4 and
  ttyd's preact app).
- **WebAssembly:** xterm's image addon (sixel and inline images) is in the
  bundle. Its `InWasm` helper reads the global `WebAssembly` when it's
  defined (`const i=WebAssembly`), and a module calls it while the bundle
  loads. Without WebAssembly, as on the Kindle, the whole script dies with
  `ReferenceError: WebAssembly is not defined`, and the page stays blank.
  ttyd creates the addon only when the client option `enableSixel` is set
  (default false). The bundle's other four uses of `WebAssembly` are inside
  the image decoders. So `head.html` defines a stub whose functions throw,
  and `enableSixel` must stay off.
- **Older browsers:** the bundle needs ES2020. The first failure under
  ES2019 is optional chaining at column 351. It also uses `globalThis` and
  `queueMicrotask` (Chrome 71) unguarded. `head.html` polyfills both, and
  `-lower` runs esbuild to a lower `-target` (default `chrome66`). The
  Kindle Scribe 3 needs neither, so `-lower` is off by default.
- ttyd's `access_log()` logs every HTTP request path, before routing, as
  `HTTP <path> - <ip>`; unknown paths get a 404. `-I <file>` serves the file
  uncompressed as `text/html`. On mount, the app fetches `/token`, then
  opens the WebSocket `/ws` (subprotocol `tty`). A missing `/token` request
  means the script died first.
- Client options:
  - `-t key=value` values are parsed as JSON where possible.
  - Unknown keys go to xterm's `term.options`, and object values are merged
    into the existing value with `Object.assign`. So a theme must set every
    color ttyd's dark default sets.
  - URL query parameters override options (`parseOptsFromUrlQuery`). A
    boolean becomes true only for `true` or `1`. An unknown key is passed on
    as a string option, with a console warning.
- Hooks the bar relies on:
  - The app sets `window.term` (the xterm `Terminal`) and
    `window.term.fit()`, and refits on every window `resize`.
  - It sends `term.onData` to the WebSocket. `term.input(data, true)` calls
    `coreService.triggerDataEvent`, so it takes the same path as typing.
  - `term.modes.applicationCursorKeysMode` and `term.onWriteParsed` exist.
  - The page has no viewport meta tag.
- Found while porting, and checked against ttyd 1.7.7 and Chrome 156:
  - The client's PAUSE does nothing: `pty_pause` returns early because
    `process->paused` is set at spawn and never cleared. Only one read is
    in flight at a time.
  - A nonzero exit code closes the WebSocket with 1006, which a close
    frame must not carry. Chrome treats that as a protocol error, fires
    `error`, and the page sets `doReconnect = false`, so it shows "Press
    Enter to Reconnect" as for exit 0. Any other non-1000 code would make
    the page reconnect at once, in a loop if the command fails again.
  - `-t` cuts a value at a second `=`.
  - ttyd's master (unreleased, August 2026) adds a viewport meta tag to the
    page; 1.7.7's page has none.
- ttyd shows a "COLSxROWS" overlay on every resize unless
  `disableResizeOverlay` is set. `serve.sh` sets it, because each overlay
  is an e-ink redraw (for example when the on-screen keyboard opens).

## The Kindle Scribe 3 browser

Measured with the reporter in December 2026:

- The feature checks give Chrome 122 or newer. The user agent claims Chrome
  144.0.7559.0 on Android 12, in Android WebView style
  (`Version/4.0 Chrome/...`).
- There is no WebAssembly and no WebGL. WebSocket, fetch and
  ResizeObserver exist.
- Viewport 993x1209 CSS px, devicePixelRatio 2.
- Hypothesis, not verified: V8 runs jitless. In desktop Chrome,
  `--jitless` hides `WebAssembly` in exactly this way. Speed is fine either
  way: scrolling a long transcript takes well under a second per screen.
- The terminal renders and connects. The on-screen keyboard opens for
  xterm's textarea, and the terminal then ends right above it. That
  suggests the window shrinks rather than only the visual viewport, but it
  isn't confirmed (see the `viewport` reports).
- The on-screen keyboard has no Ctrl, Esc, Tab or arrow keys. Stock
  Bluetooth supports only audio, so there is no physical keyboard. As of
  August 2026 there was no jailbreak for 3rd-gen Scribes, so the stock
  browser is the only route.
- There are no developer tools, so diagnostics go back to the server.
- E-ink: avoid needless redraws (cursor blink off, no resize overlay, no
  spinners).

## Diagnostics reporter (`head.html`)

- Each report is an image beacon `GET /__inktty/<seq>/<kind>/<text>`. It
  shows up in ttyd's own log as `HTTP /__inktty/...` and gets a 404.
- The page origin is removed from `<text>`. Runs of characters outside
  ``[A-Za-z0-9._~!$'()*+,=:@-]`` become `_`, `..` becomes `.`, a leading `.`
  becomes `_`, and the text is cut at 400 characters.
- Kinds: `start`, `error` (`message @line:col`, with the line counted in
  the served HTML file), `stack`, `rejection`, `console` (wraps
  `console.error`), `chromium`, `env`, `ua`, `load`, and `state` (5 s
  after load: `.xterm` present, number of canvases, bar present). From
  `toolbar.js` come `tab` (`open,<n>,tabs=<count>` and `close,...`) and
  `viewport`.
- `chromium/min=..,max=..,missing=...` comes from syntax and API checks,
  each tied to the Chrome version that shipped the feature, from 66 to 122.
  They run before the polyfills, so the polyfills don't hide anything.
  `env` reports `wasm=undefined` on the Kindle, which is expected: it's
  measured before the stub.
- In a tab's iframe the kinds get a `t<n>.` prefix, and the one-time
  browser reports are left to the top-level page.
- `head.html` exports `report` as `window.__inkttyReport` for
  `toolbar.js`.
- To see the code at an `error/...@LINE:COL` report:
  `sed -n "${LINE}p" inktty.html | cut -c$((COL-80))-$((COL+80))`.

## Key and tab bar (`toolbar.js`)

- Only the top-level page has the bar, fixed at the bottom, 48 CSS px high.
  It shrinks `#terminal-container` to `calc(100% - 48px)`.
- Keys and the bytes they send:
  - Esc: `1b`; Shift+Tab: `1b 5b 5a`; Tab: `09`; Ctrl-C: `03`; Enter: `0d`.
  - Arrows, in vim order (left, down, up, right): `ESC [ D/B/A/C`, or
    `ESC O D/B/A/C` when DECCKM is on.

  They're sent with `term.input(seq, true)`. Buttons cancel `mousedown` and
  have `tabIndex=-1`, so the focus, and with it the on-screen keyboard,
  stays where it is.
- Tabs:
  - Tab 1 is the page's own terminal. "+" appends an iframe of the same page
    with `inkttyTab=<n>` added to the query. A page may not frame its own
    URL, and the check ignores the fragment, so it must be the query. Each
    tab has its own WebSocket and so its own ttyd process.
  - Hidden tabs use `visibility:hidden`, never `display:none`: a frame
    without size would make xterm resize the pty to the minimum.
  - Switching moves the focus to the new tab only if the old tab had it.
  - A hidden tab that prints gets a `*` (via `onWriteParsed`).
  - Closing a tab (not possible for tab 1) needs a second tap within 3 s.
  - Closing a tab, or the page, makes ttyd SIGHUP its process, so tabs
    don't survive a reload.
- `place()` lifts the bar above the on-screen keyboard if only the visual
  viewport shrinks. If the window shrinks, it does nothing.
- `viewport` reports, debounced and sent only on change, record what the
  device does.

## Light theme (`theme.json`, `serve.sh`)

- White background, black text, dark ANSI colors, visible selection.
- `minimumContrastRatio=7` makes xterm darken any text color, truecolor
  included, that has too little contrast with its cell's background. The
  canvas renderer honors it.
- Measured in headless Chrome as the darkest pixel per word (0 is black,
  255 is white), without and then with the ratio:
  - truecolor `rgb(220,220,220)`: 220, then 83;
  - ANSI bright yellow: 108, then 78;
  - dim `rgb(150,150,150)`: 202, then 135;
  - dim default color: 127 both times.

  Dim text is drawn at 50% opacity after the contrast adjustment, and no
  xterm option changes that.

## Verified so far

In headless Chrome 156 (jitless, Kindle-sized), against a real ttyd 1.7.7
serving `inktty.html` with `-I`:

- Without the stub, the page fails exactly as on the device. With it, the
  page fetches `/token`, connects, starts the process and renders
  (canvas). The page request was followed by `/token` after about 94 ms
  and the process start after about 120 ms, the same with or without JIT.
- The bar's 16 checks passed:
  - exact bytes for every key, including DECCKM arrows;
  - the focus kept through button presses;
  - tabs with separate processes and the same terminal size;
  - input routed only to the active tab;
  - the hidden-tab mark set and cleared;
  - the two-tap close, after which ttyd logged the SIGHUP;
  - no uncaught exceptions.
- ttyd served the `-I` file byte for byte, uncompressed even to a client
  that accepts gzip.

`inktty serve`, in the same setup, on 2026-12-08:

- All 16 checks of the bar passed, and the theme measurement gave the same
  values as with ttyd.
- With a small Go WebSocket client that acts like ttyd's page: the same
  title, client options and output as ttyd, and the same log lines.
  The one difference is the close code for a nonzero exit: 1000, by
  design. With the real page, an exit with 3 or 0 starts one process in
  8 s and no reconnect, as with ttyd.
- `internal/ttyd`'s tests pass, also with `-race`. Breaking the server on
  purpose made the right tests fail: PAUSE as a no-op, blocking pty
  writes in the read loop, and closing at once on exit.

On the device: the page, the light theme and the speed are confirmed. The
bar and the tabs are not tested there yet. `inktty serve` hasn't been used
on the device.

## Open questions and next steps

- Device test of the bar: does it sit above the on-screen keyboard? Do the
  buttons keep the keyboard open? Read the `viewport` reports.
- `serve.sh` still runs ttyd. Switch it to `inktty serve` after the device
  test of the bar, so that one test doesn't change two things.
- `inktty serve` needs ttyd once to get the page (`inktty -url`), because
  the page isn't embedded. Embedding it means committing ttyd's built page
  (xterm.js, preact, and more; MIT) or building it from ttyd's `html/`.
- Not ported: permessage-deflate (ttyd offers it; gorilla/websocket marks
  its support experimental) and gzip for the page.
- How many tabs the device's memory allows. Each tab loads the whole page
  (about 0.7 MB of script) and its own xterm.
- More keys (Ctrl-D, Ctrl-R, PgUp/PgDn) if needed.
- Shells that survive a reload would need something like tmux or dtach
  behind ttyd. Not planned.
- Remote access (see Security).

## Security

- The page is a remote shell; design it as one.
- `serve.sh` listens on all interfaces with no authentication and no TLS,
  and `-W` makes the shell writable. That's acceptable only for a LAN-only
  proof of concept. The decision was to make that work first and plan
  remote access afterwards.
- For remote access: the Kindle can't run a VPN client. Candidates are a
  Cloudflare Tunnel with Cloudflare Access (test the login flow in the
  Kindle browser) or a reverse proxy with TLS and inktty's own auth. It's
  unknown whether the Kindle browser accepts self-signed certificates or
  shows HTTP Basic auth prompts; a real domain with a Let's Encrypt DNS-01
  certificate is the alternative to self-signed. Use cookie session auth
  (HttpOnly, Secure, SameSite=Strict), check `Origin` on WebSocket upgrades
  (`serve.sh` passes `-O`), and rate-limit logins. Run the shell as a
  dedicated user without sudo, or in a container.
- ttyd 1.7.7 compares credentials with `strcmp`, keeps WebSocket
  fragments in an unbounded buffer before checking auth, and sends no
  framing headers. `inktty serve` has no auth yet; it limits message sizes
  and sends `frame-ancestors 'self'` and `X-Frame-Options: SAMEORIGIN`.
- The ttyd 1.7.7 static binary tested here reports MbedTLS 2.28.5. That
  branch stopped getting fixes at the end of 2024, so don't leave it
  reachable long term.

## References

- ttyd source, tag 1.7.7: https://github.com/tsl0922/ttyd
- Kindle browser is Chromium; launch script and files:
  https://www.mobileread.com/forums/showthread.php?p=4373152 and
  https://www.mobileread.com/forums/showthread.php?p=4373637
- Older web-terminal attempts on the Kindle browser:
  https://www.mobileread.com/forums/showthread.php?p=4106299
- Jailbreak status (3rd-gen Scribes not supported):
  https://blog.the-ebook-reader.com/2026/08/11/new-vera-jailbreak-released-for-latest-kindles-with-current-software/
