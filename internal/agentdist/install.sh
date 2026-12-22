#!/bin/sh
# Installs cf-agent as a systemd service (on OPNsense/FreeBSD as an rc.d
# service) and enrolls it with ClusterForge.
#
#   curl -fsSL https://clusterforge.example/install/agent.sh \
#     | sudo sh -s -- --server https://clusterforge.example --token cfe_...
#
# Running it again with a new token updates the agent and enrolls it again.
#
# With --no-enroll instead of --token the agent is only installed, for your
# own golden image: the agent enrolls as soon as ClusterForge puts
# /etc/clusterforge/enroll.json in the new VM.
#
# With --upgrade instead of --token an enrolled agent is updated to the
# server's version: a new binary after a checksum check, the enrollment in
# /etc/clusterforge/agent.json stays, and the service restarts.
#
# With --uninstall (no --server needed) the agent is stopped and removed:
# its binary, its services and /etc/clusterforge (enrollment and keys).
# What the agent changed on the machine stays; the script lists it.
#
# The server must use https. --allow-http allows http, only in a trusted
# network: otherwise whoever can intercept the traffic can send root
# commands to this machine.
#
# Signed: next to the binaries the server offers cf-agent.manifest, with the
# version, protocol and sha256 of each binary, and a minisign signature over
# it. The script checks that signature with the public key (minisign if
# present, otherwise openssl 3), and that the binary matches both the
# manifest and its .sha256. Options:
#   --version V      install exactly version V, otherwise stop (default: the
#                    version this server offers)
#   --pubkey RW...   require a signature with this key (default: this
#                    server's key; pin it yourself from the release notes if
#                    you do not trust the server)
#   --skip-signature check only the sha256 (not recommended)
# If the server offers no signed agents (own build without a key), the script
# says so and checks only the sha256, unless --pubkey is given: then it stops.
#
# --fingerprint sha256//PIN: the server is ClusterForge's own HTTPS listener
# with a self-signed certificate. The script and the agent then trust only
# the server key with this pin (the server shows it in its log and under
# Settings -> Agent address). Needs curl.
#
# Both install cf-agent-fault-clear.service: at boot it reverts the faults of
# a disaster drill that are still in the state, even if the agent itself
# does not start.
set -eu

SERVER=""
TOKEN=""
NO_ENROLL=0
UPGRADE=0
ALLOW_HTTP=0
PIN=""
PUBKEY=""
SKIP_SIG=0
FPR=""
UNINSTALL=0
# The server fills in these two lines when it serves the script (agentdist.InstallScript).
CF_PUBKEY_DEFAULT=""
CF_PIN_DEFAULT=""
# CF_INSTALL_ROOT puts everything under another directory; for the tests only.
ROOT="${CF_INSTALL_ROOT:-}"
BIN="$ROOT/usr/local/bin/cf-agent"
ETC="$ROOT/etc/clusterforge"
# uninstall_agent stops and removes the agent: its binary, its services and
# /etc/clusterforge (the enrollment and its keys). It does not undo what the
# agent or ClusterForge changed on the machine, and lists what stays.
uninstall_agent() {
	if [ "$(id -u)" != 0 ] && [ -z "$ROOT" ]; then
		echo "run this script as root, for example with sudo" >&2
		exit 1
	fi
	OS="${CF_INSTALL_OS:-$(uname -s)}"
	if [ "$OS" = FreeBSD ]; then
		[ -z "$ROOT" ] && service cf_agent stop >/dev/null 2>&1 || true
		rm -f "$ROOT/usr/local/etc/rc.d/cf_agent" "$ROOT/etc/rc.conf.d/cf_agent"
	else
		if [ -z "$ROOT" ] && command -v systemctl >/dev/null 2>&1; then
			systemctl disable --now cf-agent cf-agent-fault-clear >/dev/null 2>&1 || true
		fi
		rm -f "$ROOT/etc/systemd/system/cf-agent.service" "$ROOT/etc/systemd/system/cf-agent-fault-clear.service"
		if [ -d "$ROOT/data/clusterforge" ]; then
			# TrueNAS: the boot script, the copy in /data and the run directory.
			if [ -z "$ROOT" ] && command -v midclt >/dev/null 2>&1; then
				for old in $(midclt call initshutdownscript.query '[["command","=","sh /data/clusterforge/boot.sh"]]' | grep -o '"id": *[0-9]*' | grep -o '[0-9]*$'); do
					midclt call initshutdownscript.delete "$old" >/dev/null || true
				done
			fi
			rm -rf "$ROOT/data/clusterforge" "$ROOT/var/lib/clusterforge/bin"
		fi
		if [ -z "$ROOT" ] && command -v systemctl >/dev/null 2>&1; then
			systemctl daemon-reload || true
		fi
	fi
	rm -f "$BIN"
	rm -rf "$ETC"
	echo "done: cf-agent is stopped and removed (binary, services and /etc/clusterforge)."
	echo "What stays on this machine:"
	echo "  - /var/lib/clusterforge: copies of files the agent changed, and its state; remove it when you no longer need them"
	echo "  - changes ClusterForge made: packages, apps and their data, firewall rules, SSH and system settings of the hardening baseline"
	echo "  - the node in ClusterForge: delete it there under Nodes"
}
while [ $# -gt 0 ]; do
	case "$1" in
	--server) SERVER="${2:-}"; shift 2 ;;
	--token) TOKEN="${2:-}"; shift 2 ;;
	--no-enroll) NO_ENROLL=1; shift ;;
	--upgrade) UPGRADE=1; shift ;;
	--allow-http) ALLOW_HTTP=1; shift ;;
	--version) PIN="${2:-}"; shift 2 ;;
	--pubkey) PUBKEY="${2:-}"; shift 2 ;;
	--skip-signature) SKIP_SIG=1; shift ;;
	--fingerprint) FPR="${2:-}"; shift 2 ;;
	--uninstall) UNINSTALL=1; shift ;;
	*) echo "unknown option: $1" >&2; exit 2 ;;
	esac
