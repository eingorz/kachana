#!/bin/sh
# Installs Kachana on Debian or Ubuntu. Run with --help for the options.
# Everything is in functions and starts on the last line, so a download that
# was cut off does nothing.
set -eu
umask 022

RELEASE_URL=https://github.com/eingorz/kachana/releases/latest/download
BIN=/usr/local/bin/kachana
ETC=/etc/kachana
UNIT=/etc/systemd/system/kachana.service
SVC=kachana
USER_NAME=kachana

mode='' domain='' port='' addr='' url='' local='' proxy='' data='' release='' lang=''
allow_http='' yes='' uninstall='' purge=''
tmp='' systemd=''

# t "Czech" "English"
t() { if [ "$lang" = cs ]; then printf '%s' "$1"; else printf '%s' "$2"; fi; }
say() { t "$@"; echo; }
die() { { t 'Chyba: ' 'Error: '; say "$@"; } >&2; exit 1; }

usage() {
	say "Instalace Kachany pro Debian a Ubuntu.

  install.sh [volby]        bez voleb se zeptá

  --mode https|proxy|lan    https: vlastní HTTPS na portech 80 a 443
                            proxy: vlastní port za reverse proxy
                            lan:   lokální síť přes HTTP
  --domain JMÉNO            doména, např. kachny.example.com
  --port ČÍSLO              port pro proxy a lan (výchozí 8080)
  --addr ADRESA             adresa, na které server poslouchá
  --url URL                 veřejná adresa, když nestačí doména
  --trusted-proxy IP,...    odkud smí proxy hlásit adresu návštěvníka
  --data SLOŽKA             data (výchozí /var/lib/kachana)
  --release-url URL         odkud stáhnout vydání
  --allow-http              povolí vydání ze serveru bez HTTPS
  --lang cs|en              jazyk
  --yes                     na nic se neptá
  --uninstall               odinstaluje, data nechá
  --uninstall --purge       odinstaluje a smaže i data a zálohy" \
"Installs Kachana on Debian and Ubuntu.

  install.sh [options]      asks when there are none

  --mode https|proxy|lan    https: its own HTTPS on ports 80 and 443
                            proxy: a port of your choice behind a reverse proxy
                            lan:   local network over HTTP
  --domain NAME             domain, e.g. ducks.example.com
  --port NUMBER             port for proxy and lan (default 8080)
  --addr ADDRESS            address the server listens on
  --url URL                 public address when the domain is not enough
  --trusted-proxy IP,...    where a proxy may report visitor addresses from
  --data DIR                data (default /var/lib/kachana)
  --release-url URL         where to download the release
  --allow-http              allow a release server without HTTPS
  --lang cs|en              language
  --yes                     never ask
  --uninstall               uninstall, keep the data
  --uninstall --purge       uninstall and delete the data and backups too"
}

parse_args() {
	while [ $# -gt 0 ]; do
		opt=$1 val=''
		case $opt in
		--*=*) val=${opt#*=} opt=${opt%%=*} ;;
		--mode | --domain | --port | --addr | --url | --trusted-proxy | --data | --release-url | --lang)
			[ $# -ge 2 ] || die "$opt potřebuje hodnotu." "$opt needs a value."
			val=$2
			shift
			;;
		esac
		case $val in *[[:cntrl:]]*) die "Neplatná hodnota $opt." "Invalid value for $opt." ;; esac
		case $opt in
		--mode) mode=$val ;;
		--domain) domain=$val ;;
		--port) port=$val ;;
		--addr) addr=$val ;;
		--url) url=$val ;;
		--trusted-proxy) proxy=$val ;;
		--data) data=$val ;;
		--release-url) release=$val ;;
		--lang) lang=$val ;;
		--allow-http) allow_http=1 ;;
		--yes | -y) yes=1 ;;
		--uninstall) uninstall=1 ;;
		--purge) purge=1 ;;
		--help | -h) usage; exit 0 ;;
		*) die "Neznámá volba $opt. Přehled vypíše --help." "Unknown option $opt. See --help." ;;
		esac
		shift
	done
}

