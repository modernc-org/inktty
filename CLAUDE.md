# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

inktty (module `modernc.org/inktty`) makes ttyd's web terminal usable in the
built-in browser of the Kindle Scribe 3rd generation, and in similar
e-reader browsers without a physical keyboard. It rewrites the page that
ttyd 1.7.7 serves, which is built in (`internal/ttyd/index.html`, since
2026-12-27). `inktty serve`, a Go port of ttyd 1.7.7's server side
(`internal/ttyd`, Linux only), serves the result without `-I`; `inktty`
writes it to a file for `ttyd -I`. README.md covers usage.

- Keep "Kindle" out of names: it's Amazon's trademark. Saying the project
  targets the Kindle Scribe is fine.
- Check claims against sources, code or tests, and say what is verified and
  what is not. Several facts below are marked as hypotheses.
- `serve.sh` without `--auth` is an insecure, LAN-only proof of concept
  by design. Remote access is `inktty serve --auth` on loopback behind
  Tailscale Funnel (see Security), the user's choice of 2026-12-26.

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
- Go 1.24 or newer: `auth.go` uses `crypto/pbkdf2`.
- `internal/ttyd`'s session tests need Linux. They run the test binary
  itself in a pty as the command (`helper` in `session_linux_test.go`),
  and take about 3 s.
- `head.html`, `toolbar.js` and ttyd's page are embedded with
  `go:embed`, so rebuild after changing them; `serve.sh` then serves the
  new page.
- `inktty` and `inktty.html` are build output. `./inktty` writes
  `inktty.html` from the built-in page, byte for byte what `inktty serve`
  serves without `-I`. `.private/` holds local notes and is never
  committed (`.gitignore`).
- To get the page of a running ttyd without exposing a shell, run ttyd on
  loopback, read-only, with a harmless command, on a free port:
  `ttyd -i lo -p 7699 true`, then `./inktty -url http://127.0.0.1:7699/`.
  If the port belongs to a running `serve.sh`, you get an already rewritten
  page, which inktty refuses.
- The browser harness (`.private/harness`, not committed) serves
  `inktty.html` with `-I`; `SERVER=inktty PAGE=builtin` serves the
  built-in page instead. With `SERVER=inktty`, `uitest.sh` passes no
  `-t` options, so the e-ink defaults are what it tests.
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

## Repository, releases and the GitHub mirror

- gitlab.com/cznic/inktty is canonical, public since 2026-12-26. Push to
  `origin` (GitLab) only.
- github.com/modernc-org/inktty is a mirror: a GitLab push mirror, as for
  modernc.org/sqlite (password auth with the user's GitHub token, which
  GitLab masks; keep divergent refs on; all branches). The user added it
  in GitLab's settings on 2026-12-26; its first update pushed `master`
  and `v0.1.0` within seconds. With ogo, tags have taken about 3 minutes
  longer than branches, so check with `git ls-remote
  https://github.com/modernc-org/inktty` before relying on a tag there.
- The README's table says GitHub takes issues and pull requests; they
  are merged into GitLab by hand.
- The GitHub repo has a description ending in "Official mirror of
  gitlab.com/cznic/inktty - issues and PRs welcome here.", the homepage
  https://pkg.go.dev/modernc.org/inktty and topics; GitLab has the same
  description without that sentence. `.github/FUNDING.yml` gives the
  GitHub mirror its Sponsor button.
- Releases are annotated tags (`git tag -a vX.Y.Z -m vX.Y.Z`), as in
  libc and ccgo. v0.1.0 (75de25f, 2026-12-26), v0.2.0 (2026-12-26:
  the `SameSite=Lax` cookie and the `/login` redirect, the mirror table
  and the screenshot) and v0.3.0 (60eae3b, 2026-12-28: the built-in
  page, the e-ink client options as defaults, the proxy guard without
  `--auth`) are in the Go module proxy; the vanity path
  `modernc.org/inktty` resolves to the GitLab repo. Since v0.3.0, `go
  install modernc.org/inktty@latest` alone gives a working `inktty
  serve`, with neither ttyd nor the repository (checked 2026-12-28 with
  an empty module cache: the page byte for byte as `./inktty` writes it,
  the e-ink defaults, and 403 through a proxy). The README's status names no version, so
  a release needs no README change.
- The README follows sqlite's header (mirror table, Go Reference badge,
  GitHub Sponsors line with `sponsors/heart.png`) without the LiberaPay
  badges, at the user's request.

## Code map