done
if [ "$UNINSTALL" = 1 ]; then
	if [ -n "$TOKEN" ] || [ $((NO_ENROLL + UPGRADE)) -gt 0 ]; then
		echo "--uninstall cannot be combined with --token, --no-enroll or --upgrade" >&2
		exit 2
	fi
	uninstall_agent
	exit 0
fi
if [ -z "$SERVER" ] || { [ -z "$TOKEN" ] && [ "$NO_ENROLL" = 0 ] && [ "$UPGRADE" = 0 ]; } ||
	[ $((NO_ENROLL + UPGRADE)) -gt 1 ] || { [ -n "$TOKEN" ] && [ $((NO_ENROLL + UPGRADE)) -gt 0 ]; }; then
	echo "usage: agent.sh --server https://clusterforge.example --token cfe_..." >&2
	echo "   or: agent.sh --server https://clusterforge.example --no-enroll" >&2
	echo "   or: agent.sh --server https://clusterforge.example --upgrade" >&2
	echo "   or: agent.sh --uninstall" >&2
	exit 2
fi
# Over http whoever intercepts the traffic can offer their own agent or
# server, and it runs as root; so only when asked for explicitly.
case "$SERVER" in
https://*) ;;
http://*)
	if [ "$ALLOW_HTTP" = 0 ]; then
		echo "--server uses http, which is unsafe; use https://, or add --allow-http in a trusted network" >&2
		exit 2
	fi
	;;
*) echo "--server must start with https://" >&2; exit 2 ;;
esac
PUBKEY_GIVEN=0
[ -n "$PUBKEY" ] && PUBKEY_GIVEN=1
PUBKEY="${PUBKEY:-$CF_PUBKEY_DEFAULT}"
PIN="${PIN:-$CF_PIN_DEFAULT}"
case "$PIN" in
*[!0-9A-Za-z._+-]*) echo "--version contains invalid characters" >&2; exit 2 ;;
esac
FPR="${FPR#sha256//}"
case "$FPR" in
*[!0-9A-Za-z+/=]*) echo "--fingerprint is not a key pin (sha256//...)" >&2; exit 2 ;;
esac
if [ -n "$FPR" ]; then
	case "$SERVER" in
	https://*) ;;
	*) echo "--fingerprint needs an https:// server" >&2; exit 2 ;;
	esac
	if ! command -v curl >/dev/null 2>&1; then
		echo "--fingerprint needs curl" >&2
		exit 2
	fi
fi

