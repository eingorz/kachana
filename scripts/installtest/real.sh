#!/bin/sh
# Runs in a disposable container with the real Kachana: real.sh systemd|plain
. /src/scripts/installtest/lib.sh
kind=$1 PORT=8090 HOST=ducks.example.test
BASE=http://127.0.0.1:$PORT CA='' # changes once there is HTTPS
R1="--release-url $REL/1.0.0 --allow-http"
jar=/tmp/jar

web() { curl -fsS $CA -b $jar -c $jar "$@"; }
log() { if [ $kind = systemd ]; then journalctl -u kachana --no-pager -o cat; else cat /tmp/server.log; fi; }
up() {
	if [ $kind = systemd ]; then systemctl start kachana
	else sh -c "echo \$\$ >/tmp/pid; exec $(cat /tmp/start)" >>/tmp/server.log 2>&1 & fi
	for _ in $(seq 50); do curl -fsS "$1" >/dev/null 2>&1 && return; sleep .2; done
	log | tail -n 20; fail "the server does not answer on $1"
}
down() {
	if [ $kind = systemd ]; then systemctl stop kachana
	else p=$(cat /tmp/pid); kill "$p"; while kill -0 "$p" 2>/dev/null; do sleep .1; done; fi
}
health=http://127.0.0.1:$PORT/healthz
# With systemd the commands stop and start the server themselves.
pause() { [ $kind = systemd ] || down; }
resume() { [ $kind = systemd ] || up "$1"; }

login() { rm -f $jar; web -o /dev/null -d name=sef -d password=tajneheslo $BASE/login; }
csrf() { web $BASE/settings | sed -n 's/.*name="csrf" value="\([^"]*\)".*/\1/p' | head -n 1; }
send() { path=$1; shift; web -o /dev/null -F csrf="$(csrf)" "$@" "$BASE$path"; }
# Texts of all posts and checksums of all files, as a logged-in person gets them.
content() {
	login
	for t in t/1 t/2 p/1/react; do # the last one has the images of all reactions
		web $BASE/$t >/tmp/page
		sed -n 's/.*<div class="text">\(.*\)<\/div>.*/\1/p' /tmp/page
		for f in $(grep -o '/file/[A-Za-z0-9_-]*?*[a-z]*' /tmp/page | sort -u); do web "$BASE$f" >/tmp/f; echo "$f $(sha256sum </tmp/f)"; done
	done
	for f in logo mascot icon-512 maskable-192 css; do web $BASE/brand/$f >/tmp/f; echo "brand $f $(sha256sum </tmp/f)"; done
	web $BASE/manifest.webmanifest
}

good 'install.sh installs the real Kachana' inst --mode lan --port $PORT $R1
sed -n 's/^  \(setpriv .*\)/\1/p' /tmp/out >/tmp/start
same 'version' "$(version)" "$(cat /media/first)"
up $health
ok '/healthz answers without a login'
code=$(log | sed -n 's/.*\/setup?code=\([A-Za-z0-9_-]*\).*/\1/p' | tail -n 1)
rm -f $jar
good 'the printed code creates the admin' web -o /dev/null -d name=sef -d password=tajneheslo -d password2=tajneheslo "$BASE/setup?code=$code"
same 'the setup continues' "$(web -o /dev/null -w '%{redirect_url}' $BASE/setup)" "$BASE/setup/look"
send /setup/look -F name=Rybnik -F anon_name=Kapr -F accent=#7aa2f7 -F theme=light -F lang=en
send /setup/mascot -F use=colour -F image=@/media/icon.png
send /setup/boards -F item=c0 -F category0=Obecne -F item=b0 -F on0=1 -F slug0=b -F name0=Cokoliv
invite=$(web $BASE/setup/invite | sed -n 's/.*value="[^"]*\(\/invite\/[^"]*\)".*/\1/p')
send /setup/invite
same 'the setup is over' "$(web -o /dev/null -w '%{redirect_url}' "$BASE/setup?code=$code")" "$BASE/"
good 'the invite from the setup makes an account' curl -fsS -o /dev/null -d name=kamos -d password=tajneheslo -d password2=tajneheslo "$BASE$invite"
send /admin/instance/logo -F use=colour -F image=@/media/icon.png
send /admin/instance/icon -F use=colour -F image=@/media/icon.png
send /admin/instance/css -F on=1 -F 'css=.top { color: red }'
good 'thread with MP4' send /b/b -F subject=Klip -F body=prvni -F 'image=@/media/h264_aac_keys.mp4'
good 'thread with WebM' send /b/b -F body=druhy -F 'image=@/media/vp9_opus.webm'
send /t/1 -F body=anonymne -F as=anon
send /p/1/react -F add=1
if [ $kind = systemd ]; then who=$(ps -o user= -C kachana); else who=$(stat -c %U "/proc/$(cat /tmp/pid)"); fi
same 'it runs as its own user' "$who" kachana
before=$(content)
[ "$(echo "$before" | grep -c /file/)" -ge 12 ] || fail "too few files: $before"

good 'backup of a running server' kachana backup --output /tmp/a.tar.gz
! grep -q 'Not in the backup' /tmp/out || fail 'the backup is not complete'
good 'verify' kachana verify /tmp/a.tar.gz
send /t/1 -F body=navic
[ "$(content)" != "$before" ] || fail 'the new post is missing'
# The service could plant links for a backup that root runs.
mkdir /root/foreign && mv $DATA/backups /tmp/backups 2>/dev/null || :
ln -s /root/foreign $DATA/backups
bad 'backup refuses a linked directory' kachana backup
same 'nothing was written there' "$(ls /root/foreign)" ''
rm $DATA/backups
[ ! -d /tmp/backups ] || mv /tmp/backups $DATA/backups
good 'the database is opened by its owner' /media/ops.test -test.run 'Links|ByItsOwner' -test.v
says 'PASS: TestDatabaseIsOpenedByItsOwner'
pause
good 'restore' kachana restore /tmp/a.tar.gz
resume $health
same 'returns the same posts and files' "$(content)" "$before"

