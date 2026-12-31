# Shared by the scripts that run inside the test containers.
set -eu
REL=http://kachana-ops-web
export TESTAPP_HEALTH_TIMEOUT=6s KACHANA_LANG=en
DATA=/var/lib/kachana

ok() { echo "ok    $*"; }
fail() {
	echo "FAIL  $*"
	[ ! -f /tmp/out ] || sed 's/^/      | /' /tmp/out
	exit 1
}
# good/bad NAME COMMAND...: the command has to succeed or fail
good() { n=$1; shift; "$@" >/tmp/out 2>&1 || fail "$n"; ok "$n"; }
bad() { n=$1; shift; ! "$@" >/tmp/out 2>&1 || fail "$n (it succeeded)"; ok "$n"; }
says() { grep -qF -- "$1" /tmp/out || fail "missing text: $1"; }
same() { [ "$2" = "$3" ] || fail "$1: '$2' is not '$3'"; ok "$1"; }

# The way people run it: through a pipe.
inst() { cat /src/install.sh | sh -s -- "$@"; }
version() { /usr/local/bin/kachana version; }
state() { curl -fsS "http://127.0.0.1:$PORT/"; }
note() { curl -fsS -X POST "http://127.0.0.1:$PORT/note"; }
notes() { i=0; while [ $i -lt "$1" ]; do note; i=$((i + 1)); done; }
conf() { sed -n "s/^$1 = //p" $DATA/kachana.conf; }
