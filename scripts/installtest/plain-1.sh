#!/bin/sh
# Runs in a clean container without systemd. Leaves the server to be started.
. /src/scripts/installtest/lib.sh
bad 'the mode is required without a terminal' inst --yes
says '--mode'
bad 'a wrong port is refused' inst --mode lan --port 99999
bad 'a wrong domain is refused' inst --mode proxy --domain 'a b'
bad 'a system directory is refused' inst --mode lan --data /etc

# Pretend to be arm64: the right file is chosen, though it cannot run here.
mkdir /tmp/fake
printf '#!/bin/sh\necho arm64\n' >/tmp/fake/dpkg
chmod +x /tmp/fake/dpkg

PATH=/tmp/fake:$PATH bad 'arm64 takes the arm64 binary' inst --mode lan --release-url $REL/1.0.0 --allow-http
says 'Downloading Kachana for arm64'
says 'does not run'
[ ! -e /usr/local/bin/kachana ] || fail 'a binary that does not run was installed'

good 'one command installs' inst --mode lan --port 8090 --release-url $REL/1.0.0 --allow-http
says 'no systemd'
sed -n 's/^  \(setpriv .*\)/\1/p' /tmp/out >/tmp/start
[ -s /tmp/start ] || fail 'the start command is missing'
