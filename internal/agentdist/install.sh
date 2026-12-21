#!/bin/sh
# Installeert cf-agent als systemd-service (op OPNsense/FreeBSD als
# rc.d-service) en meldt hem aan bij ClusterForge.
#
#   curl -fsSL https://clusterforge.example/install/agent.sh \
#     | sudo sh -s -- --server https://clusterforge.example --token cfe_...
#
# Opnieuw draaien met een nieuw token werkt de agent bij en meldt hem opnieuw aan.
#
# Met --no-enroll in plaats van --token wordt de agent alleen geïnstalleerd,
# voor een eigen golden image: de agent meldt zich dan aan zodra ClusterForge
# /etc/clusterforge/enroll.json in de nieuwe VM zet.
#
# Met --upgrade in plaats van --token wordt een aangemelde agent bijgewerkt
# naar de versie van de server: nieuwe binary na een checksumcontrole, de
# aanmelding in /etc/clusterforge/agent.json blijft, en de service herstart.
#
# De server moet https zijn. Met --allow-http mag http, alleen in een
# vertrouwd netwerk: wie het verkeer kan onderscheppen, kan anders root-
# commando's naar deze machine sturen.
#
# Ondertekend (14/12): de server biedt naast de binaries cf-agent.manifest
# aan, met versie, protocol en sha256 per binary, en een minisign-
# handtekening daarover. Het script controleert die handtekening met de
# publieke sleutel (minisign als dat er is, anders openssl 3), en of de
# binary klopt met het manifest én met zijn .sha256. Opties:
#   --version V      installeer exact versie V, anders stoppen (standaard de
#                    versie die deze server aanbiedt)
#   --pubkey RW...   eis een handtekening met deze sleutel (standaard de
#                    sleutel van deze server; zet hem zelf vast vanuit de
#                    release-notes als je de server niet vertrouwt)
#   --skip-signature alleen de sha256 controleren (niet aangeraden)
# Biedt de server geen ondertekende agents aan (eigen build zonder sleutel),
# dan meldt het script dat en controleert het alleen de sha256, tenzij
# --pubkey gegeven is: dan stopt het.
#
# --fingerprint sha256//PIN: the server is ClusterForge's own HTTPS listener
# with a self-signed certificate. The script and the agent then trust only
# the server key with this pin (the server shows it in its log and under
# Settings -> Agent address). Needs curl.
#
# Beide plaatsen cf-agent-fault-clear.service: die draait bij het opstarten
# de storingen van een rampoefening terug die nog in de state staan, ook als
# de agent zelf niet start.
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
# Deze twee regels vult de server in bij het serveren (agentdist.InstallScript).
CF_PUBKEY_DEFAULT=""
CF_PIN_DEFAULT=""
# CF_INSTALL_ROOT zet alles onder een andere map; alleen voor de tests.
ROOT="${CF_INSTALL_ROOT:-}"
BIN="$ROOT/usr/local/bin/cf-agent"
ETC="$ROOT/etc/clusterforge"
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
	*) echo "onbekende optie: $1" >&2; exit 2 ;;
	esac
done
if [ -z "$SERVER" ] || { [ -z "$TOKEN" ] && [ "$NO_ENROLL" = 0 ] && [ "$UPGRADE" = 0 ]; } ||
	[ $((NO_ENROLL + UPGRADE)) -gt 1 ] || { [ -n "$TOKEN" ] && [ $((NO_ENROLL + UPGRADE)) -gt 0 ]; }; then
	echo "gebruik: agent.sh --server https://clusterforge.example --token cfe_..." >&2
	echo "     of: agent.sh --server https://clusterforge.example --no-enroll" >&2
	echo "     of: agent.sh --server https://clusterforge.example --upgrade" >&2
	exit 2
fi
# Over http kan wie het verkeer onderschept een eigen agent of server
# aanbieden, en die draait als root; daarom alleen op uitdrukkelijke vraag.
case "$SERVER" in
https://*) ;;
http://*)
	if [ "$ALLOW_HTTP" = 0 ]; then
		echo "--server gebruikt http: dat is onveilig; gebruik https://, of voeg --allow-http toe in een vertrouwd netwerk" >&2
		exit 2
	fi
	;;