- `main.go`: `run()` calls `readPage`, then
  `rewrite(page, headScript(diag, toolbar), transform)`, then `writeFile`
  (a temp file and rename). `rewrite` is a pure string function. The
  transform (identity, or esbuild with `-lower`) is where the tests plug
  in.
- `head.html`: an ES5 script inserted right after `<head>`. It holds the
  polyfills, the `WebAssembly` stub and the diagnostics reporter.
- `toolbar.js`: ES5, inserted after `head.html` unless `-toolbar=false`. It
  holds the key and tab bar, drag scrolling, and the deferred first focus.
- `serve.go`: `inktty serve`. `parseServeArgs` maps ttyd's option names
  (short and long) to `ttyd.Options`, plus `--auth`, `--origin` and
  `--session`; without `-I` it sets `Options.Page` to `builtinPage()`
  (main.go: `ttyd.Page` rewritten with the default flags). Unless
  `--eink=false`, the client options start with `einkOptions()` (the
  DOM renderer, no cursor blink, no resize overlay, no leave alert,
  `minimumContrastRatio=7` and the embedded `theme.json`), and `-t`
  replaces them in place or adds others after them. ttyd sends no
  client options without `-t` (only `isWindows` on Windows). `listenAddr`
  resolves `-i`/`-p`, and `serve` runs an `http.Server` until SIGINT or
  SIGTERM, with `serveHandler`: the login with `--auth`, else `lanOnly`,
  which refuses requests that carry a proxy header (`proxyHeaders`).
- `auth.go`: the login (`authHandler`, wrapping the `ttyd.Server`
  handler) and `inktty passwd` (`passwdMain`). The auth file holds a
  PBKDF2-SHA256 hash of a generated passphrase and an HMAC key for
  session cookies.
- `internal/ttyd`: the port of ttyd's server. Its package comment lists
  the protocol and every difference from ttyd 1.7.7. `server.go` has
  `Options`, `New`, the HTTP endpoints and the origin check;
  `session.go` one WebSocket client and its process; `pty_linux.go` the
  pty and the spawn; `options.go` `-t` and `-s` parsing; `page.go` the
  embedded page (`Page`) and `memPage`, which serves a page from memory,
  gzip-compressed to clients that accept it, with an ETag. `LICENSE-TTYD`
  is ttyd's MIT license; files derived from ttyd say so in their header.
- `internal/ttyd/index.html`: ttyd 1.7.7's page, unchanged: `index_html`
  in ttyd's `src/html.h` at tag 1.7.7, gunzipped (729693 bytes). On
  2026-12-27 it was the same bytes that the ttyd 1.7.7 binary here serves
  and that `inktty.html` had been made from. `THIRD-PARTY.txt` next to it
  lists the 15 npm packages it bundles (versions from ttyd's
  `html/yarn.lock`) with their license files, taken from the npm
  tarballs: MIT, except zmodem.js and crc-32 (Apache-2.0, no NOTICE
  files; ttyd patches zmodem.js's `src/zsession.js`). The page itself
  has no license comments. `.gitattributes` marks it `-diff` and
  `linguist-vendored`.
- `serve.sh`: runs `inktty serve -W -O ... bash`, with the built-in page
  and the e-ink client options it sends by default, or with
  `INKTTY_SERVER=ttyd` ttyd with `-I inktty.html` and the same client
  options as `-t`. Its arguments go to the server before the command, so
  `./serve.sh -i lo -p 7699` keeps it on loopback, and `-I FILE` serves
  another page.
- `theme.json`: the light xterm theme, embedded for `einkOptions`;
  `serve.sh` passes it to ttyd with `-t`.
- `screenshot.png`: the device's own screenshot of 2026-12-26 (mc in the
  repository, `inktty serve` through Tailscale Funnel), scaled to 1000 px
  wide, 16 grays. Black boxes cover the machine and tailnet names in the
  address bar (`https://` and `.ts.net/` stay) and user@host in the
  shell prompt. The README shows it at 500 px. Raw screenshots stay out
  of the repository: they show the Funnel address. (7ce7c59 had an older
  one, vim over the LAN, with the LAN address covered.)
- `logo.png`: 256x256, rendered from an SVG with headless Chrome; the SVG
  is `.private/logo.svg` (not committed).
- `.github/FUNDING.yml`: the Sponsor button on the GitHub mirror, the
  same file as in modernc.org/sqlite. `sponsors/heart.png` is sqlite's,
  for the README.

Invariants:

