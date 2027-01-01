package zabbixagent

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
)

// Config is wat er op één node moet staan.
type Config struct {
	Hostname     string
	Server       string
	ServerActive string
	Version      string
	HostMetadata string
	PSKIdentity  string
	// PSKHash is de vingerafdruk van de sleutel: zo verandert de hash als
	// de sleutel verandert, zonder dat die ontsleuteld hoeft te worden.
	PSKHash string
}

var (
	serverRe   = regexp.MustCompile(`^[A-Za-z0-9.:;,_\-\[\]]+$`)
	versionRe  = regexp.MustCompile(`^[0-9]{1,2}\.[0-9]$`)
	metadataRe = regexp.MustCompile(`^[A-Za-z0-9 ._:,=/@+-]{0,255}$`)
	hostnameRe = regexp.MustCompile(`^[A-Za-z0-9._ -]{1,128}$`)
	identityRe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
)

// Identity is de PSK-identiteit van een node: cf- en de hostnaam.
func Identity(hostname string) string {
	s := identityRe.ReplaceAllString(hostname, "-")
	if len(s) > 120 {
		s = s[:120]
	}
	return "cf-" + s
}

// AgentConf is zabbix_agent2.conf.
func AgentConf(c Config) string {
	return fmt.Sprintf(`# Beheerd door ClusterForge (Zabbix-agents): wijzigingen hier worden overschreven.
# Eigen instellingen horen in /etc/zabbix/zabbix_agent2.d/*.conf.
PidFile=/run/zabbix/zabbix_agent2.pid
LogFile=/var/log/zabbix/zabbix_agent2.log
LogFileSize=0

Server=%s
ServerActive=%s
Hostname=%s
HostMetadata=%s

TLSConnect=psk
TLSAccept=psk
TLSPSKIdentity=%s
TLSPSKFile=/etc/zabbix/zabbix_agent2.psk

PluginSocket=/run/zabbix/agent.plugin.sock
ControlSocket=/run/zabbix/agent.sock

Include=/etc/zabbix/zabbix_agent2.d/plugins.d/*.conf
Include=/etc/zabbix/zabbix_agent2.d/*.conf
`, c.Server, c.ServerActive, c.Hostname, c.HostMetadata, c.PSKIdentity)
}

// Hash zegt of een node opnieuw toegepast moet worden.
func (c Config) Hash() string {
	sum := sha256.Sum256([]byte(scriptVersion + "\x00" + c.Version + "\x00" + c.PSKHash + "\x00" + AgentConf(c)))
	return hex.EncodeToString(sum[:])[:16]
}

// Validate controleert wat in het script komt.
func (c Config) Validate() error {
	switch {
	case !serverRe.MatchString(c.Server):
		return fmt.Errorf("bij Server: alleen adressen en namen gescheiden door komma's")
	case !serverRe.MatchString(c.ServerActive):
		return fmt.Errorf("bij ServerActive: alleen adressen en namen (met :poort) gescheiden door komma's of ;")
	case !versionRe.MatchString(c.Version):
		return fmt.Errorf("versie zoals 8.0")
	case !metadataRe.MatchString(c.HostMetadata):
		return fmt.Errorf("bij HostMetadata: letters, cijfers, spaties en . _ : , = / @ + -")
	case !hostnameRe.MatchString(c.Hostname):
		return fmt.Errorf("hostnaam %q past niet in een Zabbix-config", c.Hostname)
	}
	return nil
}

// scriptVersion verandert als het script iets anders gaat doen, zodat elke
// node het opnieuw krijgt.
const scriptVersion = "3"