*) echo "--server moet beginnen met https://" >&2; exit 2 ;;
esac
PUBKEY_GIVEN=0
[ -n "$PUBKEY" ] && PUBKEY_GIVEN=1
PUBKEY="${PUBKEY:-$CF_PUBKEY_DEFAULT}"
PIN="${PIN:-$CF_PIN_DEFAULT}"
case "$PIN" in
*[!0-9A-Za-z._+-]*) echo "--version bevat ongeldige tekens" >&2; exit 2 ;;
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

# sig_verify BESTAND HANDTEKENING SLEUTEL controleert een minisign-
# handtekening: met minisign als dat er is, anders met openssl (3.0 of
# nieuwer: Ed25519 en BLAKE2b-512). 0 = geldig, 1 = ongeldig, 3 = geen
# gereedschap om te controleren.
sig_verify() {
	# CF_INSTALL_NO_MINISIGN doet alsof minisign ontbreekt; alleen voor de tests.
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
	# Dezelfde sleutel-ID in sleutel en handtekening.
	tail -c +3 "$d/pk" | head -c 8 >"$d/id.pk"
	tail -c +3 "$d/sig" | head -c 8 >"$d/id.sig"
	cmp -s "$d/id.pk" "$d/id.sig" || return 1
	tail -c 64 "$d/sig" >"$d/sig.raw"
	# Ed25519-sleutel als DER (SubjectPublicKeyInfo) voor openssl.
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
	# openssl ouder dan 3.0 kent -rawin niet: dat is geen ongeldige handtekening.
	grep -Eqi 'rawin|unknown option|not supported' "$d/out" && return 3
	return 1
}

# download_agent NAAM haalt de binary NAAM naar $TMP/cf-agent en
# controleert de sha256 en, als de server ondertekent, de handtekening en
# de versie. Zet VERSION_GOT.
download_agent() {
	name="$1"
	echo "cf-agent downloaden (${name#cf-agent-})"
	fetch "$SERVER/downloads/$name" "$TMP/cf-agent"
	fetch "$SERVER/downloads/$name.sha256" "$TMP/cf-agent.sha256"
	EXPECTED="$(cut -d' ' -f1 "$TMP/cf-agent.sha256")"
	ACTUAL="$(sha_of "$TMP/cf-agent")"
	if [ "$EXPECTED" != "$ACTUAL" ]; then
		echo "checksum klopt niet; download afgebroken" >&2
		exit 1
	fi
	VERSION_GOT=""
	if [ "$SKIP_SIG" = 1 ]; then
		echo "let op: handtekening NIET gecontroleerd (--skip-signature); alleen de sha256" >&2
		return 0
	fi
	if ! fetch "$SERVER/downloads/cf-agent.manifest" "$TMP/manifest" 2>/dev/null ||
		! fetch "$SERVER/downloads/cf-agent.manifest.minisig" "$TMP/manifest.minisig" 2>/dev/null; then
		if [ "$PUBKEY_GIVEN" = 1 ]; then
			echo "deze server biedt geen ondertekende agent aan, en --pubkey eist er een; afgebroken" >&2
			exit 1
		fi
		echo "let op: deze server biedt geen ondertekende agent aan (eigen build zonder sleutel); alleen de sha256 is gecontroleerd" >&2
		if [ -n "$PIN" ]; then
			chmod 0755 "$TMP/cf-agent"
			VERSION_GOT="$("$TMP/cf-agent" version 2>/dev/null || true)"
			if [ "$PIN" != "$VERSION_GOT" ]; then
				echo "de server biedt versie ${VERSION_GOT:-onbekend} aan, niet de vastgezette $PIN; afgebroken" >&2
				exit 1
			fi
		fi
		return 0
	fi
	if [ -z "$PUBKEY" ]; then
		echo "de server ondertekent zijn agents, maar dit script kent geen publieke sleutel; geef --pubkey" >&2
		exit 1
	fi
	rc=0
	sig_verify "$TMP/manifest" "$TMP/manifest.minisig" "$PUBKEY" || rc=$?
	case "$rc" in
	0) ;;
	3)
		echo "kan de handtekening niet controleren: installeer minisign of openssl 3 (apt install minisign), of draai met --skip-signature" >&2
		exit 1
		;;
	*)
		echo "handtekening van de agent klopt NIET met sleutel $PUBKEY; afgebroken" >&2
		exit 1
		;;
	esac
	SIGNED="$(awk -v n="$name" '$1 == "sha256" && $3 == n { print $2 }' "$TMP/manifest")"
	VERSION_GOT="$(awk '$1 == "version" { print $2 }' "$TMP/manifest")"
	if [ -z "$SIGNED" ] || [ "$SIGNED" != "$ACTUAL" ]; then
		echo "binary $name staat niet (zo) in het ondertekende manifest; afgebroken" >&2
		exit 1
	fi
	if [ -n "$PIN" ] && [ "$PIN" != "$VERSION_GOT" ]; then
		echo "de server biedt versie $VERSION_GOT aan, niet de vastgezette $PIN; afgebroken" >&2
		exit 1
	fi
	echo "handtekening klopt: cf-agent $VERSION_GOT"
}