- `einkOptions` (serve.go) and the `-t` options of `serve.sh`'s ttyd
  branch stay the same list. `TestEinkOptions` reads them from
  `serve.sh`, one per line (`-t name=value \`).
- `ttyd.Page` (`internal/ttyd/index.html`) stays ttyd 1.7.7's page byte
  for byte (`TestPageIsTtyds`); inktty's changes go in `head.html`,
  `toolbar.js` and `rewrite`. Another ttyd version means a new
  `index.html` from its `src/html.h`, a new `THIRD-PARTY.txt` (the
  packages, versions and licenses in its `html/yarn.lock`) and the new
  hash in the test.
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
- Auth wraps the `ttyd.Server` handler in the main package (`auth.go`),
  and so does `lanOnly` without `--auth` (serve.go); `internal/ttyd`
  keeps only what ttyd itself does. With `--auth`, ttyd's
  `-O` check (Origin against Host) is off, because a proxy may change the
  Host and the scheme; the login checks Origin against `--origin`
  instead. TLS is the proxy's (tailscaled's) job.
- The login pages must not send `Referrer-Policy: no-referrer`: Chrome
  then posts forms with `Origin: null`, and the login refuses every
  attempt (checked in headless Chrome).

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
  `disableResizeOverlay` is set. `inktty serve` sends it by default
  (`serve.sh` passes it to ttyd), because each overlay is an e-ink redraw (for example when the on-screen keyboard opens).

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
- The terminal renders and connects. The on-screen keyboard shrinks only
  the visual viewport: every `viewport` report on 2026-12-08 gave
  `inner=993x1209,vv=993x805@0`. So the keyboard covers the bottom 404 CSS
  px of the window, unless the bar's `place()` fits the terminal above it.
- Memory: with the canvas renderer, 4 terminals worked; opening a 5th tab
  ran the browser out of memory, and it closed, ending every shell.
- A reload after typing hung the browser until it was closed and
  reopened. ttyd's page opens a beforeunload "Leave site?" dialog then
  (checked in headless Chrome), which is the likely cause; `inktty
  serve` sends `disableLeaveAlert` by default. Not yet confirmed on the device.
- The on-screen keyboard has no Ctrl, Esc, Tab or arrow keys. Stock
  Bluetooth supports only audio, so there is no physical keyboard. As of
  August 2026 there was no jailbreak for 3rd-gen Scribes, so the stock
  browser is the only route.
- There are no developer tools, so diagnostics go back to the server.
- On 2026-12-26, the first device test with `inktty serve`: a reload with
  the keyboard open left the keyboard's area empty. The browser reported
  the keyboard (`vv=993x805`), and the bar sat above an empty area.
  Tapping that area showed the keyboard for a moment, then it closed;
  tapping the terminal brought it back, drawn. It happened on both such
  reloads; a first load with the keyboard closed was fine.
  - With `inktty serve` the terminal connected, and ttyd's page focuses
    it then, about 0.3 s after the reload began, because the page came
    from the browser's cache (304, see `internal/ttyd`). With ttyd, which
    sends the page with `no-store`, it took 0.85 to 2.1 s. ttyd's logs
    show the keyboard closing and opening again within seconds after 3 of
    6 reloads with the keyboard open: perhaps the same thing, worked
    around, or deliberate.
  - A first guess, that the early focus raced the old keyboard's closing,
    was wrong. With the first focus deferred to 1.5 s, the first load was
    still fine, but a reload still left the area empty. The reports
    showed why: at the new page's first focus, 0.32 s after the reload,
    the keyboard was already up (`vv=993x805`) with nothing focused, and
    still at 1.5 s. So the keyboard survives the reload, undrawn, and a
    focus alone doesn't draw it.
  - Tried next, on the device the same day: for such a stale keyboard,
    focus, blur, wait for the keyboard to close, focus; and a blur on
    `pagehide`. Neither worked: the new page still started with the
    keyboard up, and after the blur it stayed up for the full 2 s wait
    (`focus/refocused,timeout`). So the new page can't close it. A blur
    does close the keyboard on a live page (the bar's tab switch, every
    time in the logs), but by `pagehide` Chrome has already taken the
    focus away (seen in headless Chrome), so that blur did nothing.
  - Then: the terminal blurs on `beforeunload`, which runs while the old
    page is still live, when the reload starts. On the device (14:37) it
    didn't help either: the reload still inherited the open keyboard
    (`focus/stale`). `vk=false`: no VirtualKeyboard API, so a page can't
    show or hide the keyboard there. The blur is kept; it is harmless.
  - After the user cleared the browser's history (14:36), the page's own
    focus no longer opened the keyboard: the first load and reloads came
    up with the keyboard closed and only the bar, and a tap on the
    terminal opened it. The user prefers that. A reload with the keyboard
    open still leaves its area empty until a tap.
  - The user's decision (2026-12-26): keep this behavior; usable, if not
    perfect.
- E-ink: avoid needless redraws (cursor blink off, no resize overlay, no
  spinners).

## Diagnostics reporter (`head.html`)

- Each report is an image beacon `GET /__inktty/<seq>/<kind>/<text>`. It
  shows up in the server's log (ttyd's or `inktty serve`'s) as
  `HTTP /__inktty/...` and gets a 404.
- The page origin is removed from `<text>`. Runs of characters outside
  ``[A-Za-z0-9._~!$'()*+,=:@-]`` become `_`, `..` becomes `.`, a leading `.`
  becomes `_`, and the text is cut at 400 characters.
- Kinds: `start`, `error` (`message @line:col`, with the line counted in
  the served HTML file), `stack`, `rejection`, `console` (wraps
  `console.error`), `chromium`, `env`, `ua`, `load`, and `state` (5 s
  after load: `.xterm` present, number of canvases, bar present). From
  `toolbar.js` come `tab` (`open,<n>,tabs=<count>` and `close,...`),
  `viewport`, `drag` and `focus`.
- `chromium/min=..,max=..,missing=...` comes from syntax and API checks,
  each tied to the Chrome version that shipped the feature, from 66 to 122.
  They run before the polyfills, so the polyfills don't hide anything.
  `env` reports `wasm=undefined` on the Kindle, which is expected: it's
  measured before the stub.
- In a tab's iframe the kinds get a `t<n>.` prefix, and the one-time
  browser reports are left to the top-level page.
- `head.html` exports `report` as `window.__inkttyReport` for
  `toolbar.js`.
- To see the code at an `error/...@LINE:COL` report, from the built-in
  page, write it with `./inktty` (the same bytes), then:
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
- A new tab gets the lowest free number, and the bar keeps tabs sorted.
- At most `MAX_TABS` (8) tabs; then "+" is dashed and does nothing but
  report `tab/full,...`. `inkttyMaxTabs=<n>` in the page's query sets
  another limit. Buttons are at least 42 px wide, so 8 tabs fit in 993 px
  (93 px to spare in headless Chrome), on the device too.
- `place()` handles the on-screen keyboard when only the visual viewport
  shrinks. It lifts the bar at once. After `FIT_DELAY` (150 ms) without
  viewport changes, it fits the active terminal to the visual viewport
  above the bar: for tab 1 the `#terminal-container` height, and its `top`
  (position relative) if the browser panned the visual viewport, then
  `term.fit()`; for other tabs the iframe's `top` and height (the frame's
  page refits on its own resize event). A pan moves the terminal without
  resizing it. Until 2026-12-08 evening the height included the pan
  offset, so dragging the page resized the terminal (in vim the drag
  seemed to stop at fixed lines). In the late evening device test the
  visual viewport still panned at times, by 3 to 404 px, in vim and in
  the shell; the terminal followed without a resize each time, and the
  user saw no panning. What pans it (a drag that starts sideways, Chrome
  scrolling the focused textarea into view, or something else) isn't
  known. Each fit resizes the pty, so the delay
  keeps a keyboard animation to one redraw. A hidden tab keeps its
  geometry until it is shown, because resizing it would make its program
  redraw and so mark it. If the window shrinks instead, `place()` does
  nothing.