fetch() {
	if [ -n "$FPR" ]; then
		# Self-signed: the pinned key replaces the check against the
		# system authorities (-k); curl still refuses any other key.
		curl -fsSL -k --pinnedpubkey "sha256//$FPR" "$1" -o "$2"
	elif command -v curl >/dev/null 2>&1; then
		curl -fsSL "$1" -o "$2"
	else
		wget -qO "$2" "$1"
	fi
}

sha_of() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | cut -d' ' -f1
	else
		sha256 -q "$1"
	fi
}

# sig_verify FILE SIGNATURE KEY checks a minisign signature: with minisign if
# present, otherwise with openssl (3.0 or newer: Ed25519 and BLAKE2b-512).
# 0 = valid, 1 = invalid, 3 = no tool to check with.
sig_verify() {
	# CF_INSTALL_NO_MINISIGN pretends minisign is missing; for the tests only.
	if [ -z "${CF_INSTALL_NO_MINISIGN:-}" ] && command -v minisign >/dev/null 2>&1; then
		minisign -Vq -m "$1" -x "$2" -P "$3" >/dev/null 2>&1 && return 0
		return 1
	fi
	command -v openssl >/dev/null 2>&1 || return 3
	d="$TMP/sig"
	mkdir -p "$d"
	printf '%s\n' "$3" | base64 -d >"$d/pk" 2>/dev/null || return 1
	[ "$(wc -c <"$d/pk" | tr -d ' ')" = 42 ] && [ "$(head -c 2 "$d/pk")" = Ed ] || return 1
	sed -n 2p "$2" | base64 -d >"$d/sig" 2>/dev/null || return 1
	[ "$(wc -c <"$d/sig" | tr -d ' ')" = 74 ] || return 1
	# The same key ID in key and signature.
	tail -c +3 "$d/pk" | head -c 8 >"$d/id.pk"
	tail -c +3 "$d/sig" | head -c 8 >"$d/id.sig"
	cmp -s "$d/id.pk" "$d/id.sig" || return 1
	tail -c 64 "$d/sig" >"$d/sig.raw"
	# The Ed25519 key as DER (SubjectPublicKeyInfo) for openssl.
	{ printf '\060\052\060\005\006\003\053\145\160\003\041\000'; tail -c 32 "$d/pk"; } >"$d/pk.der"
	openssl pkey -pubin -inform DER -in "$d/pk.der" -out "$d/pk.pem" >/dev/null 2>&1 || return 3
	case "$(head -c 2 "$d/sig")" in
	ED) openssl dgst -blake2b512 -binary "$1" >"$d/msg" 2>/dev/null || return 3 ;;
	Ed) cp "$1" "$d/msg" ;;
	*) return 1 ;;
	esac
	if openssl pkeyutl -verify -pubin -inkey "$d/pk.pem" -rawin -in "$d/msg" -sigfile "$d/sig.raw" >"$d/out" 2>&1; then
		return 0
	fi
	# openssl older than 3.0 does not know -rawin: that is not an invalid signature.
	grep -Eqi 'rawin|unknown option|not supported' "$d/out" && return 3
	return 1
}