# install_freebsd installeert cf-agent op FreeBSD, in de praktijk OPNsense
# (fase 34): een rc.d-script onder daemon(8), aangezet in /etc/rc.conf.d.
# OPNsense start bij het opstarten (en na "reload all") elk rc.d-script dat
# daar aan staat. De agent maakt daarna zelf een API-gebruiker in OPNsense.
install_freebsd() {
	if [ "$NO_ENROLL" = 1 ]; then
		echo "--no-enroll is er niet op FreeBSD; gebruik --token" >&2
		exit 2
	fi
	case "${CF_INSTALL_ARCH:-$(uname -m)}" in
	amd64 | x86_64) ;;
	*) echo "op FreeBSD wordt alleen amd64 ondersteund, niet $(uname -m)" >&2; exit 1 ;;
	esac
	if [ "$UPGRADE" = 1 ] && { [ ! -f "$ETC/agent.json" ] || [ ! -x "$BIN" ]; }; then
		echo "deze machine heeft nog geen aangemelde cf-agent; installeer hem met --token" >&2
		exit 1
	fi
	if [ ! -f "$ROOT/usr/local/opnsense/version/core" ]; then
		echo "let op: dit is geen OPNsense; cf-agent draait, maar zonder firewallbeheer" >&2
	fi
	SERVER="${SERVER%/}"
	TMP="$(mktemp -d)"
	trap 'rm -rf "$TMP"' EXIT
	download_agent cf-agent-freebsd-amd64
	mkdir -p "$ROOT/usr/local/bin" "$ROOT/usr/local/etc/rc.d" "$ROOT/etc/rc.conf.d"
	OLD="$("$BIN" version 2>/dev/null || echo geen)"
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
# ClusterForge-agent. daemon(8) start hem opnieuw als hij stopt (-r) en
# stuurt zijn uitvoer naar syslog met de tag cf-agent.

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
		echo "klaar: cf-agent bijgewerkt van $OLD naar $("$BIN" version); de aanmelding is gebleven"
		exit 0
	fi
	echo "aanmelden bij $SERVER"
	if [ "$ALLOW_HTTP" = 1 ]; then
		CF_ENROLL_TOKEN="$TOKEN" "$BIN" enroll -server "$SERVER" -allow-http
	else
		CF_ENROLL_TOKEN="$TOKEN" "$BIN" enroll -server "$SERVER" ${FPR:+-fingerprint "$FPR"}
	fi
	service cf_agent restart
	echo "klaar: cf-agent draait en is aangemeld bij $SERVER"
}

if [ "$(id -u)" != 0 ]; then
	echo "draai dit script als root, bijvoorbeeld met sudo" >&2
	exit 1
