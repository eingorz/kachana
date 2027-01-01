#!/bin/sh
# Builds the files of a release from the last commit: VERSION, the programs for
# amd64 and arm64, and SHA256SUMS. install.sh and "kachana update" download
# them from https://github.com/eingorz/kachana/releases/latest/download.
# Usage: scripts/release.sh VERSION DIRECTORY
# The same commit and the same Go give the same files.
set -eu
umask 022
root=$(cd "$(dirname "$0")/.." && pwd)
die() { echo "$*" >&2; exit 1; }

[ $# = 2 ] || die 'usage: scripts/release.sh VERSION DIRECTORY'
version=$1 out=$2
echo "$version" | grep -Eqx '[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?' || die "the version looks like 1.2.3, not $version"
changes=$(git -C "$root" status --porcelain)
[ -z "$changes" ] || die "commit the changes first:
$changes"
if [ -e "$out" ] && [ -n "$(ls -A "$out")" ]; then die "$out is not empty"; fi
mkdir -p "$out"
out=$(cd "$out" && pwd)

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
git -C "$root" archive HEAD | tar -x -C "$tmp"
cd "$tmp"
# Nothing from the settings of this machine gets into the program.
unset GOOS GOARCH GOFIPS140
export CGO_ENABLED=0 GOENV=off GOFLAGS=-mod=readonly GOWORK=off GOEXPERIMENT='' GOAMD64=v1 GOARM64=v8.0
GOTOOLCHAIN=go$(sed -n 's/^go //p' go.mod)
export GOTOOLCHAIN
for arch in amd64 arm64; do
	GOOS=linux GOARCH=$arch go build -trimpath -buildvcs=false -ldflags "-s -w -X main.version=$version" \
		-o "$out/kachana-linux-$arch" ./cmd/kachana
done
cd "$out"
echo "$version" >VERSION
sha256sum VERSION kachana-linux-amd64 kachana-linux-arm64 >SHA256SUMS
cat SHA256SUMS