pick_lang() {
	case ${KACHANA_LANG:-${LC_ALL:-${LANG:-}}} in cs* | sk*) lang=cs ;; *) lang=en ;; esac
	# --lang counts for errors in the other options too.
	prev=''
	for a; do
		case $a in --lang=*) lang=${a#*=} ;; esac
		[ "$prev" != --lang ] || lang=$a
		prev=$a
	done
	case $lang in cs | en) ;; *) lang=en; die '' '--lang is cs or en.' ;; esac
}

# The script itself may come through a pipe, so questions go to the terminal.
has_tty() { [ -z "$yes" ] && (: </dev/tty) 2>/dev/null; }

ask() { # ask VARIABLE "Czech" "English" DEFAULT
	{ t "$2" "$3"; [ -z "$4" ] || printf ' [%s]' "$4"; printf ': '; } >/dev/tty
	read -r reply </dev/tty || die 'Vstup skončil.' 'End of input.'
	eval "$1=\${reply:-\$4}"
}

# --- system -----------------------------------------------------------------

check_system() {
	[ "$(id -u)" = 0 ] || die 'Spusť instalaci jako root, třeba přes sudo.' 'Run the installer as root, for example with sudo.'
	ids=''
	[ ! -r /etc/os-release ] || ids=$(. /etc/os-release && echo " ${ID:-} ${ID_LIKE:-} ")
	case $ids in
	*' debian '* | *' ubuntu '*) ;;
	*) die 'Podporovaný je jen Debian a Ubuntu.' 'Only Debian and Ubuntu are supported.' ;;
	esac
	arch=$(dpkg --print-architecture)
	case $arch in
	amd64 | arm64) ;;
	*) die "Architektura $arch není podporovaná, jen amd64 a arm64." "Architecture $arch is not supported, only amd64 and arm64." ;;
	esac
	[ ! -d /run/systemd/system ] || systemd=1
}

install_value() { # value from the file a previous run left
	[ ! -f "$ETC/install.conf" ] || sed -n "s/^$1=//p" "$ETC/install.conf" | head -n 1
}

conf_get() {
	[ ! -f "$conf" ] || sed -n "s/^[[:space:]]*$1[[:space:]]*=[[:space:]]*//p" "$conf" | sed 's/[[:space:]]*$//; s/^"//; s/"$//' | tail -n 1
}

active() { [ -n "$systemd" ] && systemctl is-active --quiet "$SVC"; }

# Reads the kernel's own list, so it needs no extra package.
port_busy() {
	hex=$(printf '%04X' "$1")
	cat /proc/net/tcp /proc/net/tcp6 2>/dev/null |
		awk -v p="$hex" '$4 == "0A" { n = split($2, a, ":"); if (a[n] == p) hit = 1 } END { exit !hit }'
}

port_owner() {
	command -v ss >/dev/null || return 0
	ss -Hltnp "sport = :$1" 2>/dev/null | sed -n 's/.*users:(("\([^"]*\)".*/ (\1)/p' | head -n 1
}

# Our own running server does not count.
port_free() {
	if active; then
		case " $own_ports " in *" $1 "*) return 0 ;; esac
	fi
	! port_busy "$1"
}

valid_port() {
	case $1 in '' | *[!0-9]* | ??????*) return 1 ;; esac
	[ "$1" -ge 1 ] && [ "$1" -le 65535 ]
}

valid_domain() {
	case $1 in '' | *[!A-Za-z0-9.-]* | .* | -* | *. | *..*) return 1 ;; esac
}

# --- questions --------------------------------------------------------------

choose() {
	conf=$data/kachana.conf
	[ ! -L "$conf" ] || die "$conf je symlink." "$conf is a symlink."
	old_port=$(conf_get port) own_ports=$(conf_get port)
	[ "$(conf_get tls)" != auto ] || own_ports="80 443"

	# A second run without settings keeps what is there.
	keep=''
	if [ -f "$conf" ] && [ -z "$mode$domain$port$addr$url$proxy" ]; then
		keep=1
		return
	fi
	if [ -f "$conf" ] && [ -z "$mode" ]; then
		die 'Ke změně nastavení přidej i --mode.' 'Add --mode to change the settings.'
	fi

	if [ -z "$mode" ]; then
		has_tty || die 'Chybí --mode https, proxy, nebo lan. Přehled vypíše --help.' 'Missing --mode https, proxy or lan. See --help.'
		say '
Jak se k serveru budou lidé připojovat?
  1) https  vlastní doména, certifikát si server zařídí sám (porty 80 a 443)
  2) proxy  na vlastním portu za reverse proxy, která řeší HTTPS
  3) lan    jen v lokální síti přes HTTP' '