fi
# CF_INSTALL_OS doet alsof het script op een ander systeem draait; alleen
# voor de tests.
OS="${CF_INSTALL_OS:-$(uname -s)}"
if [ "$OS" = FreeBSD ]; then
	install_freebsd
	exit 0
fi
if ! command -v systemctl >/dev/null 2>&1; then
	echo "systemd is nodig voor cf-agent" >&2
	exit 1
fi
if [ "$NO_ENROLL" = 1 ] && [ -f "$ETC/agent.json" ]; then
	echo "deze machine is al aangemeld (/etc/clusterforge/agent.json); --no-enroll is voor een golden image" >&2
	exit 1
fi
if [ "$UPGRADE" = 1 ] && [ ! -f "$ROOT/data/clusterforge/bin/cf-agent" ] && { [ ! -f "$ETC/agent.json" ] || [ ! -x "$BIN" ]; }; then
	echo "deze machine heeft nog geen aangemelde cf-agent; installeer hem met --token" >&2
	exit 1
fi
case "$(uname -m)" in
x86_64 | amd64) ARCH=amd64 ;;
aarch64 | arm64) ARCH=arm64 ;;
*) echo "architectuur $(uname -m) wordt niet ondersteund" >&2; exit 1 ;;
esac
SERVER="${SERVER%/}"

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
download_agent "cf-agent-linux-$ARCH"