// Script installeert zabbix-agent2 uit de repository van Zabbix, schrijft
// de config en de PSK, zet de Docker-plugin aan waar Docker draait en
// herstart de agent. De sleutel staat in het script; het script haalt
// zichzelf daarom weg en toont hem nooit.
func Script(c Config, psk string) string {
	var b strings.Builder
	fmt.Fprintf(&b, `#!/bin/bash
set -euo pipefail
trap 'rm -f "$0"' EXIT
export DEBIAN_FRONTEND=noninteractive
ZBX_VERSION=%s
APT_OPTS=(-y -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold -o DPkg::Lock::Timeout=600)

# os-release in een subshell: het zet zelf VERSION en andere namen.
ID=$(. /etc/os-release && echo "${ID:-}")
ID_LIKE=$(. /etc/os-release && echo "${ID_LIKE:-}")
VERSION_ID=$(. /etc/os-release && echo "${VERSION_ID:-}")
UBUNTU_CODENAME=$(. /etc/os-release && echo "${UBUNTU_CODENAME:-}")
# Een afgeleide (test 19/12: Kali met ID_LIKE=debian, PikaOS met
# ID_LIKE=ubuntu) krijgt de repository van Debian of Ubuntu waarop hij
# gebouwd is.
case "$ID" in
  debian|ubuntu) ;;
  *)
    case " $ID_LIKE " in
      *" ubuntu "*)
        # De Ubuntu-versie uit UBUNTU_CODENAME; een tussenversie krijgt
        # de LTS ervoor (Zabbix bouwt vooral voor LTS).
        case "$UBUNTU_CODENAME" in
          jammy|kinetic|lunar|mantic) VERSION_ID=22.04 ;;
          resolute) VERSION_ID=26.04 ;;
          *) VERSION_ID=24.04 ;;
        esac
        echo "$ID is gebaseerd op Ubuntu (${UBUNTU_CODENAME:-onbekend}): repository van Ubuntu $VERSION_ID"
        ID=ubuntu ;;
      *" debian "*)
        # De Debian-versie uit /etc/debian_version; rolling (kali-rolling,
        # trixie/sid) krijgt de nieuwste stabiele.
        v=$(cut -d. -f1 /etc/debian_version 2>/dev/null || true)
        case "$v" in
          '' | *[!0-9]*) v=13 ;;
        esac
        VERSION_ID=$v
        echo "$ID is gebaseerd op Debian: repository van Debian $VERSION_ID"
        ID=debian ;;
      *) echo "zabbix-agent2 via ClusterForge kan alleen op Debian, Ubuntu of een afgeleide daarvan (dit is ${ID:-onbekend}, ID_LIKE ${ID_LIKE:-leeg})"; exit 1 ;;
    esac ;;
esac

if ! grep -rqs "zabbix/${ZBX_VERSION}/" /etc/apt/sources.list.d/; then
  deb="zabbix-release_latest_${ZBX_VERSION}+${ID}${VERSION_ID}_all.deb"
  url="https://repo.zabbix.com/zabbix/${ZBX_VERSION}/release/${ID}/pool/main/z/zabbix-release/${deb}"
  echo "Repository van Zabbix ${ZBX_VERSION} toevoegen ($deb)"
  tmp=$(mktemp -d)
  if command -v curl >/dev/null; then curl -fsSL -o "$tmp/$deb" "$url"; else wget -q -O "$tmp/$deb" "$url"; fi
  dpkg -i "$tmp/$deb"
  rm -rf "$tmp"
  apt-get update -q
  apt-get install "${APT_OPTS[@]}" zabbix-agent2
elif ! dpkg-query -W -f='${Status}' zabbix-agent2 2>/dev/null | grep -q "install ok installed"; then
  apt-get update -q
  apt-get install "${APT_OPTS[@]}" zabbix-agent2
fi
echo "zabbix-agent2 $(dpkg-query -W -f='${Version}' zabbix-agent2)"

# De oude agent (zabbix-agent) luistert ook op 10050.
if systemctl list-unit-files zabbix-agent.service >/dev/null 2>&1 && systemctl is-enabled --quiet zabbix-agent 2>/dev/null; then
  echo "zabbix-agent (de oude agent) uitzetten: zabbix-agent2 neemt het over"
  systemctl disable --now zabbix-agent
fi

install -d -m 0755 /etc/zabbix/zabbix_agent2.d/plugins.d
umask 077
cat > /etc/zabbix/zabbix_agent2.psk.new <<'CFPSK'
%s
CFPSK
chown zabbix:zabbix /etc/zabbix/zabbix_agent2.psk.new
chmod 0600 /etc/zabbix/zabbix_agent2.psk.new
mv -f /etc/zabbix/zabbix_agent2.psk.new /etc/zabbix/zabbix_agent2.psk
umask 022
cat > /etc/zabbix/zabbix_agent2.conf.new <<'CFCONF'
%sCFCONF
if [ -f /etc/zabbix/zabbix_agent2.conf ] && ! grep -q "Beheerd door ClusterForge" /etc/zabbix/zabbix_agent2.conf; then
  cp -a /etc/zabbix/zabbix_agent2.conf /etc/zabbix/zabbix_agent2.conf.voor-clusterforge
  echo "De vorige config staat in /etc/zabbix/zabbix_agent2.conf.voor-clusterforge"
fi
mv -f /etc/zabbix/zabbix_agent2.conf.new /etc/zabbix/zabbix_agent2.conf
chmod 0644 /etc/zabbix/zabbix_agent2.conf

if [ -S /var/run/docker.sock ] && getent group docker >/dev/null; then
  echo "Docker draait: Docker-plugin aan en zabbix in de groep docker"
  echo "Plugins.Docker.Endpoint=unix:///var/run/docker.sock" > /etc/zabbix/zabbix_agent2.d/plugins.d/docker.conf
  usermod -aG docker zabbix
fi

systemctl enable --quiet zabbix-agent2
systemctl restart zabbix-agent2
for i in 1 2 3 4 5; do
  sleep 1
  systemctl is-active --quiet zabbix-agent2 && break
done
if ! systemctl is-active --quiet zabbix-agent2; then
  journalctl -u zabbix-agent2 -n 20 --no-pager || true
  echo "zabbix-agent2 start niet"
  exit 1
fi
echo "zabbix-agent2 draait met PSK-identiteit %s"
`, c.Version, psk, AgentConf(c), c.PSKIdentity)
	return b.String()
}