How will people connect to the server?
  1) https  your own domain, the server gets its certificate (ports 80 and 443)
  2) proxy  on a port of your choice behind a reverse proxy that does HTTPS
  3) lan    only in the local network over HTTP' >/dev/tty
		while :; do
			ask mode 'Volba' 'Choice' 1
			case $mode in 1) mode=https ;; 2) mode=proxy ;; 3) mode=lan ;; esac
			case $mode in https | proxy | lan) break ;; esac
		done
	fi
	case $mode in
	https | proxy | lan) ;;
	*) die 'Režim je https, proxy, nebo lan.' 'The mode is https, proxy or lan.' ;;
	esac

	if [ "$mode" != lan ] && [ -z "$domain$url" ]; then
		has_tty || die "Režim $mode potřebuje --domain." "Mode $mode needs --domain."
		until valid_domain "$domain"; do ask domain 'Doména (např. kachny.example.com)' 'Domain (e.g. ducks.example.com)' ''; done
	fi
	[ -z "$domain" ] || valid_domain "$domain" || die "Neplatná doména $domain." "Invalid domain $domain."

	if [ "$mode" = https ]; then
		[ -n "$domain" ] || die 'Režim https potřebuje --domain.' 'Mode https needs --domain.'
		[ -z "$port" ] || [ "$port" = 443 ] || die 'Režim https používá porty 80 a 443. Vlastní port umí režim proxy.' 'Mode https uses ports 80 and 443. Use mode proxy for a port of your own.'
		for p in 80 443; do
			port_free $p || die "Port $p už používá jiný program$(port_owner $p). Uvolni ho, nebo zvol režim proxy." "Port $p is already used by another program$(port_owner $p). Free it or use mode proxy."
		done
		port=443
		return
	fi
	if [ -z "$port" ]; then
		port=${old_port:-8080}
		[ "$port" != 443 ] || port=8080
		if has_tty; then
			while :; do
				ask port 'Port' 'Port' "$port"
				if ! valid_port "$port"; then
					say 'Port je číslo od 1 do 65535.' 'The port is a number from 1 to 65535.' >/dev/tty
					port=8080
				elif ! port_free "$port"; then
					say "Port $port už používá jiný program$(port_owner "$port")." "Port $port is already used by another program$(port_owner "$port")." >/dev/tty
				else
					break
				fi
			done
		fi
	fi
	valid_port "$port" || die 'Port je číslo od 1 do 65535.' 'The port is a number from 1 to 65535.'
	port_free "$port" || die "Port $port už používá jiný program$(port_owner "$port"). Zvol jiný přes --port." "Port $port is already used by another program$(port_owner "$port"). Choose another with --port."
}

all_addresses() {
	if [ -s /proc/net/if_inet6 ] && [ "$(cat /proc/sys/net/ipv6/bindv6only 2>/dev/null)" = 0 ]; then
		echo ::
	else
		echo 0.0.0.0
	fi
}

fill_in() {
	if [ -z "$addr" ]; then
		addr=$(all_addresses)
		# In a container the proxy connects from outside.
		[ "$mode" != proxy ] || [ -z "$systemd" ] || addr=127.0.0.1
	fi
	if [ "$mode" = proxy ] && [ -z "$proxy" ] && [ -n "$systemd" ]; then proxy=127.0.0.1,::1; fi
	if [ -z "$url" ]; then
		case $mode in
		lan)
			host=$domain
			[ -n "$host" ] || host=$(hostname -I 2>/dev/null | awk '{ print $1 }')
			case $host in '') host=localhost ;; *:*) host="[$host]" ;; esac
			url=http://$host
			[ "$port" = 80 ] || url=$url:$port
			;;
		*) url=https://$domain ;;
		esac
	fi
}

