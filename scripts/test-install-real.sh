#!/bin/bash
# Installs the real Kachana with install.sh in disposable containers, with
# systemd and without, and tries backup, restore, update, a change of the port
# and tls = auto against Pebble, the test server of Let's Encrypt. The logic of
# the installer itself is covered by test-install.sh.
# Usage: [RELEASE=DIR] scripts/test-install-real.sh [image...]
# With RELEASE, the files scripts/release.sh left in DIR are installed first;
# otherwise a build of what is here. The updates are always built here.
set -euo pipefail
release=${RELEASE:+$(realpath "$RELEASE")}
cd "$(dirname "$0")/.."
exec 9<"$0" # two runs would clean up each other's containers
flock -n 9 || { echo "another run is in progress" >&2; exit 1; }
images=("$@")
[ $# -gt 0 ] || images=(debian:12 ubuntu:24.04)
work=$(mktemp -d)
new_images=()
net=kachana-ops-real-net label=kachana-ops-real
pebble=ghcr.io/letsencrypt/pebble:latest

cleanup() {
	local c
	c=$(docker ps -aq --filter label=$label)
	[ -z "$c" ] || docker rm -fv $c >/dev/null
	c=$(docker network ls -q --filter label=$label)
	[ -z "$c" ] || docker network rm $c >/dev/null
	for i in "${new_images[@]}"; do docker rmi "$i" >/dev/null 2>&1 || :; done
	rm -rf "$work"
}
trap cleanup EXIT

build() { # build DIR VERSION PACKAGE [LDFLAGS]
	local dir=$work/rel/$1
	mkdir -p "$dir"
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$2 ${4:-}" -o "$dir/kachana-linux-amd64" "$3"
	echo "$2" >"$dir/VERSION"
	(cd "$dir" && sha256sum VERSION kachana-linux-* >SHA256SUMS)
}
echo building
if [ -n "$release" ]; then
	mkdir -p "$work/rel/1.0.0"
	cp "$release"/{VERSION,SHA256SUMS,kachana-linux-amd64,kachana-linux-arm64} "$work/rel/1.0.0/"
else
	build 1.0.0 1.0.0 ./cmd/kachana
fi
build 1.1.0 1.1.0 ./cmd/kachana
build crash 1.2.0 ./internal/ops/testapp '-X main.broken=crash' # wipes the uploads and dies
mkdir -p "$work/src/scripts" "$work/media"
cp install.sh "$work/src/"
cp -r scripts/installtest "$work/src/scripts/"
cp internal/video/testdata/*.{mp4,webm} "$work/media/"
cp "$work/rel/1.0.0/VERSION" "$work/media/first"
cp internal/push/pwa/icons/icon-512.png "$work/media/icon.png"
CGO_ENABLED=0 go test -c -o "$work/media/ops.test" ./internal/ops

have() { docker image inspect "$1" >/dev/null 2>&1; }
for i in nginx:1.27-alpine $pebble "${images[@]}"; do
	have "$i" || { docker pull -q "$i" >/dev/null; new_images+=("$i"); }
done
docker network create --label $label $net >/dev/null
common=(--label $label --network $net)
docker run -d "${common[@]}" --name kachana-ops-real-web --network-alias kachana-ops-web -v "$work/rel:/usr/share/nginx/html:ro" nginx:1.27-alpine >/dev/null
chmod -R a+rX "$work"
mounts=(-v "$work/src:/src:ro" -v "$work/media:/media:ro")

# Every tested container has an authority and a network of its own, because the
# authority looks the domain up by name.
one() { # one KIND IMAGE
	local kind=$1 tag=${2//[:.]/-} c image=$2 mine
	c=kachana-ops-real-$kind-$tag mine=$net-$kind-$tag
	docker network create --label $label "$mine" >/dev/null
	docker create --label $label --network "$mine" --network-alias pebble --name "$c-pebble" -e PEBBLE_VA_NOSLEEP=1 $pebble -config /test/config/kachana.json >/dev/null
	docker cp -q "$work/pebble.json" "$c-pebble:/test/config/kachana.json"
	docker cp -q "$c-pebble:/test/certs/pebble.minica.pem" "$work/$c.pem"
	docker start "$c-pebble" >/dev/null
	local run=(sleep 3600) extra=()
	if [ "$kind" = systemd ]; then
		docker build -q -t "$c" - >/dev/null <<-EOF
			FROM $2
			RUN apt-get update -qq && apt-get install -y -qq --no-install-recommends systemd procps >/dev/null
			CMD ["/lib/systemd/systemd"]
		EOF
		image=$c run=()
		extra=(--stop-signal SIGRTMIN+3 --cgroupns private --security-opt writable-cgroups=true --cap-add SYS_ADMIN
			--security-opt seccomp=unconfined --security-opt apparmor=unconfined --security-opt systempaths=unconfined
			--sysctl net.ipv4.ip_unprivileged_port_start=1024 --tmpfs /run --tmpfs /run/lock)
	fi
	docker run -d --label $label --network "$mine" --network-alias ducks.example.test "${mounts[@]}" -v "$work/$c.pem:/pebble/ca.pem:ro" \
		"${extra[@]}" --name "$c" "$image" "${run[@]}" >/dev/null
	docker network connect $net "$c"
	if [ "$kind" = systemd ]; then
		for _ in $(seq 30); do
			docker exec "$c" systemctl is-system-running 2>/dev/null | grep -Eq 'running|degraded' && break
			sleep 1
		done
	fi
	# Something else sits on this port.
	docker exec -d "$c" perl -MIO::Socket::INET -e '$s = IO::Socket::INET->new(Listen=>1,LocalAddr=>"0.0.0.0",LocalPort=>8099) or die; sleep 3600'
	docker exec "$c" sh /src/scripts/installtest/real.sh "$kind"
}
cat >"$work/pebble.json" <<'EOF'
{"pebble": {"listenAddress": "0.0.0.0:14000", "managementListenAddress": "0.0.0.0:15000",
 "certificate": "test/certs/localhost/cert.pem", "privateKey": "test/certs/localhost/key.pem",
 "httpPort": 80, "tlsPort": 443, "ocspResponderURL": "", "externalAccountBindingRequired": false}}
EOF
chmod a+r "$work/pebble.json"

pids=() names=()
for i in "${images[@]}"; do
	new_images+=("kachana-ops-real-systemd-${i//[:.]/-}")
	for kind in plain systemd; do
		one $kind "$i" >"$work/$kind-${i//[:.]/-}.log" 2>&1 &
		pids+=($!) names+=("$kind-${i//[:.]/-}")
	done
done
code=0
for n in "${!pids[@]}"; do
	wait "${pids[$n]}" || code=1
	[ "$(tail -n 1 "$work/${names[$n]}.log")" = PASSED ] || code=1
	echo "=== ${names[$n]}"
	cat "$work/${names[$n]}.log"
done
[ $code = 0 ] && echo "ALL PASSED" || echo "SOME FAILED"
exit $code