// RemoveScript takes the Zabbix agent off a node: the collectors and
// scripts of the Zabbix templates per application (cf-zbx-*), zabbix-agent2
// and the old zabbix-agent with their plugins, the package source and its
// key, /etc/zabbix and the zabbix user with its docker group membership.
// On a node that also runs a Zabbix server, proxy or web frontend only the
// agent goes: the package source, the user and the configuration of the
// server stay. The script can run again: what is gone already is skipped.
func RemoveScript() string {
	return `#!/bin/bash
set -uo pipefail
export DEBIAN_FRONTEND=noninteractive
APT_OPTS=(-y -o DPkg::Lock::Timeout=600)
fail=0

# 1. Collectors and scripts of the Zabbix templates per application, also
# the units of a manual installation from before ClusterForge.
units=$(ls /etc/systemd/system/ 2>/dev/null | grep -E '^(cf-zbx-.*|clusterforge-zbx|aiverslag-zbx|[a-z0-9-]+-zbx)\.(timer|service)$' || true)
# What applying a template put aside: an old unit, or a half-written one.
for f in /etc/systemd/system/*-zbx*.voor-clusterforge /etc/systemd/system/cf-zbx-*.cf-nieuw; do
  if [ -e "$f" ]; then rm -f "$f"; echo "bestand weg: $f"; fi
done
for u in $(printf '%s\n' $units | sort -r); do
  systemctl disable --now "$u" >/dev/null 2>&1 || true
  rm -f "/etc/systemd/system/$u"
  echo "unit weg: $u"
done
if [ -n "$units" ]; then
  systemctl daemon-reload
  systemctl reset-failed >/dev/null 2>&1 || true
fi
for d in /etc/zabbix/scripts /etc/zabbix/cf-zbx /var/lib/clusterforge-zbx; do
  if [ -e "$d" ]; then rm -rf "$d"; echo "map weg: $d"; fi
done

# 2. Does this node run a Zabbix server, proxy or frontend? Then only the
# agent goes.
server=""
if command -v dpkg-query >/dev/null; then
  server=$(dpkg-query -W -f='${Package} ${db:Status-Abbrev}\n' 'zabbix-server-*' 'zabbix-proxy-*' 'zabbix-frontend-*' 'zabbix-web-*' 2>/dev/null | awk '$2 ~ /^ii/ {print $1}' | tr '\n' ' ')
fi
if [ -n "$server" ]; then
  echo "Zabbix-server of -proxy op deze node ($server): alleen de agent gaat weg"
fi

# 3. The agent itself.
for svc in zabbix-agent2 zabbix-agent; do
  if systemctl list-unit-files "$svc.service" >/dev/null 2>&1; then
    systemctl disable --now "$svc" >/dev/null 2>&1 || true
  fi
done
if command -v dpkg-query >/dev/null; then
  pkgs=$(dpkg-query -W -f='${Package} ${db:Status-Abbrev}\n' 'zabbix-agent*' 2>/dev/null | awk '$2 ~ /^(ii|rc|iF|iU|iH)/ {print $1}' | tr '\n' ' ')
  if [ -z "$server" ]; then
    rel=$(dpkg-query -W -f='${Package} ${db:Status-Abbrev}\n' 'zabbix-release' 2>/dev/null | awk '$2 ~ /^(ii|rc)/ {print $1}')
    pkgs="$pkgs $rel"
  fi
  pkgs=$(echo $pkgs)
  if [ -n "$pkgs" ]; then
    echo "pakketten weg: $pkgs"
    apt-get purge "${APT_OPTS[@]}" $pkgs || { echo "apt-get purge mislukte"; fail=1; }
  fi
fi

# 4. Package source and key (only without a Zabbix server on the node).
if [ -z "$server" ]; then
  for f in /etc/apt/sources.list.d/zabbix*.list /etc/apt/sources.list.d/zabbix*.sources \
           /etc/apt/trusted.gpg.d/zabbix*.gpg /etc/apt/trusted.gpg.d/zabbix*.asc \
           /usr/share/keyrings/zabbix*.gpg /etc/apt/keyrings/zabbix*.gpg; do
    if [ -e "$f" ]; then rm -f "$f"; echo "bron weg: $f"; fi
  done
  apt-get update -q >/dev/null 2>&1 || echo "apt-get update gaf een fout (niet erg voor het verwijderen)"
fi

# 5. Configuration.
if [ -z "$server" ]; then
  if [ -e /etc/zabbix ]; then rm -rf /etc/zabbix; echo "map weg: /etc/zabbix"; fi
  rm -rf /var/log/zabbix /run/zabbix
else
  rm -rf /etc/zabbix/zabbix_agent2.conf* /etc/zabbix/zabbix_agent2.d /etc/zabbix/zabbix_agent2.psk \
         /etc/zabbix/zabbix_agentd.conf* /etc/zabbix/zabbix_agentd.d /etc/zabbix/zabbix_agentd.psk
  echo "agentconfig weg uit /etc/zabbix; de rest hoort bij de Zabbix-server"
fi

# 6. The user: out of the docker group, and gone without a Zabbix server.
if id zabbix >/dev/null 2>&1; then
  if id -nG zabbix | tr ' ' '\n' | grep -qx docker; then
    gpasswd -d zabbix docker >/dev/null && echo "zabbix uit de groep docker"
  fi
  if [ -z "$server" ]; then
    if pgrep -u zabbix >/dev/null 2>&1; then
      echo "er draaien nog processen als zabbix: de gebruiker blijft"
      fail=1
    else
      userdel zabbix >/dev/null 2>&1 && echo "gebruiker zabbix weg"
      if getent group zabbix >/dev/null; then groupdel zabbix >/dev/null 2>&1 || true; fi
    fi
  fi
fi

# 7. Check.
if systemctl is-active --quiet zabbix-agent2 2>/dev/null || systemctl is-active --quiet zabbix-agent 2>/dev/null; then
  echo "een Zabbix-agent draait nog"
  fail=1
fi
if command -v dpkg-query >/dev/null && dpkg-query -W -f='${db:Status-Abbrev}\n' 'zabbix-agent*' 2>/dev/null | grep -q '^ii'; then
  echo "er staat nog een zabbix-agent-pakket"
  fail=1
fi
if [ "$fail" -ne 0 ]; then
  echo "Zabbix-agent niet helemaal verwijderd"
  exit 1
fi
echo "Zabbix-agent verwijderd"
`
}