# --- download ---------------------------------------------------------------

need_downloader() {
	# A minimal system may lack even the certificates HTTPS needs.
	if { command -v curl >/dev/null || command -v wget >/dev/null; } && [ -s /etc/ssl/certs/ca-certificates.crt ]; then return; fi
	say 'Instaluju curl a certifikáty' 'Installing curl and certificates'
	export DEBIAN_FRONTEND=noninteractive
	{ apt-get update -qq && apt-get install -y -qq --no-install-recommends curl ca-certificates; } >"$tmp/apt.log" 2>&1 ||
		{ cat "$tmp/apt.log" >&2; die 'Instalace curl selhala.' 'Installing curl failed.'; }
}

fetch() { # fetch NAME: from the release into $tmp
	if command -v curl >/dev/null; then
		proto='=https'
		[ -z "$allow_http" ] || proto='=http,https'
		curl -fsSL --retry 3 --connect-timeout 20 --proto "$proto" --proto-redir "$proto" -o "$tmp/$1" "$release/$1"
	else
		only=--https-only
		[ -z "$allow_http" ] || only=''
		wget -q --tries=3 --timeout=60 $only -O "$tmp/$1" "$release/$1"
	fi || die "Nejde stáhnout $release/$1" "Cannot download $release/$1"
	[ "$1" = SHA256SUMS ] && return
	want=$(awk -v f="$1" '$2 == f || $2 == "*" f { print $1; exit }' "$tmp/SHA256SUMS")
	got=$(sha256sum "$tmp/$1" | cut -d ' ' -f 1)
	[ -n "$want" ] && [ "$want" = "$got" ] ||
		die "Kontrolní součet souboru $1 nesedí, nic se nenainstalovalo." "The checksum of $1 does not match, nothing was installed."
}

http_ok() {
	if command -v curl >/dev/null; then
		curl -fsS --noproxy '*' -m 3 -o /dev/null "$1" 2>/dev/null
	else
		wget -q --no-proxy --tries=1 --timeout=3 -O /dev/null "$1" 2>/dev/null
	fi
}

# The address of this machine in its network, not one for containers or a VPN.
local_address() {
	route=$(ip -4 route get 192.0.2.1 2>/dev/null | head -n 1) || :
	case $route in *' dev tun'* | *' dev tap'* | *' dev wg'* | *' dev tailscale'* | *' dev ppp'*) route='' ;; esac
	out=$(echo "$route" | sed -n 's/.* src \([0-9.]*\).*/\1/p')
	for a in $out $(hostname -I 2>/dev/null); do
		case $a in
		*:* | 172.17.*) ;;
		10.* | 192.168.* | 172.1[6-9].* | 172.2[0-9].* | 172.3[01].*) echo "$a"; return ;;
		esac
	done
}

# People next to the server often cannot open the public address of its router.
# With HTTPS they need it all the same, because of the cookies.
fill_in_local() {
	case $url in http://*) ;; *) return ;; esac
	case $addr in 127.* | ::1 | localhost) return ;; esac
	timeout 5 "$BIN" --help 2>&1 | grep -q -e --local-url || return 0 # an older version
	local=$(local_address)
	[ -n "$local" ] || return 0
	local=http://$local
	[ "$port" = 80 ] || local=$local:$port
	[ "$local" != "$url" ] || local=''
}

install_binary() {
	# An installed version stays; only "kachana update" can go back safely.
	if [ -x "$BIN" ] && have=$("$BIN" version 2>/dev/null); then
		say "Už je nainstalováno: $have. Novou verzi nasadí: sudo kachana update" "Already installed: $have. To get a new version run: sudo kachana update"
		return
	fi
	case $release in
	https://*) ;;
	http://*) [ -n "$allow_http" ] || die 'Vydání musí být na HTTPS, jinak přidej --allow-http.' 'The release must be on HTTPS, or add --allow-http.' ;;
	*) die "Neplatná adresa vydání $release." "Invalid release address $release." ;;
	esac
	need_downloader
	say "Stahuju Kachanu pro $arch" "Downloading Kachana for $arch"
	fetch SHA256SUMS
	fetch "kachana-linux-$arch"
	install -m 0755 "$tmp/kachana-linux-$arch" "$BIN.new"
	if ! have=$("$BIN.new" version 2>&1); then
		rm -f "$BIN.new"
		die "Stažený program nejde spustit: $have" "The downloaded program does not run: $have"
	fi
	mv -f "$BIN.new" "$BIN"
}

