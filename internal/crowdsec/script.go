package crowdsec

import (
	"encoding/base64"
	"fmt"
	"sort"
	"strings"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Script maakt het bash-script dat het plan op een node toepast. Het is
// idempotent: nog eens draaien verandert niets. Faalt de configuratietest,
// dan zet het de vorige bestanden terug en faalt het.
func Script(p Plan) string {
	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	w("#!/bin/bash")
	w("# CrowdSec toepassen (ClusterForge, plan %s)", p.Hash)
	w("set -euo pipefail")
	w("export DEBIAN_FRONTEND=noninteractive LC_ALL=C")
	w("STATE=%s", protocol.CrowdSecStateFile)
	w("BACKUP=$(mktemp -d /var/tmp/cf-crowdsec.XXXXXX)")
	w("trap 'cf_norestart_off; rm -rf \"$BACKUP\"' EXIT")
	b.WriteString(nginxGuardScript)
	w("cf_nginx_guard")
	w("")
	b.WriteString(portPreflightScript)
	w("")
	w(`echo "== CrowdSec installeren"`)
	w("if ! command -v cscli >/dev/null 2>&1; then")
	w("  apt-get update -q")
	w("  apt-get install -y -q curl gnupg ca-certificates")
	w("  install -d -m 0755 /etc/apt/keyrings")
	w("  curl -fsSL https://packagecloud.io/crowdsec/crowdsec/gpgkey | gpg --dearmor --yes -o /etc/apt/keyrings/crowdsec_crowdsec-archive-keyring.gpg")
	w(`  echo "deb [signed-by=/etc/apt/keyrings/crowdsec_crowdsec-archive-keyring.gpg] https://packagecloud.io/crowdsec/crowdsec/any any main" > /etc/apt/sources.list.d/crowdsec_crowdsec.list`)
	w("  apt-get update -q")
	w("  # Het pakket start CrowdSec meteen op 127.0.0.1:8080, de poort van de")
	w("  # ClusterForge-server. Tijdens de installatie mag geen dienst starten; de")
	w("  # poort gaat hieronder eerst om en pas dan start CrowdSec.")
	w("  cf_norestart_on")
	w("  apt-get install -y -q crowdsec || INSTALL_RETRY=1")
	w("else")
	w(`  echo "CrowdSec staat er al: $(cscli version 2>&1 | grep -m1 -o 'v[0-9][0-9.]*' || true)"`)
	w("fi")
	if p.Bouncer {
		w("if ! command -v crowdsec-firewall-bouncer >/dev/null 2>&1; then")
		w(`  echo "== nftables-bouncer installeren"`)
		w("  cf_norestart_on")
		w("  apt-get install -y -q crowdsec-firewall-bouncer-nftables")
		w("fi")
	}
	w("cf_norestart_off")
	w("")
	b.WriteString(lapiPortScript)
	w("if [ -n \"${INSTALL_RETRY:-}\" ]; then dpkg --configure -a; fi")
	w("")
	w(`echo "== Collections"`)
	w("cscli hub update >/dev/null")
	cols := strings.Join(p.Collections, " ")
	w("WANT=%q", cols)
	w("for c in $WANT; do cscli collections install \"$c\" >/dev/null && echo \"  $c\"; done")
	w("# Wat ClusterForge eerder zette en niet meer nodig is, gaat weg; wat je zelf installeerde nooit.")
	w("if [ -s \"$STATE\" ]; then")
	w("  for c in $(sed -n 's/.*\"collections\":\\[\\([^]]*\\)\\].*/\\1/p' \"$STATE\" | tr -d '\"' | tr ',' ' '); do")
	w("    case \" $WANT \" in *\" $c \"*) ;; *) echo \"  weg: $c\"; cscli collections remove \"$c\" >/dev/null || true ;; esac")
	w("  done")
	w("fi")
	w("")
	w(`echo "== Configuratie"`)
	w("# ClusterForge beheert de acquisitie: de standaard acquis.yaml van het pakket gaat opzij,")
	w("# anders leest CrowdSec dezelfde logs twee keer.")
	w("if [ -f /etc/crowdsec/acquis.yaml ] && ! grep -q 'ClusterForge' /etc/crowdsec/acquis.yaml; then")
	w("  cp -a /etc/crowdsec/acquis.yaml /etc/crowdsec/acquis.yaml.cf-orig")
	w("fi")
	w("mkdir -p %s /etc/crowdsec/parsers/s02-enrich \"$BACKUP/acquis.d\"", acquisDir)
	w("cp -a %s/. \"$BACKUP/acquis.d/\" 2>/dev/null || true", acquisDir)
	w("for f in /etc/crowdsec/acquis.yaml %s %s; do [ -f \"$f\" ] && cp -a \"$f\" \"$BACKUP/$(basename \"$f\")\"; done; true", whitelistFile, bouncerLocal)
	w("printf '# Beheerd door ClusterForge: de bronnen staan in acquis.d/cf-*.yaml.\\n' > /etc/crowdsec/acquis.yaml")
	w("rm -f %s/cf-*.yaml", acquisDir)
	paths := make([]string, 0, len(p.Files))
	for k := range p.Files {
		paths = append(paths, k)
	}
	sort.Strings(paths)
	bouncerChanged := false
	for _, f := range paths {
		if f == bouncerLocal {
			bouncerChanged = true
			w("OLD_BOUNCER=$(cat %s 2>/dev/null || true)", f)
		}
		w("echo %s | base64 -d > %s.cf-new && mv %s.cf-new %s", base64.StdEncoding.EncodeToString([]byte(p.Files[f])), f, f, f)
		w(`echo "  %s"`, f)
	}
	if !p.Bouncer {
		w("rm -f %s", bouncerLocal)
	}
	w("")
	w(`echo "== Configuratie testen"`)
	w("if ! OUT=$(crowdsec -c /etc/crowdsec/config.yaml -t 2>&1); then")
	w(`  echo "$OUT" | tail -n 20 >&2`)
	w(`  echo "De nieuwe configuratie klopt niet: de vorige gaat terug. CrowdSec draait verder zoals het was." >&2`)
	w("  rm -f %s/cf-*.yaml", acquisDir)
	w("  cp -a \"$BACKUP/acquis.d/.\" %s/ 2>/dev/null || true", acquisDir)
	w("  for f in acquis.yaml:/etc/crowdsec/acquis.yaml cf-whitelist.yaml:%s crowdsec-firewall-bouncer.yaml.local:%s; do", whitelistFile, bouncerLocal)
	w("    src=\"$BACKUP/${f%%%%:*}\"; dst=\"${f#*:}\"; if [ -f \"$src\" ]; then cp -a \"$src\" \"$dst\"; fi")
	w("  done")
	w("  exit 1")
	w("fi")
	w("")
	w(`echo "== Diensten"`)
	w("systemctl enable crowdsec >/dev/null 2>&1 || true")
	w("systemctl restart crowdsec")
	w("sleep 2")
	w("systemctl is-active --quiet crowdsec || { journalctl -u crowdsec -n 30 --no-pager >&2; exit 1; }")
	if p.Bouncer {
		w("systemctl enable crowdsec-firewall-bouncer >/dev/null 2>&1 || true")
		if bouncerChanged {
			w("if [ \"$OLD_BOUNCER\" != \"$(cat %s)\" ] || [ -n \"${BOUNCER_PORT_CHANGED:-}\" ] || ! systemctl is-active --quiet crowdsec-firewall-bouncer; then systemctl restart crowdsec-firewall-bouncer; fi", bouncerLocal)
		} else {
			w("if [ -n \"${BOUNCER_PORT_CHANGED:-}\" ] || ! systemctl is-active --quiet crowdsec-firewall-bouncer; then systemctl restart crowdsec-firewall-bouncer; fi")
		}
		w("systemctl is-active --quiet crowdsec-firewall-bouncer || { journalctl -u crowdsec-firewall-bouncer -n 30 --no-pager >&2; exit 1; }")
	} else {
		w("if systemctl list-unit-files crowdsec-firewall-bouncer.service >/dev/null 2>&1; then systemctl disable --now crowdsec-firewall-bouncer >/dev/null 2>&1 || true; fi")
	}
	writeAllowlist(&b, p.Whitelist)
	w("# Na het toepassen: nginx moet nog altijd door nginx -t.")
	w("cf_nginx_guard")
	w("")
	cq := make([]string, len(p.Collections))
	for i, c := range p.Collections {
		cq[i] = `"` + c + `"`
	}
	w("mkdir -p \"$(dirname \"$STATE\")\"")
	w("printf '{\"hash\":\"%s\",\"collections\":[%s],\"applied_at\":\"%%s\"}\\n' \"$(date -u +%%Y-%%m-%%dT%%H:%%M:%%SZ)\" > \"$STATE\"", p.Hash, strings.ReplaceAll(strings.Join(cq, ","), `"`, `\"`))
	w(`echo "Klaar: plan %s toegepast."`, p.Hash)
	return b.String()
}

// nginxGuardScript beschermt nginx op de host. Het pakket
// crowdsec-nginx-bouncer zet /etc/nginx/conf.d/crowdsec_nginx.conf, die de
// lua-modules (lua-resty-*, libnginx-mod-http-lua) nodig heeft. Ontbreken die,
// dan faalt nginx -t, en daarmee elke apt-run die nginx herstart. ClusterForge
// installeert die bouncer nooit (de firewall-bouncer beschermt de node); staat
// hij er toch en breekt hij nginx, dan gaat zijn config opzij, wordt nginx
// herladen en dpkg afgewerkt. Breekt nginx om een andere reden, dan blijft
// alles staan en meldt het script dat.
const nginxGuardScript = `cf_nginx_guard() {
  command -v nginx >/dev/null 2>&1 || return 0
  nginx -t >/dev/null 2>&1 && return 0
  local moved="" f
  for f in /etc/nginx/conf.d/crowdsec_nginx.conf /etc/nginx/sites-enabled/crowdsec_nginx.conf; do
    if [ -e "$f" ]; then mv "$f" "$f.cf-uit"; moved="$moved $f"; fi
  done
  if [ -z "$moved" ]; then
    echo "LET OP: nginx -t faalt, niet door CrowdSec:"; nginx -t 2>&1 | tail -n 3 || true
    return 0
  fi
  if nginx -t >/dev/null 2>&1; then
    echo "nginx: de CrowdSec-nginx-bouncer werkt hier niet (lua-modules ontbreken) en brak nginx; uitgezet:$moved (.cf-uit). De firewall-bouncer beschermt de node."
    systemctl reload nginx >/dev/null 2>&1 || systemctl restart nginx >/dev/null 2>&1 || true
    dpkg --configure -a 2>&1 | tail -n 3 || true
  else
    for f in $moved; do mv "$f.cf-uit" "$f"; done
    echo "LET OP: nginx -t faalt ook zonder de CrowdSec-config; niets gewijzigd:"; nginx -t 2>&1 | tail -n 3 || true
  fi
}
`

// portPreflightScript zoekt de poort voor de lokale API van CrowdSec vóór er
// iets geïnstalleerd wordt. Standaard luistert die op 127.0.0.1:8080, de poort
// van de ClusterForge-server en veel containers; wie dan als laatste start,
// faalt (storing 2026-11-17, en op de CF-nodes 2026-12-02). Daarom gebruikt
// ClusterForge 8080 nooit, ook niet als die poort net vrij is (een herstartende
// server laat hem even los). Voorkeur 8079 (zo staat het op de CF-nodes), dan
// 8081-8099. Een poort is bezet als iets anders dan CrowdSec erop luistert of
// een container (ook een gestopte) hem op de host publiceert. Is er geen vrije
// poort, dan stopt het script vóór de installatie.
const portPreflightScript = `CFG=/etc/crowdsec/config.yaml
CRED=/etc/crowdsec/local_api_credentials.yaml
BCFG=/etc/crowdsec/bouncers/crowdsec-firewall-bouncer.yaml
CF_LAPI_FORBIDDEN=8080
cf_port_taken() {
  local p=$1
  [ "$p" = "$CF_LAPI_FORBIDDEN" ] && return 0
  if ss -ltnpH "sport = :$p" 2>/dev/null | grep -v '"crowdsec"' | grep -q .; then return 0; fi
  if command -v docker >/dev/null 2>&1; then
    local ids; ids=$(docker ps -aq 2>/dev/null || true)
    if [ -n "$ids" ] && docker inspect -f '{{json .HostConfig.PortBindings}}' $ids 2>/dev/null | grep -q "\"HostPort\":\"$p\""; then return 0; fi
  fi
  return 1
}
cf_lapi_current() {
  [ -f "$CFG" ] || return 0
  sed -n 's/^[[:space:]]*listen_uri:[[:space:]]*["]\{0,1\}[^:"]*:\([0-9]\{1,5\}\).*/\1/p' "$CFG" | head -n1
}
cf_lapi_pick() {
  local cur p
  cur=$(cf_lapi_current)
  if [ -n "$cur" ] && ! cf_port_taken "$cur"; then echo "$cur"; return 0; fi
  for p in 8079 $(seq 8081 8099); do
    [ "$p" = "$cur" ] && continue
    if ! cf_port_taken "$p" && ! ss -ltnH "sport = :$p" 2>/dev/null | grep -q .; then echo "$p"; return 0; fi
  done
  return 1
}
echo "== Poortcontrole vooraf"
if ! LAPI_PORT=$(cf_lapi_pick); then
  echo "Geen vrije poort voor de lokale API van CrowdSec (8079, 8081-8099 zijn bezet; 8080 is voor ClusterForge). Er is niets geïnstalleerd." >&2
  exit 1
fi
echo "  lokale API: 127.0.0.1:$LAPI_PORT"
# Geen dienst laten starten zolang de pakketten geïnstalleerd worden.
CF_POLICY=/usr/sbin/policy-rc.d
cf_norestart_on() {
  [ -n "${CF_NORESTART:-}" ] && return 0
  if [ -e "$CF_POLICY" ]; then cp -a "$CF_POLICY" "$BACKUP/policy-rc.d"; fi
  printf '#!/bin/sh\n# ClusterForge: tijdelijk tijdens de CrowdSec-installatie\nexit 101\n' > "$CF_POLICY"
  chmod 0755 "$CF_POLICY"
  CF_NORESTART=1
}
cf_norestart_off() {
  [ -n "${CF_NORESTART:-}" ] || return 0
  if [ -e "$BACKUP/policy-rc.d" ]; then cp -a "$BACKUP/policy-rc.d" "$CF_POLICY"; else rm -f "$CF_POLICY"; fi
  CF_NORESTART=""
}
`

// lapiPortScript zet de gekozen poort (LAPI_PORT uit portPreflightScript) in
// de configuratie van CrowdSec en de bouncer. Elke keer toepassen controleert
// het opnieuw, zodat ClusterForge nooit naar 8080 terugzet.
const lapiPortScript = `echo "== Poort van de lokale API"
if [ -f "$CFG" ]; then
  CUR=$(cf_lapi_current)
  CUR=${CUR:-8080}
  if cf_port_taken "$LAPI_PORT"; then
    LAPI_PORT=$(cf_lapi_pick) || { echo "Geen vrije poort meer voor de lokale API van CrowdSec." >&2; exit 1; }
  fi
  NEW=$LAPI_PORT
  if [ "$NEW" != "$CUR" ]; then
    echo "  poort $CUR is niet bruikbaar (8080 is voor ClusterForge, of bezet): de lokale API gaat naar 127.0.0.1:$NEW"
  else
    echo "  127.0.0.1:$CUR"
  fi
  sed -i "s#^\([[:space:]]*listen_uri:[[:space:]]*\)[\"]\{0,1\}[^\"[:space:]]*[\"]\{0,1\}#\1127.0.0.1:$NEW#" "$CFG"
  [ -f "$CRED" ] && sed -i "s#^url:.*#url: http://127.0.0.1:$NEW#" "$CRED"
  if [ -f "$BCFG" ]; then
    # Incident 6/12: de bouncer stond op 127.0.0.1:8080 (de server van
    # ClusterForge) terwijl de lokale API op 8079 luisterde: 404, de
    # bouncer crashte en de node was degraded. api_url volgt altijd de
    # gekozen poort, en een gewijzigde api_url herstart de bouncer.
    OLD_API=$(sed -n 's/^api_url:[[:space:]]*//p' "$BCFG" | head -n1)
    if grep -q '^api_url:' "$BCFG"; then
      sed -i "s#^api_url:.*#api_url: http://127.0.0.1:$NEW/#" "$BCFG"
    else
      printf 'api_url: http://127.0.0.1:%s/\n' "$NEW" >> "$BCFG"
    fi
    if [ "$OLD_API" != "http://127.0.0.1:$NEW/" ]; then
      echo "  bouncer: api_url ${OLD_API:-leeg} -> http://127.0.0.1:$NEW/"
      BOUNCER_PORT_CHANGED=1
    fi
  fi
  if [ "$NEW" != "$CUR" ] && systemctl is-active --quiet crowdsec-firewall-bouncer 2>/dev/null; then BOUNCER_PORT_CHANGED=1; fi
fi
`

// RemoveScript haalt CrowdSec en de bouncer van een node.
func RemoveScript() string {
	return strings.Join([]string{
		"#!/bin/bash",
		"# CrowdSec verwijderen (ClusterForge)",
		"set -euo pipefail",
		"export DEBIAN_FRONTEND=noninteractive",
		"apt-get purge -y -q crowdsec-firewall-bouncer-nftables crowdsec-firewall-bouncer-iptables crowdsec 2>&1 | tail -n 5 || true",
		"rm -f " + protocol.CrowdSecStateFile,
		"nft delete table ip crowdsec 2>/dev/null || true",
		"nft delete table ip6 crowdsec6 2>/dev/null || true",
		`echo "CrowdSec is verwijderd."`,
	}, "\n") + "\n"
}

// allowlistName is the allowlist ClusterForge keeps in the local API.
const allowlistName = "clusterforge"

// writeAllowlist keeps the whitelist also as an allowlist in the local API
// of CrowdSec (cscli allowlists, CrowdSec 1.6.6 and later). The parser
// whitelist only covers what this node detects itself; an allowlist also
// drops these addresses from imported blocklists and from the community
// blocklist, and cscli refuses a manual ban on them. An older CrowdSec
// without allowlists keeps only the parser whitelist.
//
// A list someone made by hand with only addresses that ClusterForge now
// covers is taken over: it is removed once the list of ClusterForge holds
// all of them. A list with other addresses, or one the Console manages,
// stays as it is.
func writeAllowlist(b *strings.Builder, list []string) {
	w := func(format string, args ...any) { fmt.Fprintf(b, format+"\n", args...) }
	w("")
	w(`echo "== Allowlist"`)
	w("if cscli allowlists list >/dev/null 2>&1; then")
	w("  AL=%s", allowlistName)
	w("  AL_WANT=%q", strings.Join(list, " "))
	w("  cf_al_values() { cscli allowlists inspect \"$1\" -o json 2>/dev/null | grep -o '\"value\": *\"[^\"]*\"' | sed 's/.*\"\\([^\"]*\\)\"$/\\1/' || true; }")
	w("  cscli allowlists inspect \"$AL\" >/dev/null 2>&1 || cscli allowlists create \"$AL\" -d 'ClusterForge: never banned (own networks and CDN)' >/dev/null")
	w("  AL_HAVE=\" $(cf_al_values \"$AL\" | tr '\\n' ' ') \"")
	w("  for v in $AL_WANT; do case \"$AL_HAVE\" in *\" $v \"*) ;; *) cscli allowlists add \"$AL\" \"$v\" -d 'ClusterForge' >/dev/null && echo \"  + $v\" ;; esac; done")
	w("  for v in $AL_HAVE; do case \" $AL_WANT \" in *\" $v \"*) ;; *) cscli allowlists remove \"$AL\" \"$v\" >/dev/null && echo \"  - $v\" ;; esac; done")
	w("  # Eigen lijsten met alleen adressen die ClusterForge nu dekt, worden overgenomen.")
	w("  for l in $(cscli allowlists list -o json 2>/dev/null | grep -o '\"name\": *\"[^\"]*\"' | sed 's/.*\"\\([^\"]*\\)\"$/\\1/'); do")
	w("    [ \"$l\" = \"$AL\" ] && continue")
	w("    if cscli allowlists inspect \"$l\" -o json 2>/dev/null | grep -q '\"console_managed\": *true'; then continue; fi")
	w("    vals=$(cf_al_values \"$l\" | tr '\\n' ' '); covered=1")
	w("    for v in $vals; do case \" $AL_WANT \" in *\" $v \"*) ;; *) covered=\"\" ;; esac; done")
	w("    if [ -n \"$covered\" ] && [ -n \"${vals// /}\" ]; then")
	w("      cscli allowlists delete \"$l\" >/dev/null && echo \"  allowlist $l overgenomen: al zijn adressen staan in $AL\"")
	w("    else")
	w("      echo \"  allowlist $l blijft staan (eigen adressen)\"")
	w("    fi")
	w("  done")
	w("else")
	w(`  echo "  deze CrowdSec kent nog geen allowlists (vanaf 1.6.6): alleen de whitelist van de parser"`)
	w("fi")
}