# fault_clear_unit plaatst de oneshot-unit die bij elke start achtergebleven
# storingen terugdraait, voor het netwerk en de agent.
fault_clear_unit() {
	install -d "$ROOT/etc/systemd/system"
	cat >"$ROOT/etc/systemd/system/cf-agent-fault-clear.service" <<'UNIT'
[Unit]
Description=ClusterForge: achtergebleven storingen van een rampoefening terugdraaien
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

# install_truenas installeert cf-agent op TrueNAS SCALE (fase 37). /usr is
# daar alleen-lezen, /data is noexec en een update van TrueNAS begint met
# een nieuwe boot-omgeving zonder onze units. Daarom:
# - /data/clusterforge bewaart de agent en zijn aanmelding (blijft bij een
#   update, maar mag niets uitvoeren);
# - boot.sh (gestart met sh, als Init/Shutdown-script POSTINIT) zet bij elke
#   start de agent in een map waar hij wel mag draaien (/var/lib/clusterforge,
#   anders een pool), de koppeling /etc/clusterforge en de units terug.
#   Werkte de agent zichzelf bij, dan gaat de nieuwere terug naar /data.
install_truenas() {
	HOME_CF="$ROOT/data/clusterforge"
	BIN="$HOME_CF/bin/cf-agent"
	if [ "$UPGRADE" = 1 ] && [ ! -f "$BIN" ]; then
		echo "deze TrueNAS heeft nog geen aangemelde cf-agent; installeer hem met --token" >&2
		exit 1
	fi
	install -d -m 0755 "$HOME_CF/bin"
	install -d -m 0700 "$HOME_CF/etc"
	# Een eerdere gewone installatie: de aanmelding meenemen.
	if [ -f "$ROOT/etc/clusterforge/agent.json" ] && [ ! -L "$ROOT/etc/clusterforge" ] && [ ! -f "$HOME_CF/etc/agent.json" ]; then
		cp -a "$ROOT/etc/clusterforge/." "$HOME_CF/etc/"
	fi
	install -m 0755 "$TMP/cf-agent" "$BIN.new"
	mv -f "$BIN.new" "$BIN"
	cat >"$HOME_CF/boot.sh" <<'BOOT'
#!/bin/sh
# ClusterForge: na elke start of update van TrueNAS de agent terugzetten.
# Start met: sh /data/clusterforge/boot.sh (/data is noexec).
set -eu
R="${CF_INSTALL_ROOT:-}"
H="$R/data/clusterforge"
if [ -d "$R/etc/clusterforge" ] && [ ! -L "$R/etc/clusterforge" ]; then
	cp -an "$R/etc/clusterforge/." "$H/etc/" 2>/dev/null || true
	rm -rf "$R/etc/clusterforge"
fi
ln -sfn /data/clusterforge/etc "$R/etc/clusterforge"
# Een map waar de agent mag draaien: /var/lib/clusterforge, anders een pool.
RUNDIR=""
for d in "$R/var/lib/clusterforge/bin" $(ls -d "$R"/mnt/*/ 2>/dev/null | sed 's|/$|/.clusterforge/bin|'); do
	mkdir -p "$d" 2>/dev/null || continue
	# De agent werkte zichzelf bij: die versie bewaren.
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
	echo "geen map gevonden waar cf-agent mag draaien (/var/lib en de pools zijn noexec)" >&2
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
Description=ClusterForge: achtergebleven storingen van een rampoefening terugdraaien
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
	# Het opstartscript eenmalig in TrueNAS zetten (blijft in de config-db).
	# Een oudere installatie riep boot.sh rechtstreeks aan: die wordt sh.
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
		echo "klaar: cf-agent bijgewerkt naar $("$RUN" version); de aanmelding is gebleven"
		return 0
	fi
	echo "aanmelden bij $SERVER"
	if [ "$ALLOW_HTTP" = 1 ]; then
		CF_ENROLL_TOKEN="$TOKEN" "$RUN" enroll -server "$SERVER" -allow-http
	else
		CF_ENROLL_TOKEN="$TOKEN" "$RUN" enroll -server "$SERVER" ${FPR:+-fingerprint "$FPR"}
	fi
	if [ -z "$ROOT" ]; then
		systemctl enable cf-agent >/dev/null 2>&1 || true
		systemctl restart cf-agent
	fi
	echo "klaar: cf-agent draait op TrueNAS en start vanzelf na een herstart of update"
}

# TrueNAS SCALE herken je aan midclt en de config-db (CF_INSTALL_TRUENAS
# alleen voor de tests).
if [ "${CF_INSTALL_TRUENAS:-}" = 1 ] || { [ -z "$ROOT" ] && [ -x /usr/bin/midclt ] && [ -f /data/freenas-v1.db ]; }; then
	if [ "$NO_ENROLL" = 1 ]; then
		echo "--no-enroll is er niet op TrueNAS; gebruik --token" >&2
		exit 2
	fi
	install_truenas
	exit 0
fi

if [ "$UPGRADE" = 1 ]; then
	OLD="$("$BIN" version 2>/dev/null || echo onbekend)"
	# Eerst naast de oude zetten en dan in één keer vervangen, zodat er nooit
	# een halve binary staat.
	install -m 0755 "$TMP/cf-agent" "$BIN.new"
	mv -f "$BIN.new" "$BIN"
	fault_clear_unit
	systemctl daemon-reload
	systemctl enable cf-agent-fault-clear >/dev/null 2>&1
	systemctl restart cf-agent
	echo "klaar: cf-agent bijgewerkt van $OLD naar $("$BIN" version); de aanmelding is gebleven"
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
# De agent voert later beheeracties uit (herstarten, services), dus root.
User=root

[Install]
WantedBy=multi-user.target
UNIT

fault_clear_unit
systemctl daemon-reload
systemctl enable cf-agent-fault-clear >/dev/null 2>&1
if [ "$NO_ENROLL" = 1 ]; then
	systemctl enable cf-agent >/dev/null 2>&1
	echo "klaar: cf-agent is geïnstalleerd maar niet aangemeld; hij wacht op /etc/clusterforge/enroll.json"
	exit 0
fi

echo "aanmelden bij $SERVER"
# Het token via de omgeving, niet als argument: dat staat in ps.
if [ "$ALLOW_HTTP" = 1 ]; then
	CF_ENROLL_TOKEN="$TOKEN" "$BIN" enroll -server "$SERVER" -allow-http
else
	CF_ENROLL_TOKEN="$TOKEN" "$BIN" enroll -server "$SERVER" ${FPR:+-fingerprint "$FPR"}
fi

systemctl enable cf-agent >/dev/null 2>&1
systemctl restart cf-agent
echo "klaar: cf-agent draait en is aangemeld bij $SERVER"
