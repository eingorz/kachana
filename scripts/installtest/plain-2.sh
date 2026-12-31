#!/bin/sh
# Continues after plain-1.sh, with the server started by the printed command.
. /src/scripts/installtest/lib.sh
PORT=8090
stop() { kill "$(cat /tmp/pid)"; sleep 1; }
start() { sh -c "echo \$\$ >/tmp/pid; exec $(cat /tmp/start)" >/dev/null 2>&1 & sleep 1; }

same 'it runs as its own user' "$(stat -c %U "/proc/$(cat /tmp/pid)")" kachana
notes 5
before=$(state)
good 'backup of a running server' kachana backup --output /tmp/a.tar.gz
notes 2
bad 'restore under a running server is refused' kachana restore /tmp/a.tar.gz
says 'Stop it first'
bad 'update under a running server is refused' kachana update --release-url $REL/1.1.0 --allow-http
good 'the server is fine' state
stop
good 'restore' kachana restore /tmp/a.tar.gz
start
same 'returns identical data' "$(state)" "$before"
stop
good 'update' kachana update --release-url $REL/1.1.0 --allow-http
bad 'a broken update fails' kachana update --release-url $REL/crash --allow-http
same 'the version from before is back' "$(version)" 'kachana 1.1.0'
same 'no file changed owner' "$(find $DATA ! -user kachana)" ''
start
same 'and so is the data' "$(state)" "$before"
stop
good 'uninstall with the data' inst --uninstall --purge --yes
[ ! -e $DATA ] || fail 'the data was left'

# Answers typed into a real terminal; the first port is taken.
/rel/1.0.0/kachana-linux-amd64 --data /tmp/other --port 8095 >/dev/null 2>&1 &
other=$!
sleep 1
(for a in 2 ducks.example.com 8095 8096; do sleep 1; echo $a; done; sleep 6) |
	KACHANA_LANG=cs timeout 40 script -qec "sh /src/install.sh --release-url $REL/1.0.0 --allow-http" /dev/null >/tmp/out 2>&1 || fail 'questions'
says 'Port 8095 už používá jiný program'
says 'Hotovo'
same 'answers are used' "$(conf port) $(conf url)" '8096 https://ducks.example.com'
kill $other
echo PASSED