# --- files ------------------------------------------------------------------

check_data_dir() {
	case $data in
	/*) ;;
	*) die '--data musí být celá cesta.' '--data must be a full path.' ;;
	esac
	case $data in
	*[!A-Za-z0-9/._-]* | */../* | */.. | */./* | */. | *//*) die 'V cestě k datům smí být jen písmena, čísla, tečka, pomlčka a podtržítko.' 'The data path may only have letters, digits, dots, dashes and underscores.' ;;
	/ | /bin | /boot | /dev* | /etc | /home | /lib* | /media | /mnt | /opt | /proc* | /root | /run* | /sbin | /srv | /sys* | /tmp* | /usr | /var | /var/lib | /var/tmp*)
		die "$data se pro data nehodí, zvol vlastní podsložku." "$data is not suitable for data, choose a directory of its own."
		;;
	esac
	if [ -d "$data" ] && [ ! -e "$data/kachana.db" ] && [ ! -e "$data/kachana.conf" ] && [ -n "$(ls -A "$data")" ]; then
		die "Složka $data není prázdná a není od Kachany." "The directory $data is not empty and does not belong to Kachana."
	fi
}

make_user() {
	id "$USER_NAME" >/dev/null 2>&1 && return
	useradd --system --user-group --home-dir "$data" --no-create-home --shell /usr/sbin/nologin "$USER_NAME"
}

make_data() {
	mkdir -p "$(dirname "$data")"
	[ -d "$data" ] || install -d -m 0700 -o "$USER_NAME" -g "$USER_NAME" "$data"
	# Data brought from another machine belongs to somebody else.
	if [ "$(stat -c %U "$data")" != "$USER_NAME" ] ||
		{ [ -e "$data/kachana.db" ] && [ "$(stat -c %U "$data/kachana.db")" != "$USER_NAME" ]; }; then
		chown -Rh "$USER_NAME:$USER_NAME" "$data"
	fi
	chmod 0700 "$data"
}

# Rewrites only the lines this script manages and keeps the rest of the file.
write_conf() {
	{
		if [ -f "$conf" ]; then
			grep -Ev '^[[:space:]]*(addr|port|url|local-url|tls|trusted-proxy)[[:space:]]*=' "$conf" || :
		else
			t '# Nastavení Kachany. Po změně: sudo systemctl restart kachana' '# Kachana settings. After a change: sudo systemctl restart kachana'
			echo
		fi
		echo "addr = $addr"
		echo "port = $port"
		echo "url = $url"
		[ -z "$local" ] || echo "local-url = $local"
		[ "$mode" != https ] || echo 'tls = auto'
		[ -z "$proxy" ] || echo "trusted-proxy = $proxy"
	} >"$tmp/conf"
	put_conf "$tmp/conf"
}

# mv replaces the name itself, so a planted symlink is never written through.
put_conf() {
	new=$(mktemp "$data/.kachana-tmp-conf.XXXXXX")
	cat "$1" >"$new"
	chown "$USER_NAME:$USER_NAME" "$new"
	chmod 0600 "$new"
	mv -fT "$new" "$conf"
}

