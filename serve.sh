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
# disableLeaveAlert drops the "Leave site?" dialog ttyd's page opens on a
# reload once you typed something. On the device a reload hung the
# browser, and this dialog is the likely cause.
#
# The DOM renderer needs much less memory than the canvas renderer, about
# 5 MB per tab instead of about 185 MB in Chrome at the device's size, and
# was faster there. ?rendererType=canvas in the URL switches back.
set -eu
dir=$(dirname "$0")
theme=$(cat "$dir/theme.json")
exec ttyd -I "$dir/inktty.html" -W -O \
	-t rendererType=dom \
	-t cursorBlink=false \
	-t disableResizeOverlay=true \
	-t disableLeaveAlert=true \
	-t minimumContrastRatio=7 \
	-t "theme=$theme" \
	"$@" bash
