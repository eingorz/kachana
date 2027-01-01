#!/bin/sh
# Draws everything with the logo from one file, internal/web/static/mark.svg:
# the icon of the browser tab, the icons of the app, docs/logo.svg, the banner
# and the social preview. To change the logo, replace that file and run this.
#
# The drawing is an SVG with a viewBox, without a width and a height, and uses
# currentColor, because the same drawing is also in the top bar of the site
# and, large, the default mascot. app.css needs to know how far its feet and its
# left side are from the edge, 2 and 6.8 of 64.
#
# The bird was drawn by hand, mark.svg is its outline as it is. Where it is only
# 16 to 32 pixels large, its lines would get lost, so they are made bolder there
# by a stroke around the same outline.
# The name next to it is docs/name.svg. Needs rsvg-convert and ImageMagick.
set -eu
cd "$(dirname "$0")/.."
mark=internal/web/static/mark.svg icons=internal/push/pwa/icons light='#f2f2eb'
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

put() { # put FILE X Y WIDTH HEIGHT: the drawing in FILE as a part of another one
	sed "1s|<svg |<svg x=\"$2\" y=\"$3\" width=\"$4\" height=\"$5\" |; s| xmlns=\"[^\"]*\"||" "$1"
}
bold() { sed '1s|<svg |<svg stroke="currentColor" stroke-width="'"$1"'" stroke-linejoin="round" |' $mark >"$tmp/bold.svg"; } # bold WIDTH
icon() { # icon PERCENT [BACKGROUND [DRAWING]]: the mark in the middle of a square
	echo "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 100 100\" color=\"$light\">"
	[ -z "${2:-}" ] || echo "<path fill=\"$2\" d=\"M0 0h100v100H0z\"/>"
	put "${3:-$mark}" $(((100 - $1) / 2)) $(((100 - $1) / 2)) "$1" "$1"
	echo '</svg>'
}
png() { rsvg-convert -w "$2" -h "$2" "$tmp/$1.svg" -o "$icons/$3.png"; } # png DRAWING SIZE NAME

bold 2.2
icon 100 '#000' "$tmp/bold.svg" >internal/web/static/icon.svg
icon 72 '#000' >"$tmp/any.svg"
icon 60 '#000' >"$tmp/maskable.svg" # launchers cut it to any shape, only a circle over 80 % is safe
icon 92 '' "$tmp/bold.svg" | sed "s/$light/#fff/" >"$tmp/badge.svg"
png any 192 icon-192
png any 512 icon-512
png maskable 192 maskable-192
png maskable 512 maskable-512
png maskable 180 apple-touch-icon
png badge 96 badge-96

{
	echo "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 8340 1100\" color=\"$light\"><title>Kachana</title>"
	put $mark 0 0 1100 1100
	put docs/name.svg 1340 352 6989 705 | sed 's|<title>.*</title>||'
	echo '</svg>'
} >docs/logo.svg

draw() { # draw FILE WIDTH HEIGHT
	rsvg-convert --keep-aspect-ratio -w $(($2 * 68 / 100)) -h $(($3 * 62 / 100)) docs/logo.svg |
		magick -size "$2x$3" xc:black - -gravity center -composite -depth 8 -strip "docs/$1"
}
draw banner.png 1920 560
draw social-preview.png 1280 640