- A poll (`POLL_INTERVAL`, 500 ms) compares the window and visual
  viewport with what the last event saw, and handles a change no event
  reported. `viewport` reports then end in `by=poll`. It was added for the
  device's glitch after quick keyboard changes. In the next device test,
  19 of 50 `viewport` reports ended in `by=poll`, keyboard opening and
  closing alike, most while tabs were opened quickly, and the glitch
  didn't occur. So the device's browser often changes the visual viewport
  with no event for the final state, or with one that comes after the
  poll. Without the poll, the bar and the terminal kept the old geometry:
  the glitch.
- Drag scrolling (`dragScroll()`, in every frame, tabs included): a
  vertical one-finger or pen drag on the terminal becomes synthetic
  `WheelEvent`s (deltaMode lines) on `.xterm-screen`, one per row moved,
  or one per `WHEEL_ROWS` (3, vim's default 'mousescroll') when the
  program gets wheel reports. xterm handles them like a real wheel:
  scrollback in the normal buffer, wheel reports with mouse tracking,
  arrow keys in the alternate buffer. The touchmove listener (window,
  capture, not passive) calls `preventDefault()`, so the page doesn't pan,
  and `stopPropagation()`, so xterm's own touch scrolling stays out. The
  first touchmove decides: vertical is ours, horizontal the browser's.
  Taps are untouched and still click. Not while the page is zoomed in.
  The first drag of each page reports `drag/first,pointer=...` (touch or
  pen, from the last `pointerdown`; Chrome has no `Touch.touchType`).
  On the device, the reports from vim (`mouse=drag,buffer=alternate`) and
  from the shell (`mouse=none,buffer=normal`) both said `touch`.
- First focus (`deferFirstFocus()`, in every frame): ttyd's page focuses
  its terminal when the WebSocket opens, which opens the keyboard. That
  first `term.focus()` waits until `FOCUS_EARLIEST` (1.5 s) after the page
  started loading (`performance.now()`), for the undrawn keyboard after a
  reload (see the Kindle section). The terminal is caught with an
  accessor on `window.term`, defined before ttyd's script runs, which
  wraps the instance's `focus` once; later calls, such as the bar's on a
  tab switch, go straight to xterm. A tab that is hidden by then doesn't
  take the focus: a frame's textarea can take it under `visibility:hidden`,
  and typing would go to a tab nobody sees. Hidden means a frame without
  `inktty-on`, or tab 1 while a frame has it. Each page blurs its
  terminal on `beforeunload`, so that a reload doesn't inherit the
  keyboard (see the Kindle section). Reports:
  `focus/first,at=..,wait=..,vv=..`, then `focus/done,focused=..,vv=..` or
  `skipped,hidden`, and `focus/stale,vv=..,vk=..` if the keyboard was up
  with nothing focused anyway (top page only; `vk`: whether the browser
  has the VirtualKeyboard API).
- The bar has `touch-action:pan-x`: it can scroll sideways but doesn't
  pan the page.
- `viewport` reports, debounced and sent only on change, record what the
  device does: window and visual viewport sizes, the bar's offset, the
  terminal height (`term=full` or px) and the active terminal's size.

## Light theme (`theme.json`, `einkOptions`)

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
- The DOM renderer, which `serve.sh` uses since 2026-12-08, gave the same
  values, measured from screenshots.

## Renderer

`inktty serve` sends `rendererType=dom` by default (`serve.sh` passes it
to ttyd); the URL query `?rendererType=canvas` overrides it. Measured on 2026-12-08 in headless Chrome 156 (jitless, the
device's viewport and devicePixelRatio, `--disable-gpu`), with ttyd 1.7.7
and serve.sh's options, each tab filled with 3000 lines:

- Memory (PSS of the renderer and GPU processes): canvas 336 MB with one
  tab, then about 180 MB more per tab (1062 MB with 5); DOM 141 MB, then
  about 5 MB more per tab (160 MB with 5). Each canvas tab has 4 canvases
  of the terminal's size at devicePixelRatio 2. The JS heap grew about
  2 MB per tab with both.
- Speed, with the CPU throttled 4x, two runs each: 20000 lines of `seq`
  took 6.6 and 7.1 s with canvas, 1.6 and 1.8 s with DOM; 60 screens of
  colored words 23.6 and 23.3 s with canvas, 14.0 and 13.5 s with DOM.
- ttyd's page sizes the terminal before it loads the canvas renderer and
  doesn't refit, so a canvas terminal starts at the DOM renderer's 124
  columns and the first refit makes it 129. With DOM it stays 124.
- Not measured on the device: memory, speed, and how DOM-rendered text
  looks on e-ink.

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

The login (`--auth`), on 2026-12-26, in headless Chrome 156 (jitless,
Kindle-sized) against `inktty serve` on loopback with origin
`http://127.0.0.1:7699`, 15 checks (`.private/harness/authtest.sh`):
the form at `/`, a wrong passphrase refused without a cookie, the right
one typed in capitals with spaces, the terminal connected, the cookie
`HttpOnly` and `SameSite=Lax` with the session's lifetime and hidden
from scripts, a tab connected, input reaching the command, a reload still
logged in, a link from another site still logged in (fails with
Strict), logout back to the form with the cookie gone and `/token` 401.
With curl and no session: `/` 200 (the form), `/token` 401, `/ws` 401,
a login without Origin 403. With `Referrer-Policy: no-referrer` the
login failed with `Origin "null"`, as expected. The bar's 40 checks
still pass with `inktty serve` without `--auth`. Not tested: `Secure`
cookies (needs an https origin), Tailscale Funnel itself, the device.

The built-in page, on 2026-12-27: `serve.sh -i lo -p 7699` without
`inktty.html` served, with curl, the same bytes as `./inktty -in` of
ttyd's page; gzip-compressed (200925 bytes) to `Accept-Encoding: gzip`,
which decompressed to the same bytes, and 304 for its ETag. In headless
Chrome with `SERVER=inktty PAGE=builtin`, the bar's 40 checks and the
login's 15 passed. `INKTTY_SERVER=ttyd ./serve.sh` still served
`inktty.html`, and without that file it refused with a hint. ttyd 1.7.7
itself sends its own page gzip-compressed (191356 bytes) to a client
that accepts gzip, with no Vary, Cache-Control or validator (curl).

The e-ink client options as `inktty serve`'s defaults, on 2026-12-27:
the client-options message from `serve.sh -i lo -p 7699`, read with a Go
WebSocket client, was the same 619 bytes as from the commit before,
where `serve.sh` passed them with `-t`; ttyd's (`INKTTY_SERVER=ttyd`)
had the same values, spaced by json-c (677 bytes). In headless Chrome
with `SERVER=inktty PAGE=builtin` and no `-t`, the bar's 40 checks and
the login's 15 passed, and the page and its tabs had the white
background, `minimumContrastRatio` 7 and no canvases (the DOM
renderer).

On the device: the page, the light theme and the speed are confirmed. On
2026-12-08 the bar and the tabs worked there too: the bar sat above the
on-screen keyboard, the buttons kept the keyboard open, and the keys and
tabs did what they should. `inktty serve`, with the login and through
Tailscale Funnel, works on the device since 2026-12-26 (see Open
questions).

Added after that device test, and confirmed on the device the same evening
(see Open questions): the fit above the keyboard, the tab limit, the reuse
of tab numbers, the DOM renderer and `disableLeaveAlert`. In headless
Chrome, the bar's checks grew from 16 to 26, with a fake `visualViewport`
for the keyboard, and pass with both renderers. They include one pty
resize per keyboard change, and hidden tabs neither resized nor marked. A
separate probe reloaded the page after a key press: with
`disableLeaveAlert` no dialog, without it one. With drag scrolling, the
pan fix, the poll and 8 tabs, the checks are 35, passing with both
renderers; the drags are CDP touch events with touch emulation. With the
deferred first focus they are 38, passing with ttyd and with `inktty
serve`; the check that a new tab hidden at once doesn't take the focus
failed before the guard for hidden tabs. With the reload check they are
40. The harness's fake keyboard models the device: it survives a reload,
undrawn and stuck, if the terminal still has the focus after the page's
`beforeunload` handlers; otherwise it opens 200 ms after a focus and
closes 200 ms after a blur. The check fails when the terminal's `blur` is
made a no-op (`UITEST_NOBLUR=1`).

Device test of 2026-12-08, late evening (serve.sh with ttyd, the DOM
renderer, the page reloaded to get the new `inktty.html`), reported by the
user: everything on the test list worked, with no glitches. That covers
drag scrolling in the shell's scrollback, vim, less and mc; the page no
longer panning; 8 tabs fitting in the bar; and quick keyboard changes.
The user pasted ttyd's log afterwards; the poll, the pans and the
`drag/first` reports are under Key and tab bar. The same log has the
earlier evening test, before the pan fix, where a pan changed the
terminal's size (`vv=993x805@389,bar=16px,term=1145px,size=112x75`).

## Open questions and next steps

- Remote access works on the device (2026-12-26, the user set up
  Tailscale and Funnel; outward-facing, so not for an agent): `serve.sh
  -i lo --auth ... --origin https://<computer>.<tailnet>.ts.net` behind
  `tailscale funnel --bg 7681`. The login, the terminal and its
  WebSocket work through Funnel, the session survives a short sleep, and
  with Lax, Home then a favorite no longer asks for the passphrase. "Good
  enough for my personal purposes" (the user), released as v0.1.0. Not
  yet reported: the phone's hotspot (which network was used isn't
  known), and whether the cookie lasts the 30 days.
- What tailscaled forwards, from Tailscale 1.106.6's source
  (`ipn/ipnlocal/serve.go`, checked 2026-12-28; not yet seen in a log):
  the client's `Host` unchanged (`<computer>.<tailnet>.ts.net`, no port),
  and on every request `X-Forwarded-Host`, `X-Forwarded-For` (the
  client's address, one entry: `httputil.ReverseProxy` with `Rewrite`
  drops the client's own), `X-Forwarded-Proto: https`, and
  `Tailscale-Funnel-Request: ?1` for Funnel. The login logs `Host` and
  `X-Forwarded-For` on every login.
- The glitch after quick keyboard changes (below) didn't show up in the
  late evening test, and its log points to viewport changes without an
  event, which the poll now catches (see Key and tab bar). Watch for it
  in later tests.
- Does the pen arrive as touch events? Both `drag/first` reports said
  `touch`, but which drags were made with the pen isn't recorded.
- Device test of 2026-12-08 evening (serve.sh with ttyd, the DOM
  renderer), reported by the user:
  - The keyboard fit works: mc's bottom menu and vim show and resize
    properly with and without the keyboard, and tapping mc's menus and
    dialogs with the pen works.
  - A reload after typing no longer hangs.
  - Tab numbers and the limit work. 8 DOM tabs (`?inkttyMaxTabs=8`) ran
    without a crash.
  - Glitch, not reproducible on demand: after quick keyboard and tab
    changes, with the keyboard hidden, sometimes the terminal isn't drawn
    and/or the bar stays lifted. Done slowly, with a pause between steps,
    it always works. The log of that test can't show it: without the
    poll, a change without an event left no report.
  - The keyboard opens as soon as the page loads (ttyd's page focuses the
    terminal), as before.
  - Dragging the page with a finger or the pen worked only while the
    keyboard was shown: the visual viewport panning, since only then is it
    smaller than the window. In vim the drag stopped at top line 6 and
    bottom line 75: each pan resized the terminal (see `place()` above),
    and vim, with a fixed top line, showed more lines the further the page
    was panned. Fixed the same evening, and drag scrolling added.
- `serve.sh` runs `inktty serve` since 2026-12-08, after the device tests
  of the keyboard fit and the DOM renderer, so that one test doesn't
  change too many things. In headless Chrome the bar's checks pass with
  it, and `serve.sh` on loopback served the page byte for byte with both
  servers. `INKTTY_SERVER=ttyd` switches back. First device test on
  2026-12-26: the undrawn keyboard after a reload (see the Kindle
  section); the rest of that test is pending.
- Still to test on the device with `inktty serve`: tabs, a reload with
  tabs open, `exit` in a shell, idling. (The keyboard after a reload is
  settled; see the Kindle section.)
- The built-in page (since 2026-12-27) works on the device through
  Funnel with the login (the user, 2026-12-28). It goes gzip-compressed
  (200925 bytes instead of 759810) and with an ETag instead of
  Last-Modified; everything else is the page `inktty.html` had. The
  client options come from `inktty serve`'s defaults, the same bytes as
  before.
- Not ported: permessage-deflate (ttyd offers it; gorilla/websocket marks
  its support experimental), and gzip for a page from `-I` (ttyd doesn't
  compress that either).
- More than 8 tabs with the DOM renderer weren't tried on the device.
  Each tab loads the whole page (about 0.7 MB of script) and its own
  xterm, and scrollback adds up to about 1.5 KB per line of 124 columns.
- More keys (Ctrl-D, Ctrl-R, PgUp/PgDn) if needed.
- Shells that survive a reload would need something like tmux or dtach
  behind ttyd. Not planned.
- Remote access (see Security).

## Security

- The page is a remote shell; design it as one.
- `serve.sh` without `--auth` listens on all interfaces with no
  authentication and no TLS, and `-W` makes the shell writable. That's
  acceptable only on a LAN.
- Without `--auth`, `inktty serve` refuses (403, with a hint) every
  request that carries a proxy header (`lanOnly`, since 2026-12-28).
  Why: on 2026-12-28 the user started `./serve.sh` with no arguments
  while Funnel was still published, and the Kindle opened the Funnel
  address. For about 90 s the shell server was on the internet without
  a login. `-O` refused the Kindle's WebSocket (Origin `https://...`, port
  443, against Host without a port over plain http, so 80), and the log
  shows no accepted WebSocket or process. But `-O` doesn't stop a client
  that isn't a browser: with `Origin: http://<the Host>` a WebSocket
  through tailscaled would have got 101 (shown with curl on loopback,
  without the proxy headers). Checked with curl on loopback: a request
  with tailscaled's headers gets 403, also for `/ws` with a matching
  Origin. In headless Chrome the bar's 40 checks and the login's 15
  still pass. Not detected: a port forward, and a proxy that adds none
  of the headers.
- Remote access, chosen by the user on 2026-12-26: Tailscale Funnel in
  front of `inktty serve --auth` on loopback. Why: the Kindle can't run a
  VPN client; Funnel works from any network (public Wi-Fi, the phone's
  hotspot), needs no router change, domain or phone app, and its relay
  can't decrypt (TLS ends in tailscaled). Funnel is on every plan, in
  beta, on ports 443, 8443 and 10000 (Tailscale's docs, checked
  2026-12-26). Rejected: a relay on the phone (Tailscale and socat in
  Termux; the Kindle would always need the hotspot), Cloudflare's
  protected quick tunnels (`--allowed-mail`, no account, since
  2026-10-02; but the address changes on every start, and Cloudflare
  sees the plaintext).
- The login (`auth.go`):
  - A generated passphrase, 20 characters of 5 bits in groups of 4,
    normalized (letters and digits only, lowercased) before PBKDF2-SHA256
    with 600000 iterations, compared in constant time. The auth file is
    refused unless only its owner may read it.
  - Session cookie: `v1.<expiry>.<HMAC-SHA256>`, `HttpOnly`, `SameSite=
    Lax`, `Secure` with an https origin, 30 days by default. No server
    state, so a logout clears only that browser's cookie; `inktty passwd
    -f` changes the HMAC key and so ends every session.
  - Lax, not Strict: on the device (2026-12-26, first test through
    Funnel), opening the page from the browser's Home, Favorites, asked
    for the passphrase again. A browser withholds a Strict cookie when a
    link on another site leads to the page; in headless Chrome a link
    from a `data:` page reproduced it, and Lax fixed it. Lax sends the
    cookie only with top-level GETs from other sites; the Origin checks
    keep their POSTs and WebSockets out. Confirmed on the device: with
    Lax, Home then a favorite keeps the session.
  - When `/` shows the form, the log says why (`no cookie` or `cookie
    invalid or expired`) and gives `Sec-Fetch-Site` (`none` for a
    bookmark or a typed address, `cross-site` for another site's link).
    `GET /login` with a session redirects to `/`.
  - Without a session: `/` shows the login form, everything else gets
    401, the WebSocket included. Login, logout and WebSocket need the
    `--origin` Origin (login CSRF and cross-site WebSocket hijacking).
  - Limits: 5 failed logins per client per 15 minutes, and 2 passphrase
    checks at a time (PBKDF2 costs CPU). No limit for all clients
    together: 100 bits can't be guessed online, and a global limit would
    let anyone lock the user out. Behind a loopback proxy the client is
    the last `X-Forwarded-For` entry.
  - The login pages have no script and send a strict CSP, `X-Frame-
    Options: DENY` and `no-store`.
- Still worth doing: run the shell as a dedicated user without sudo, or
  in a container.
- ttyd 1.7.7 compares credentials with `strcmp`, keeps WebSocket
  fragments in an unbounded buffer before checking auth, and sends no
  framing headers. `inktty serve` checks the session before the WebSocket
  upgrade, limits message sizes and sends `frame-ancestors 'self'` and
  `X-Frame-Options: SAMEORIGIN`.
- The ttyd 1.7.7 static binary tested here reports MbedTLS 2.28.5. That
  branch stopped getting fixes at the end of 2024, so don't leave it
  reachable long term.
- ttyd 1.7.7 takes `--auth` as an abbreviation of `--auth-header`
  (getopt_long), only warns about an unknown `--origin`, and then runs,
  with the leftover value as the start of its command (checked on
  loopback). So `serve.sh` refuses `--auth`, `--origin` and `--session`
  with `INKTTY_SERVER=ttyd`.

## References

- ttyd source, tag 1.7.7: https://github.com/tsl0922/ttyd
- Kindle browser is Chromium; launch script and files:
  https://www.mobileread.com/forums/showthread.php?p=4373152 and
  https://www.mobileread.com/forums/showthread.php?p=4373637
- Older web-terminal attempts on the Kindle browser:
  https://www.mobileread.com/forums/showthread.php?p=4106299
- Jailbreak status (3rd-gen Scribes not supported):
  https://blog.the-ebook-reader.com/2026/08/11/new-vera-jailbreak-released-for-latest-kindles-with-current-software/
