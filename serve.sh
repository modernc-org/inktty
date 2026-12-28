#!/bin/sh
# Copyright 2026 The Inktty Authors. All rights reserved.
# Use of this source code is governed by a BSD-style
# license that can be found in the LICENSE file.

# serve.sh runs "inktty serve", inktty's port of ttyd 1.7.7's server, with
# its built-in page and its client options for e-ink (inktty serve -h
# lists them), on port 7681, with bash as the command. Build inktty first
# (go build). -I FILE serves another page, such as one inktty wrote with
# other flags. INKTTY_SERVER=ttyd ./serve.sh runs ttyd instead, with the
# same client options and inktty.html, which ./inktty writes.
#
# Without --auth, INSECURE, LAN-only: the server listens on all
# interfaces with no authentication and no TLS, and -W makes the shell
# writable. Anyone who can reach the port gets a shell as the user running
# this script. inktty serve then refuses requests that came through a
# proxy, such as tailscaled for Tailscale Funnel, but a port forward or a
# proxy that adds no X-Forwarded-For or similar header gets through.
#
# Arguments are passed to the server before the command, e.g. -p 7682.
# For remote access, with a login, on loopback, behind Tailscale Funnel
# (see README.md):
#
#	./serve.sh -i lo --auth ~/.config/inktty/auth --origin https://pc.example.ts.net
set -eu
dir=$(dirname "$0")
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
case $server in
inktty)
	if [ ! -x "$dir/inktty" ]; then
		echo "serve.sh: $dir/inktty not found; build it with go build" >&2
		exit 1
	fi
	exec "$dir/inktty" serve -W -O "$@" bash
	;;
ttyd)
	if [ ! -f "$dir/inktty.html" ]; then
		echo "serve.sh: $dir/inktty.html not found; write it with $dir/inktty" >&2
		exit 1
	fi
	theme=$(cat "$dir/theme.json")
	# inktty serve's e-ink client options (serve.go, einkOptions).
	exec ttyd -I "$dir/inktty.html" -W -O \
		-t rendererType=dom \
		-t cursorBlink=false \
		-t disableResizeOverlay=true \
		-t disableLeaveAlert=true \
		-t minimumContrastRatio=7 \
		-t "theme=$theme" \
		"$@" bash
	;;
*)
	echo "serve.sh: INKTTY_SERVER must be inktty or ttyd" >&2
	exit 2
	;;
esac