# download_agent NAME fetches the binary NAME to $TMP/cf-agent and checks
# the sha256 and, if the server signs, the signature and the version. Sets
# VERSION_GOT.
download_agent() {
	name="$1"
	echo "downloading cf-agent (${name#cf-agent-})"
	fetch "$SERVER/downloads/$name" "$TMP/cf-agent"
	fetch "$SERVER/downloads/$name.sha256" "$TMP/cf-agent.sha256"
	EXPECTED="$(cut -d' ' -f1 "$TMP/cf-agent.sha256")"
	ACTUAL="$(sha_of "$TMP/cf-agent")"
	if [ "$EXPECTED" != "$ACTUAL" ]; then
		echo "checksum does not match; download aborted" >&2
		exit 1
	fi
	VERSION_GOT=""
	if [ "$SKIP_SIG" = 1 ]; then
		echo "warning: signature NOT checked (--skip-signature); only the sha256" >&2
		return 0
	fi
	if ! fetch "$SERVER/downloads/cf-agent.manifest" "$TMP/manifest" 2>/dev/null ||
		! fetch "$SERVER/downloads/cf-agent.manifest.minisig" "$TMP/manifest.minisig" 2>/dev/null; then
		if [ "$PUBKEY_GIVEN" = 1 ]; then
			echo "this server offers no signed agent, and --pubkey requires one; aborted" >&2
			exit 1
		fi
		echo "warning: this server offers no signed agent (own build without a key); only the sha256 was checked" >&2
		if [ -n "$PIN" ]; then
			chmod 0755 "$TMP/cf-agent"
			VERSION_GOT="$("$TMP/cf-agent" version 2>/dev/null || true)"
			if [ "$PIN" != "$VERSION_GOT" ]; then
				echo "the server offers version ${VERSION_GOT:-unknown}, not the pinned $PIN; aborted" >&2
				exit 1
			fi
		fi
		return 0
	fi
	if [ -z "$PUBKEY" ]; then
		echo "the server signs its agents, but this script knows no public key; pass --pubkey" >&2
		exit 1
	fi
	rc=0
	sig_verify "$TMP/manifest" "$TMP/manifest.minisig" "$PUBKEY" || rc=$?
	case "$rc" in
	0) ;;
	3)
		echo "cannot check the signature: install minisign or openssl 3 (apt install minisign), or run with --skip-signature" >&2
		exit 1
		;;
	*)
		echo "the agent signature does NOT match key $PUBKEY; aborted" >&2
		exit 1
		;;
	esac
	SIGNED="$(awk -v n="$name" '$1 == "sha256" && $3 == n { print $2 }' "$TMP/manifest")"
	VERSION_GOT="$(awk '$1 == "version" { print $2 }' "$TMP/manifest")"
	if [ -z "$SIGNED" ] || [ "$SIGNED" != "$ACTUAL" ]; then
		echo "binary $name is not (like this) in the signed manifest; aborted" >&2
		exit 1
	fi
	if [ -n "$PIN" ] && [ "$PIN" != "$VERSION_GOT" ]; then
		echo "the server offers version $VERSION_GOT, not the pinned $PIN; aborted" >&2
		exit 1
	fi
	echo "signature valid: cf-agent $VERSION_GOT"
}

# install_freebsd installs cf-agent on FreeBSD, in practice OPNsense: an rc.d
# script under daemon(8), enabled in /etc/rc.conf.d. OPNsense starts every
# rc.d script enabled there at boot (and after "reload all"). The agent then
# creates its own API user in OPNsense.
install_freebsd() {
	if [ "$NO_ENROLL" = 1 ]; then
		echo "--no-enroll is not available on FreeBSD; use --token" >&2
		exit 2
	fi
	case "${CF_INSTALL_ARCH:-$(uname -m)}" in
	amd64 | x86_64) ;;
	*) echo "on FreeBSD only amd64 is supported, not $(uname -m)" >&2; exit 1 ;;
	esac
	if [ "$UPGRADE" = 1 ] && { [ ! -f "$ETC/agent.json" ] || [ ! -x "$BIN" ]; }; then
		echo "this machine has no enrolled cf-agent yet; install it with --token" >&2
		exit 1
	fi
	if [ ! -f "$ROOT/usr/local/opnsense/version/core" ]; then
		echo "warning: this is not OPNsense; cf-agent runs, but without firewall management" >&2
	fi
	SERVER="${SERVER%/}"
	TMP="$(mktemp -d)"
	trap 'rm -rf "$TMP"' EXIT
	download_agent cf-agent-freebsd-amd64
	mkdir -p "$ROOT/usr/local/bin" "$ROOT/usr/local/etc/rc.d" "$ROOT/etc/rc.conf.d"
	OLD="$("$BIN" version 2>/dev/null || echo none)"
	install -m 0755 "$TMP/cf-agent" "$BIN.new"
	mv -f "$BIN.new" "$BIN"
	install -d -m 0700 "$ETC"
	cat >"$ROOT/usr/local/etc/rc.d/cf_agent" <<'RC'
#!/bin/sh
#
# PROVIDE: cf_agent
# REQUIRE: LOGIN NETWORKING
# KEYWORD: shutdown
#
# ClusterForge agent. daemon(8) restarts it when it stops (-r) and sends its
# output to syslog with the tag cf-agent.

. /etc/rc.subr

name=cf_agent
rcvar=cf_agent_enable

