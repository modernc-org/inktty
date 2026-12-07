#!/bin/sh
# Copyright 2026 The Inktty Authors. All rights reserved.
# Use of this source code is governed by a BSD-style
# license that can be found in the LICENSE file.

# serve.sh serves inktty.html (made by inktty) with ttyd, with a light theme
# for e-ink.
#
# INSECURE, LAN-only proof of concept: ttyd listens on all interfaces with
# no authentication and no TLS, and -W makes the shell writable. Anyone who
# can reach the port gets a shell as the user running this script.
#
# Arguments are passed to ttyd before the command, e.g. -p 7682.
#
# minimumContrastRatio makes xterm darken any text color, truecolor
# included, that has less than this contrast with its cell's background
# (7 is WCAG AAA). theme.json sets every color ttyd's default dark theme
# sets, because ttyd merges -t objects into the existing value.
# disableResizeOverlay drops the size overlay ttyd shows on every resize,
# for example when the on-screen keyboard opens: a needless e-ink redraw.
set -eu
dir=$(dirname "$0")
theme=$(cat "$dir/theme.json")
exec ttyd -I "$dir/inktty.html" -W -O \
	-t rendererType=canvas \
	-t cursorBlink=false \
	-t disableResizeOverlay=true \
	-t minimumContrastRatio=7 \
	-t "theme=$theme" \
	"$@" bash