pause
good 'update' kachana update --release-url $REL/1.1.0 --allow-http
resume $health
same 'the new version is there' "$(version)" 1.1.0
same 'the data survived' "$(content)" "$before"
pause
bad 'an update that damages the data and dies fails' kachana update --release-url $REL/crash --allow-http
says 'broken release'
resume $health
same 'the old version is back' "$(version)" 1.1.0
same 'and so is the data' "$(content)" "$before"
same 'no file changed owner' "$(find $DATA ! -user kachana)" ''

bad 'config refuses a taken port' kachana config --port 8099 # taken by the script outside
says 'already used'
good 'config changes the port' kachana config --port 8091
says restart
if [ $kind = systemd ]; then says 'systemctl restart kachana'; systemctl restart kachana; else down; fi
PORT=8091 BASE=http://127.0.0.1:8091 health=http://127.0.0.1:8091/healthz
up $health
same 'the public URL followed' "$(conf port) $(conf url | sed 's/.*://')" '8091 8091'
same 'the config still belongs to the service' "$(stat -c '%a %U' $DATA/kachana.conf)" '600 kachana'
same 'the data on the new port' "$(content)" "$before"

# Behind a router: the service has to find its private address with the few
# rights it has, without anybody changing the settings.
restart() { if [ $kind = systemd ]; then systemctl restart kachana; else down; fi; up $health; }
far=http://198.51.100.7:8091 near=http://$(hostname -I | awk '{ print $1 }'):8091
good 'config changes the public URL' kachana config --url $far
restart
! log | tail -n 5 | grep -q 'same network' || fail 'an address of a container was offered'
ok 'no local address inside a container'
rm -f /.dockerenv # from here on it looks like an ordinary machine
restart
log | tail -n 5 | grep -q 'In the same network as the server: http://[0-9.]*:8091$' || { log | tail -n 5; fail 'no local address'; }
ok 'the running service found its private address'
login
send /mod/invites -F uses=1 -F days=1
links=$(web -H 'X-Forwarded-Host: evil.test' $BASE/mod/invites | grep -o 'value="http[^"]*/invite/[^"]*"' | head -n 2)
same 'an invite has both links' "$(echo "$links" | sed 's/.*invite//' | sort -u | wc -l) $(echo "$links" | grep -c "$far")" '1 1'
local=$(echo "$links" | sed -n 's/value="\(.*\)"/\1/; 2p')
good 'the local one opens the registration' sh -c "curl -fsS $local | grep -q 'name=\"password2\"'"
[ $kind = systemd ] || down
good 'install.sh sets the local address' inst --mode lan --port 8091 --url $far
same 'the settings' "$(conf url) $(conf local-url)" "$far $near"
[ $kind = systemd ] || { up $health; down; }
good 'and leaves it out when there is no router' inst --mode lan --port 8091
same 'the settings' "$(conf url) $(conf local-url)" "$near "
up $health
same 'the data is the same' "$(content)" "$before"

# HTTPS with a certificate from the test authority. acme-url is in the config
# before the switch, so nothing ever talks to Let's Encrypt.
cp /pebble/ca.pem /usr/local/share/ca-certificates/pebble.crt
update-ca-certificates >/dev/null 2>&1
echo 'acme-url = https://pebble:14000/dir' >>$DATA/kachana.conf
[ $kind = systemd ] || down
good 'switch to its own HTTPS' inst --mode https --domain $HOST
same 'config' "$(conf tls) $(conf port) $(conf acme-url)" 'auto 443 https://pebble:14000/dir'
up http://127.0.0.1/healthz
ok '/healthz answers on port 80'
for _ in $(seq 60); do log | grep -q "certificate for $HOST is ready" && break; sleep .5; done
log | grep -q "certificate for $HOST is ready" || { log | tail -n 20; fail 'no certificate'; }
ok 'the test authority issued a certificate'
curl -fsS https://pebble:15000/roots/0 >/tmp/root.pem
BASE=https://$HOST CA="--cacert /tmp/root.pem --resolve $HOST:443:127.0.0.1"
same 'the data over verified HTTPS' "$(content)" "$before"
bad 'no certificate for another name' curl -sk --resolve evil.test:443:127.0.0.1 https://evil.test/
same 'port 80 redirects to the public URL only' "$(curl -s -o /dev/null -w '%{redirect_url}' -H 'Host: evil.test' http://127.0.0.1/t/1)" "https://$HOST/t/1"
serial() { curl -fsSv $CA -o /dev/null $BASE/login 2>&1 | grep -E 'start date|expire date'; sha256sum $DATA/certs/$HOST; }
s=$(serial)
good 'backup with the certificate' kachana backup --output /tmp/tls.tar.gz
tar tzf /tmp/tls.tar.gz | grep -q "certs/$HOST" || fail 'the certificate is not in the backup'
down
rm -rf $DATA/certs
good 'restore' kachana restore /tmp/tls.tar.gz
up http://127.0.0.1/healthz
same 'the same certificate is used again' "$(serial)" "$s"
pause
good 'update with HTTPS' kachana update --force --release-url $REL/1.1.0 --allow-http
resume http://127.0.0.1/healthz
same 'the data at the end' "$(content)" "$before"
echo PASSED