load_rc_config $name
: ${cf_agent_enable:="NO"}

pidfile="/var/run/${name}.pid"
procname="/usr/sbin/daemon"
command="/usr/sbin/daemon"
command_args="-r -R 5 -S -T cf-agent -P ${pidfile} /usr/local/bin/cf-agent run"

run_rc_command "$1"
RC
	chmod 0755 "$ROOT/usr/local/etc/rc.d/cf_agent"
	echo 'cf_agent_enable="YES"' >"$ROOT/etc/rc.conf.d/cf_agent"
	if [ "$UPGRADE" = 1 ]; then
		service cf_agent restart
		echo "done: cf-agent updated from $OLD to $("$BIN" version); the enrollment stays"
		exit 0
	fi
	echo "enrolling with $SERVER"
	if [ "$ALLOW_HTTP" = 1 ]; then
		CF_ENROLL_TOKEN="$TOKEN" "$BIN" enroll -server "$SERVER" -allow-http
	else
		CF_ENROLL_TOKEN="$TOKEN" "$BIN" enroll -server "$SERVER" ${FPR:+-fingerprint "$FPR"}
	fi
	service cf_agent restart
	echo "done: cf-agent is running and enrolled with $SERVER"
}

if [ "$(id -u)" != 0 ]; then
	echo "run this script as root, for example with sudo" >&2
	exit 1
fi
# CF_INSTALL_OS pretends the script runs on another system; for the tests
# only.
OS="${CF_INSTALL_OS:-$(uname -s)}"
if [ "$OS" = FreeBSD ]; then
	install_freebsd
	exit 0
fi
if ! command -v systemctl >/dev/null 2>&1; then
	echo "cf-agent needs systemd" >&2
	exit 1
fi
if [ "$NO_ENROLL" = 1 ] && [ -f "$ETC/agent.json" ]; then
	echo "this machine is already enrolled (/etc/clusterforge/agent.json); --no-enroll is for a golden image" >&2
	exit 1
fi
if [ "$UPGRADE" = 1 ] && [ ! -f "$ROOT/data/clusterforge/bin/cf-agent" ] && { [ ! -f "$ETC/agent.json" ] || [ ! -x "$BIN" ]; }; then
	echo "this machine has no enrolled cf-agent yet; install it with --token" >&2
	exit 1
fi
case "$(uname -m)" in
x86_64 | amd64) ARCH=amd64 ;;
aarch64 | arm64) ARCH=arm64 ;;
*) echo "architecture $(uname -m) is not supported" >&2; exit 1 ;;
esac
SERVER="${SERVER%/}"

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
download_agent "cf-agent-linux-$ARCH"

# fault_clear_unit installs the oneshot unit that reverts leftover faults at
# every boot, before the network and the agent.
fault_clear_unit() {
	install -d "$ROOT/etc/systemd/system"
	cat >"$ROOT/etc/systemd/system/cf-agent-fault-clear.service" <<'UNIT'
[Unit]
Description=ClusterForge: revert leftover faults of a disaster drill
Documentation=https://github.com/jbogaert-labs/clusterforge
DefaultDependencies=no
After=local-fs.target
Before=network-pre.target cf-agent.service
Wants=network-pre.target

[Service]
Type=oneshot
ExecStart=/usr/local/bin/cf-agent fault-clear

[Install]
WantedBy=multi-user.target
UNIT
}