write_unit() {
	caps='' home=yes
	final=$(conf_get port)
	if [ "$(conf_get tls)" = auto ] || [ "${final:-8080}" -lt 1024 ]; then caps=CAP_NET_BIND_SERVICE; fi
	case $data in /home/* | /root/*) home=read-only ;; esac
	cat >"$tmp/unit" <<-EOF
		# Written by install.sh. Put your changes into: systemctl edit kachana
		[Unit]
		Description=Kachana
		After=network-online.target
		Wants=network-online.target

		[Service]
		User=$USER_NAME
		Group=$USER_NAME
		ExecStart=$BIN --data $data
		Restart=on-failure
		RestartSec=3
		UMask=0077
		AmbientCapabilities=$caps
		CapabilityBoundingSet=$caps
		NoNewPrivileges=yes
		ProtectSystem=strict
		ReadWritePaths=$data
		ProtectHome=$home
		PrivateTmp=yes
		PrivateDevices=yes
		ProtectClock=yes
		ProtectControlGroups=yes
		ProtectHostname=yes
		ProtectKernelLogs=yes
		ProtectKernelModules=yes
		ProtectKernelTunables=yes
		ProtectProc=invisible
		RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX
		RestrictNamespaces=yes
		RestrictRealtime=yes
		RestrictSUIDSGID=yes
		LockPersonality=yes
		MemoryDenyWriteExecute=yes
		SystemCallArchitectures=native
		SystemCallFilter=@system-service
		SystemCallErrorNumber=EPERM

		[Install]
		WantedBy=multi-user.target
	EOF
	install -m 0644 "$tmp/unit" "$UNIT.new"
	mv -f "$UNIT.new" "$UNIT"
}

write_install_conf() {
	mkdir -p "$ETC"
	{
		echo '# Written by install.sh, read by "kachana backup", "restore" and "update".'
		echo "data=$data"
		[ -z "$systemd" ] || echo "service=$SVC"
		[ "$release" = "$RELEASE_URL" ] || echo "release_url=$release"
	} >"$tmp/install.conf"
	install -m 0644 "$tmp/install.conf" "$ETC/install.conf.new"
	mv -f "$ETC/install.conf.new" "$ETC/install.conf"
}

# --- service ----------------------------------------------------------------

health_url() {
	h=$(conf_get addr) p=$(conf_get port)
	case $h in '' | 0.0.0.0 | ::) h=127.0.0.1 ;; *:*) h="[$h]" ;; esac
	[ "$(conf_get tls)" != auto ] || p=80
	echo "http://$h:${p:-8080}/healthz"
}

start_service() {
	systemctl daemon-reload
	systemctl enable --quiet "$SVC" 2>/dev/null || systemctl enable "$SVC"
	systemctl reset-failed "$SVC" 2>/dev/null || :
	systemctl restart "$SVC" || return 1
	u=$(health_url) limit=$(($(date +%s) + 30))
	while [ "$(date +%s)" -lt $limit ]; do
		if http_ok "$u"; then return 0; fi
		# It keeps crashing, waiting longer will not help.
		[ "$(systemctl show -p NRestarts --value "$SVC")" -lt 3 ] || return 1
		sleep 1
	done
	return 1
}

run_service() {
	if start_service; then return; fi
	journalctl -u "$SVC" -n 20 --no-pager -o cat >&2 || :
	if [ -f "$tmp/conf.old" ] && [ -f "$tmp/unit.old" ]; then
		put_conf "$tmp/conf.old"
		install -m 0644 "$tmp/unit.old" "$UNIT"
		if start_service; then
			die 'S novým nastavením server neodpovídá, vrátilo se původní.' 'The server does not answer with the new settings, the previous ones are back.'
		fi
	fi
	die "Server neodpovídá na $(health_url). Log: journalctl -u $SVC" "The server does not answer on $(health_url). Log: journalctl -u $SVC"
}

finish() {
	public=$(conf_get url)
	echo
	if [ -z "$systemd" ]; then
		say "Hotovo. Systemd tu neběží, takže server spustíš na popředí takhle:" "Done. There is no systemd here, so start the server in the foreground like this:"
		echo
		echo "  setpriv --reuid=$USER_NAME --regid=$USER_NAME --clear-groups --no-new-privs $BIN --data $data"
		echo
		if [ "$mode" = proxy ] && [ -z "$proxy" ]; then
			say "Aby server viděl adresy návštěvníků, přidej do $conf řádek trusted-proxy = adresa tvé proxy." "To let the server see visitor addresses, add the line trusted-proxy = address of your proxy to $conf."
		fi
	else
		say "Hotovo, Kachana běží na $public" "Done, Kachana is running on $public"
		# Every start has a new code, and the link can have two addresses.
		setup=$(journalctl -u "$SVC" -n 50 --no-pager -o cat 2>/dev/null | grep -F '/setup?code=') || :
		code=$(echo "$setup" | sed -n '$s/.*code=//p')
		[ -z "$code" ] || echo "$setup" | grep -F -e "$code"
	fi
	say "Nastavení: $conf" "Settings:  $conf"
	say "Záloha:    sudo kachana backup" "Backup:    sudo kachana backup"
}

# --- uninstall --------------------------------------------------------------

do_uninstall() {
	if [ -n "$purge" ] && [ -d "$data" ]; then
		[ -e "$data/kachana.db" ] || [ -e "$data/kachana.conf" ] || die "V $data nejsou data Kachany, nic nemažu." "There is no Kachana data in $data, nothing was deleted."
		if [ -z "$yes" ]; then
			has_tty || die 'Smazání dat potvrď přidáním --yes.' 'Confirm deleting the data by adding --yes.'
			ask word "Smažou se data i zálohy v $data. Pro potvrzení napiš SMAZAT" "This deletes the data and backups in $data. Type DELETE to confirm" ''
			[ "$word" = SMAZAT ] || [ "$word" = DELETE ] || die 'Zrušeno, nic se nezměnilo.' 'Cancelled, nothing was changed.'
		fi
	fi
	if [ -n "$systemd" ] && [ -f "$UNIT" ]; then
		systemctl disable --now --quiet "$SVC" 2>/dev/null || systemctl stop "$SVC"
	fi
	rm -f "$UNIT" "$BIN" "$BIN.new" "$BIN.previous" "$ETC/install.conf" "$ETC/install.conf.new"
	[ ! -d "$ETC" ] || rmdir "$ETC" 2>/dev/null || :
	[ -z "$systemd" ] || systemctl daemon-reload
	if [ -z "$purge" ]; then
		say 'Kachana je odinstalovaná.' 'Kachana was uninstalled.'
		[ ! -d "$data" ] || say "Data zůstala v $data. Smaže je --uninstall --purge." "The data was kept in $data. Use --uninstall --purge to delete it."
		return
	fi
	if [ -d "$data" ]; then
		rm -rf "$data/kachana.db" "$data/kachana.db-wal" "$data/kachana.db-shm" "$data/kachana.conf" \
			"$data/uploads" "$data/backups" "$data/certs" "$data"/before-restore-* "$data"/.kachana-*
		rmdir "$data" 2>/dev/null || say "V $data zůstaly soubory, které nejsou od Kachany." "Files that do not belong to Kachana were left in $data."
	fi
	! id "$USER_NAME" >/dev/null 2>&1 || userdel "$USER_NAME" || :
	say 'Kachana je odinstalovaná i s daty.' 'Kachana was uninstalled together with its data.'
}

# ----------------------------------------------------------------------------

main() {
	pick_lang "$@"
	parse_args "$@"
	[ -z "$purge" ] || [ -n "$uninstall" ] || die '--purge patří k --uninstall.' '--purge goes with --uninstall.'
	check_system
	was=$(install_value data)
	if [ -n "$was" ] && [ -n "$data" ] && [ "${data%/}" != "$was" ]; then
		die "Kachana už má data v $was. Jinou složku nejde zvolit znovu." "Kachana already keeps its data in $was. The directory cannot be changed."
	fi
	data=${data:-${was:-/var/lib/kachana}}
	data=${data%/}
	release=${release:-${KACHANA_RELEASE_URL:-$(install_value release_url)}}
	release=${release:-$RELEASE_URL}
	release=${release%/}
	if [ -n "$uninstall" ]; then
		do_uninstall
		return
	fi
	check_data_dir
	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' EXIT
	trap 'exit 130' INT TERM HUP
	choose
	install_binary
	make_user
	make_data
	if [ -f "$conf" ]; then cp "$conf" "$tmp/conf.old"; fi
	if [ -f "$UNIT" ]; then cp "$UNIT" "$tmp/unit.old"; fi
	if [ -z "$keep" ]; then
		fill_in
		fill_in_local
		write_conf
	fi
	write_install_conf
	if [ -n "$systemd" ]; then
		write_unit
		run_service
	fi
	finish
}

main "$@"
