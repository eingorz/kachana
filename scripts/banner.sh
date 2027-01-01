#!/bin/sh
# Draws docs/banner.png and docs/social-preview.png from docs/logo.svg. To
# change the logo, replace that one file and run this again.
# Needs rsvg-convert and ImageMagick.
set -eu
cd "$(dirname "$0")/../docs"
draw() { # draw FILE WIDTH HEIGHT
	rsvg-convert --keep-aspect-ratio -w $(($2 * 62 / 100)) -h $(($3 * 62 / 100)) logo.svg |
		magick -size "$2x$3" xc:black - -gravity center -composite -depth 8 -strip "$1"
}
draw banner.png 1920 560
draw social-preview.png 1280 640
