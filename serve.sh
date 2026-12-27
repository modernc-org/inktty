#!/bin/sh
# Copyright 2026 The Inktty Authors. All rights reserved.
# Use of this source code is governed by a BSD-style
# license that can be found in the LICENSE file.

# serve.sh runs "inktty serve", inktty's port of ttyd 1.7.7's server, with
# its built-in page and a light theme for e-ink. Build inktty first (go
# build). -I FILE serves another page, such as one inktty wrote with other
# flags. INKTTY_SERVER=ttyd ./serve.sh runs ttyd instead, with the same
# options and inktty.html, which ./inktty writes.
#
# Without --auth, INSECURE, LAN-only: the server listens on all
# interfaces with no authentication and no TLS, and -W makes the shell
# writable. Anyone who can reach the port gets a shell as the user running
# this script.
#
# Arguments are passed to the server before the command, e.g. -p 7682.
# For remote access, with a login, on loopback, behind Tailscale Funnel
# (see README.md):
#
#	./serve.sh -i lo --auth ~/.config/inktty/auth --origin https://pc.example.ts.net
#
# minimumContrastRatio makes xterm darken any text color, truecolor
# included, that has less than this contrast with its cell's background
# (7 is WCAG AAA). theme.json sets every color ttyd's default dark theme
# sets, because ttyd's page merges -t objects into the existing value.
# disableResizeOverlay drops the size overlay ttyd's page shows on every
# resize, for example when the on-screen keyboard opens: a needless e-ink
# redraw. disableLeaveAlert drops the "Leave site?" dialog ttyd's page
# opens on a reload once you typed something. On the device a reload hung
# the browser, and this dialog is the likely cause.
#
# The DOM renderer needs much less memory than the canvas renderer, about
# 5 MB per tab instead of about 185 MB in Chrome at the device's size, and
# was faster there. ?rendererType=canvas in the URL switches back.
set -eu
dir=$(dirname "$0")
theme=$(cat "$dir/theme.json")
server=${INKTTY_SERVER:-inktty}
# ttyd 1.7.7 would take --auth for its --auth-header, warn about the
# rest, and run anyway.
if [ "$server" = ttyd ]; then
	for a; do
		case $a in
		-auth | -auth=* | --auth | --auth=* | -origin | -origin=* | --origin | --origin=* | \
			-session | -session=* | --session | --session=*)
			echo "serve.sh: $a needs inktty serve, not ttyd" >&2
			exit 2
			;;
		esac
	done
fi
set -- -W -O \
	-t rendererType=dom \
	-t cursorBlink=false \
	-t disableResizeOverlay=true \
	-t disableLeaveAlert=true \
	-t minimumContrastRatio=7 \
	-t "theme=$theme" \
	"$@" bash
case $server in
inktty)
	if [ ! -x "$dir/inktty" ]; then
		echo "serve.sh: $dir/inktty not found; build it with go build" >&2
		exit 1
	fi
	exec "$dir/inktty" serve "$@"
	;;
ttyd)
	if [ ! -f "$dir/inktty.html" ]; then
		echo "serve.sh: $dir/inktty.html not found; write it with $dir/inktty" >&2
		exit 1
	fi
	exec ttyd -I "$dir/inktty.html" "$@"
	;;
*)
	echo "serve.sh: INKTTY_SERVER must be inktty or ttyd" >&2
	exit 2
	;;
esac