# install_truenas installs cf-agent on TrueNAS SCALE. There /usr is
# read-only, /data is noexec and a TrueNAS update starts with a new boot
# environment without our units. Therefore:
# - /data/clusterforge keeps the agent and its enrollment (survives an
#   update, but may not execute anything);
# - boot.sh (started with sh, as a POSTINIT Init/Shutdown script) puts the
#   agent back at every boot in a directory where it may run
#   (/var/lib/clusterforge, otherwise a pool), with the /etc/clusterforge
#   link and the units. If the agent updated itself, the newer one goes back
#   to /data.
install_truenas() {
	HOME_CF="$ROOT/data/clusterforge"
	BIN="$HOME_CF/bin/cf-agent"
	if [ "$UPGRADE" = 1 ] && [ ! -f "$BIN" ]; then
		echo "this TrueNAS has no enrolled cf-agent yet; install it with --token" >&2
		exit 1
	fi
	install -d -m 0755 "$HOME_CF/bin"
	install -d -m 0700 "$HOME_CF/etc"
	# An earlier regular installation: keep its enrollment.
	if [ -f "$ROOT/etc/clusterforge/agent.json" ] && [ ! -L "$ROOT/etc/clusterforge" ] && [ ! -f "$HOME_CF/etc/agent.json" ]; then
		cp -a "$ROOT/etc/clusterforge/." "$HOME_CF/etc/"
	fi
	install -m 0755 "$TMP/cf-agent" "$BIN.new"
	mv -f "$BIN.new" "$BIN"
	cat >"$HOME_CF/boot.sh" <<'BOOT'
#!/bin/sh
# ClusterForge: put the agent back after every TrueNAS boot or update.
# Start with: sh /data/clusterforge/boot.sh (/data is noexec).
set -eu
R="${CF_INSTALL_ROOT:-}"
H="$R/data/clusterforge"
if [ -d "$R/etc/clusterforge" ] && [ ! -L "$R/etc/clusterforge" ]; then
	cp -an "$R/etc/clusterforge/." "$H/etc/" 2>/dev/null || true
	rm -rf "$R/etc/clusterforge"
fi
ln -sfn /data/clusterforge/etc "$R/etc/clusterforge"
# A directory where the agent may run: /var/lib/clusterforge, otherwise a pool.
RUNDIR=""
for d in "$R/var/lib/clusterforge/bin" $(ls -d "$R"/mnt/*/ 2>/dev/null | sed 's|/$|/.clusterforge/bin|'); do
	mkdir -p "$d" 2>/dev/null || continue
	# The agent updated itself: keep that version.
	if [ -f "$d/cf-agent" ] && [ "$d/cf-agent" -nt "$H/bin/cf-agent" ]; then
		cp -f "$d/cf-agent" "$H/bin/cf-agent.new" && mv -f "$H/bin/cf-agent.new" "$H/bin/cf-agent"
	fi
	cp -f "$H/bin/cf-agent" "$d/cf-agent.new" && chmod 0755 "$d/cf-agent.new" && mv -f "$d/cf-agent.new" "$d/cf-agent" || continue
	touch -r "$H/bin/cf-agent" "$d/cf-agent" 2>/dev/null || true
	if [ -n "$R" ] || "$d/cf-agent" version >/dev/null 2>&1; then
		RUNDIR="${d#"$R"}"
		break
	fi
done
if [ -z "$RUNDIR" ]; then
	echo "no directory found where cf-agent may run (/var/lib and the pools are noexec)" >&2
	exit 1
fi
install -d "$R/etc/systemd/system"
cat >"$R/etc/systemd/system/cf-agent.service" <<UNIT
[Unit]
Description=ClusterForge agent
Documentation=https://github.com/jbogaert-labs/clusterforge
After=network-online.target middlewared.service
Wants=network-online.target

[Service]
ExecStart=$RUNDIR/cf-agent run
Restart=always
RestartSec=5
User=root

[Install]
WantedBy=multi-user.target
UNIT
cat >"$R/etc/systemd/system/cf-agent-fault-clear.service" <<UNIT
[Unit]
Description=ClusterForge: revert leftover faults of a disaster drill
DefaultDependencies=no
After=local-fs.target
Before=network-pre.target cf-agent.service

[Service]
Type=oneshot
ExecStart=$RUNDIR/cf-agent fault-clear
UNIT
echo "$RUNDIR/cf-agent" >"$H/run-path"
if [ -z "$R" ]; then
	systemctl daemon-reload
	if [ -f /data/clusterforge/etc/agent.json ] || [ -f /data/clusterforge/etc/enroll.json ]; then
		systemctl enable cf-agent >/dev/null 2>&1 || true
		systemctl restart cf-agent
	fi
fi
BOOT
	chmod 0755 "$HOME_CF/boot.sh"
	CF_INSTALL_ROOT="$ROOT" sh "$HOME_CF/boot.sh"
	RUN="$ROOT$(cat "$HOME_CF/run-path")"
	# Register the boot script in TrueNAS once (it stays in the config db).
	# An older installation called boot.sh directly: that becomes sh.
	if [ -z "$ROOT" ] && command -v midclt >/dev/null 2>&1; then
		for old in $(midclt call initshutdownscript.query '[["command","=","/data/clusterforge/boot.sh"]]' | grep -o '"id": *[0-9]*' | grep -o '[0-9]*$'); do
			midclt call initshutdownscript.delete "$old" >/dev/null || true
		done
		if ! midclt call initshutdownscript.query '[["command","=","sh /data/clusterforge/boot.sh"]]' | grep -q boot.sh; then
			midclt call initshutdownscript.create '{"type":"COMMAND","command":"sh /data/clusterforge/boot.sh","when":"POSTINIT","enabled":true,"timeout":60,"comment":"ClusterForge agent"}' >/dev/null
		fi
	fi
	if [ "$UPGRADE" = 1 ] || [ -z "$TOKEN" ]; then
		[ -z "$ROOT" ] && systemctl restart cf-agent
		echo "done: cf-agent updated to $("$RUN" version); the enrollment stays"
		return 0
	fi
	echo "enrolling with $SERVER"
	if [ "$ALLOW_HTTP" = 1 ]; then
		CF_ENROLL_TOKEN="$TOKEN" "$RUN" enroll -server "$SERVER" -allow-http
	else
		CF_ENROLL_TOKEN="$TOKEN" "$RUN" enroll -server "$SERVER" ${FPR:+-fingerprint "$FPR"}
	fi
	if [ -z "$ROOT" ]; then
		systemctl enable cf-agent >/dev/null 2>&1 || true
		systemctl restart cf-agent
	fi
	echo "done: cf-agent runs on TrueNAS and starts by itself after a reboot or update"
}

# TrueNAS SCALE is recognised by midclt and the config db
# (CF_INSTALL_TRUENAS for the tests only).
if [ "${CF_INSTALL_TRUENAS:-}" = 1 ] || { [ -z "$ROOT" ] && [ -x /usr/bin/midclt ] && [ -f /data/freenas-v1.db ]; }; then
	if [ "$NO_ENROLL" = 1 ]; then
		echo "--no-enroll is not available on TrueNAS; use --token" >&2
		exit 2
	fi
	install_truenas
	exit 0
fi

if [ "$UPGRADE" = 1 ]; then
	OLD="$("$BIN" version 2>/dev/null || echo unknown)"
	# Put it next to the old one first and then replace it at once, so there
	# is never a half-written binary.
	install -m 0755 "$TMP/cf-agent" "$BIN.new"
	mv -f "$BIN.new" "$BIN"
	fault_clear_unit
	systemctl daemon-reload
	systemctl enable cf-agent-fault-clear >/dev/null 2>&1
	systemctl restart cf-agent
	echo "done: cf-agent updated from $OLD to $("$BIN" version); the enrollment stays"
	exit 0
fi

install -D -m 0755 "$TMP/cf-agent" "$BIN"
install -d -m 0700 "$ETC"

install -d "$ROOT/etc/systemd/system"
cat >"$ROOT/etc/systemd/system/cf-agent.service" <<'UNIT'
[Unit]
Description=ClusterForge agent
Documentation=https://github.com/jbogaert-labs/clusterforge
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=/usr/local/bin/cf-agent run
Restart=always
RestartSec=5
# The agent later runs management actions (restarts, services), so root.
User=root

[Install]
WantedBy=multi-user.target
UNIT

fault_clear_unit
systemctl daemon-reload
systemctl enable cf-agent-fault-clear >/dev/null 2>&1
if [ "$NO_ENROLL" = 1 ]; then
	systemctl enable cf-agent >/dev/null 2>&1
	echo "done: cf-agent is installed but not enrolled; it waits for /etc/clusterforge/enroll.json"
	exit 0
fi

echo "enrolling with $SERVER"
# The token goes through the environment, not as an argument: that shows in ps.
if [ "$ALLOW_HTTP" = 1 ]; then
	CF_ENROLL_TOKEN="$TOKEN" "$BIN" enroll -server "$SERVER" -allow-http
else
	CF_ENROLL_TOKEN="$TOKEN" "$BIN" enroll -server "$SERVER" ${FPR:+-fingerprint "$FPR"}
fi

systemctl enable cf-agent >/dev/null 2>&1
systemctl restart cf-agent
echo "done: cf-agent is running and enrolled with $SERVER"
