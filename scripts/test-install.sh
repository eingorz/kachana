#!/bin/bash
# Tries install.sh, backup, restore and update in disposable containers with a
# small stand-in for Kachana. Nothing touches this machine outside of Docker.
# Usage: scripts/test-install.sh [image...]
set -euo pipefail
cd "$(dirname "$0")/.."
exec 9<"$0" # two runs would clean up each other's containers
flock -n 9 || { echo "another run is in progress" >&2; exit 1; }
images=("$@")
[ $# -gt 0 ] || images=(debian:12 debian:13 ubuntu:22.04 ubuntu:24.04)
work=$(mktemp -d)
new_images=()
net=kachana-ops-net

cleanup() {
	local c
	c=$(docker ps -aq --filter label=kachana-ops-test)
	[ -z "$c" ] || docker rm -fv $c >/dev/null
	docker network rm $net >/dev/null 2>&1 || :
	for i in "${new_images[@]}"; do docker rmi "$i" >/dev/null 2>&1 || :; done
	rm -rf "$work"
}
trap cleanup EXIT

build() { # build DIR VERSION BROKEN ARCH...
	local dir=$work/rel/$1 version=$2 broken=$3 arch
	mkdir -p "$dir"
	for arch in "${@:4}"; do
		CGO_ENABLED=0 GOARCH=$arch go build -trimpath -ldflags "-s -w -X main.version=$version -X main.broken=$broken" \
			-o "$dir/kachana-linux-$arch" ./internal/ops/testapp || return 1
	done
	echo "$version" >"$dir/VERSION"
	(cd "$dir" && sha256sum VERSION kachana-linux-* >SHA256SUMS)
}
echo "building"
# The first build fills the cache, the others then only link.
build 1.0.0 1.0.0 '' amd64 arm64
builds=()
build 1.1.0 1.1.0 '' amd64 & builds+=($!)
build crash 1.2.0 crash amd64 & builds+=($!)
build sick 1.2.0 sick amd64 & builds+=($!)
for p in "${builds[@]}"; do wait "$p"; done
cp -r "$work/rel/1.1.0" "$work/rel/badsum"
echo x >>"$work/rel/badsum/kachana-linux-amd64"
sed -i s/1.1.0/1.3.0/ "$work/rel/badsum/VERSION"
(cd "$work/rel/badsum" && sum=$(sha256sum VERSION) && sed -i "s/^.*  VERSION$/$sum/" SHA256SUMS)
mkdir -p "$work/src/scripts"
cp install.sh "$work/src/"
cp -r scripts/installtest "$work/src/scripts/"
chmod -R a+rX "$work"

have() { docker image inspect "$1" >/dev/null 2>&1; }
for i in nginx:1.27-alpine "${images[@]}"; do
	have "$i" || { docker pull -q "$i" >/dev/null; new_images+=("$i"); }
done
docker network create --label kachana-ops-test $net >/dev/null
common=(--label kachana-ops-test --network $net)
docker run -d "${common[@]}" --name kachana-ops-web -v "$work/rel:/usr/share/nginx/html:ro" nginx:1.27-alpine >/dev/null
mounts=(-v "$work/src:/src:ro" -v "$work/rel:/rel:ro")

plain() {
	local c=kachana-ops-plain-${1//[:.]/-}
	docker run -d "${common[@]}" "${mounts[@]}" --name "$c" "$1" sleep 3600 >/dev/null
	docker exec "$c" sh /src/scripts/installtest/plain-1.sh || return 1
	docker exec -d "$c" sh -c 'echo $$ >/tmp/pid; exec $(cat /tmp/start)'
	sleep 2
	docker exec kachana-ops-web wget -qO- "http://$c:8090/" >/dev/null || { echo "FAIL  not reachable from another machine"; return 1; }
	echo "ok    reachable from another machine"
	docker exec "$c" sh /src/scripts/installtest/plain-2.sh
}

with_systemd() {
	local c=kachana-ops-systemd-${1//[:.]/-}
	docker build -q -t "$c" - >/dev/null <<-EOF || return 1
		FROM $1
		RUN apt-get update -qq && apt-get install -y -qq --no-install-recommends systemd procps >/dev/null
		CMD ["/lib/systemd/systemd"]
	EOF
	# Enough rights for systemd to sandbox a service, but not --privileged.
	docker run -d "${common[@]}" "${mounts[@]}" --name "$c" --stop-signal SIGRTMIN+3 \
		--cgroupns private --security-opt writable-cgroups=true --cap-add SYS_ADMIN \
		--security-opt seccomp=unconfined --security-opt apparmor=unconfined --security-opt systempaths=unconfined \
		--sysctl net.ipv4.ip_unprivileged_port_start=1024 --tmpfs /run --tmpfs /run/lock "$c" >/dev/null || return 1
	for _ in $(seq 30); do
		docker exec "$c" systemctl is-system-running 2>/dev/null | grep -Eq 'running|degraded' && break
		sleep 1
	done
	docker exec "$c" sh /src/scripts/installtest/systemd.sh
}

pids=() names=()
for i in "${images[@]}"; do
	new_images+=("kachana-ops-systemd-${i//[:.]/-}")
	for kind in plain with_systemd; do
		$kind "$i" >"$work/$kind-${i//[:.]/-}.log" 2>&1 &
		pids+=($!) names+=("$kind-${i//[:.]/-}")
	done
done
code=0
for n in "${!pids[@]}"; do
	wait "${pids[$n]}" || code=1
	log=$work/${names[$n]}.log
	[ "$(tail -n 1 "$log")" = PASSED ] || code=1
	echo "=== ${names[$n]}"
	cat "$log"
done
[ $code = 0 ] && echo "ALL PASSED" || echo "SOME FAILED"
exit $code
