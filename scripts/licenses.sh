#!/bin/sh
# Collects the licences of Kachana and of everything that gets into the binary
# into cmd/kachana/licenses.txt, which "kachana licenses" prints.
set -eu
cd "$(dirname "$0")/.."
part() { # part TITLE FILE...
	printf '\n================================================================\n%s\n' "$1"
	shift
	for f; do printf '================================================================\n\n'; tr -d '\r' <"$f"; done
}
golicense=$(go env GOROOT)/LICENSE
[ -f "$golicense" ] || golicense=/usr/share/licenses/go/LICENSE # Arch Linux
[ -f cmd/kachana/licenses.txt ] || : >cmd/kachana/licenses.txt # the program does not build without it
list=$(CGO_ENABLED=0 GOOS=linux go list -deps -f '{{with .Module}}{{if .Version}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' ./cmd/kachana)
list=$(echo "$list" | sort -u)
{
	echo 'Kachana contains the software and fonts below, each under its own licence.'
	part Kachana LICENSE
	part 'Go standard library and runtime' "$golicense"
	echo "$list" | while read -r path version dir; do
		set --
		for f in "$dir"/LICENSE* "$dir"/COPYING* "$dir"/NOTICE* "$dir"/PATENTS*; do [ ! -f "$f" ] || set -- "$@" "$f"; done
		[ $# -gt 0 ] || { echo "$path has no licence file" >&2; exit 1; }
		part "$path $version" "$@"
	done
	part 'Geist Mono (font)' internal/web/static/Geist-OFL.txt
	part 'Syne (font)' internal/web/static/Syne-OFL.txt
} >cmd/kachana/licenses.txt.new
mv cmd/kachana/licenses.txt.new cmd/kachana/licenses.txt
