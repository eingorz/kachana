#!/bin/sh
# Runs in a disposable container where systemd is PID 1.
. /src/scripts/installtest/lib.sh
PORT=8090
R1="--release-url $REL/1.0.0 --allow-http"

/rel/1.0.0/kachana-linux-amd64 --data /tmp/other --port $PORT >/dev/null 2>&1 &
other=$!
sleep 1
bad 'a taken port is reported' inst --mode proxy --domain ducks.example.com --port $PORT $R1
says "Port $PORT is already used"
[ ! -e /usr/local/bin/kachana ] && [ ! -e $DATA ] || fail 'something was installed'
kill $other; wait $other || :

bad 'a damaged download is refused' inst --mode proxy --domain ducks.example.com --port $PORT --release-url $REL/badsum --allow-http
says 'checksum'
[ ! -e /usr/local/bin/kachana ] || fail 'a damaged binary was installed'
bad 'plain HTTP needs consent' inst --mode proxy --domain ducks.example.com --port $PORT --release-url $REL/1.0.0

good 'one command installs' inst --mode proxy --domain ducks.example.com --port $PORT $R1
says 'https://ducks.example.com'
says '/setup?code='
good 'the service answers on the chosen port' state
good 'it starts at boot' systemctl is-enabled kachana
same 'it runs as its own user' "$(ps -o user= -C kachana)" kachana
same 'it listens only locally' "$(conf addr)" 127.0.0.1
same 'data is private' "$(stat -c '%a %U' $DATA)" '700 kachana'
same 'config is private' "$(stat -c '%a %U' $DATA/kachana.conf)" '600 kachana'
systemd-analyze security kachana --no-pager 2>/dev/null | tail -n 1

notes 10
echo '# my comment' >>$DATA/kachana.conf
before=$(state) c=$(cat $DATA/kachana.conf)
good 'a second run without options' inst
same 'keeps the config' "$(cat $DATA/kachana.conf)" "$c"
same 'keeps the data' "$(state)" "$before"
good 'a second run with the same options' inst --mode proxy --domain ducks.example.com --port $PORT $R1
same 'keeps the data again' "$(state)" "$before"
PORT=8091
good 'a second run changes the port' inst --mode proxy --domain ducks.example.com --port $PORT
same 'and keeps the data' "$(state)" "$before"
grep -q '# my comment' $DATA/kachana.conf || fail 'the comment is gone'
bad 'settings that do not work are taken back' inst --mode proxy --domain ducks.example.com --port 8092 --addr 203.0.113.9
says 'previous ones are back'
same 'the old settings run' "$(state)" "$before"

good 'backup of a running server' kachana backup --output /tmp/a.tar.gz
same 'backup is private' "$(stat -c %a /tmp/a.tar.gz)" 600
notes 3
good 'restore' kachana restore /tmp/a.tar.gz
same 'returns identical data' "$(state)" "$before"
same 'restored files belong to the service' "$(find $DATA ! -user kachana)" ''

writers=''
for w in 1 2 3 4; do
	(while [ ! -e /tmp/stop ]; do note || :; done) >/dev/null 2>&1 &
	writers="$writers $!"
done
for i in 1 2 3; do
	sleep 1
	good "backup $i during writes" kachana backup --output /tmp/load$i.tar.gz
done
touch /tmp/stop
wait $writers
last=10
for i in 1 2 3; do
	good "restore of backup $i" kachana restore /tmp/load$i.tar.gz
	good 'every note has its file' state
	n=$(cut -d ' ' -f 1 /tmp/out)
	[ "$n" -gt $last ] || fail "backup $i has $n notes, before it there were $last"
	last=$n
done
echo "      notes in the last backup: $last"

before=$(state)
good 'update' kachana update --release-url $REL/1.1.0 --allow-http
same 'the new version is installed' "$(version)" 'kachana 1.1.0'
same 'data survived the update' "$(state)" "$before"
bad 'a broken update fails' kachana update --release-url $REL/crash --allow-http
says 'broken release'
same 'the old binary is back' "$(version)" 'kachana 1.1.0'
same 'the old data is back' "$(state)" "$before"
bad 'an update that never gets healthy fails' kachana update --release-url $REL/sick --allow-http
same 'the old version runs again' "$(state)" "$before"
bad 'an update with a wrong checksum fails' kachana update --release-url $REL/badsum --allow-http
same 'nothing changed' "$(version) $(state)" "kachana 1.1.0 $before"
good 'the address of a custom release is remembered' kachana update --check --allow-http
says 'up to date'

good 'uninstall' inst --uninstall
[ ! -e /usr/local/bin/kachana ] && [ ! -e /etc/systemd/system/kachana.service ] || fail 'files were left'
[ -e $DATA/kachana.db ] || fail 'the data is gone'
bad 'the service is gone' systemctl is-active kachana
good 'install over kept data' inst $R1
same 'finds the data' "$(state)" "$before"

good 'switch to its own HTTPS ports' inst --mode https --domain ducks.example.com
same 'config asks for a certificate' "$(conf tls) $(conf port)" 'auto 443'
PORT=443 good 'port 443 is open without root' sh -c 'curl -fsS http://127.0.0.1:443/ && curl -fsS http://127.0.0.1:80/healthz'

bad 'deleting data needs a confirmation' inst --uninstall --purge
says '--yes'
good 'the service still runs' systemctl is-active kachana
good 'uninstall with the data' inst --uninstall --purge --yes
[ ! -e $DATA ] || fail 'the data was left'
bad 'the user is gone' id kachana
echo PASSED
