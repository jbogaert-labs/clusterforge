package zabbixpacks

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
)

// scriptVersion verandert als de scripts iets anders gaan doen, zodat elke
// node het pakket opnieuw krijgt.
const scriptVersion = "1"

// chunk is hoeveel base64 er hoogstens in één script gaat (een script mag
// 64 KB zijn).
const chunk = 48 << 10

// Payload is wat er voor één pakket op één node moet staan.
type Payload struct {
	Key string
	// Agent: de node hoort bij het pakket (UserParameters, scripts, collector).
	Agent        bool
	UserParams   string
	Files        []File
	Collector    string
	CollectEvery int
	Conf         string
	LegacyUnits  []string
	// ServerFiles: bestanden voor de Zabbix-server op deze node.
	ServerFiles []File
}

// Hash zegt of de node het pakket opnieuw moet krijgen.
func (p Payload) Hash() string {
	h := sha256.New()
	w := func(s string) { h.Write([]byte(s)); h.Write([]byte{0}) }
	w(scriptVersion)
	w(p.Key)
	w(fmt.Sprint(p.Agent, p.CollectEvery))
	w(p.UserParams)
	w(p.Collector)
	w(p.Conf)
	w(strings.Join(p.LegacyUnits, ","))
	for _, f := range append(append([]File{}, p.Files...), p.ServerFiles...) {
		w(f.Target)
		w(f.Name)
		w(f.Content)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// ServerNames zijn de paden van de serverbestanden (om later weg te halen).
func (p Payload) ServerNames() []string {
	out := []string{}
	for _, f := range p.ServerFiles {
		out = append(out, f.Target+"/"+f.Name)
	}
	sort.Strings(out)
	return out
}

func stageDir(key string) string { return "/var/lib/clusterforge-zbx/stage/" + key }

func unitName(key string) string { return "cf-zbx-" + key }

func upConf(key string) string { return "/etc/zabbix/zabbix_agent2.d/cf-zbx-" + key + ".conf" }

func confFile(key string) string { return "/etc/zabbix/cf-zbx/" + key + ".conf" }

func q(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// Scripts geeft de scripts die het pakket op de node zetten: eerst de
// bestanden in stukken naar een tijdelijke map (een script mag niet groter
// zijn dan 64 KB), dan één script dat alles op zijn plaats zet.
func Scripts(p Payload) []string {
	var out []string
	stage := stageDir(p.Key)
	var cur strings.Builder
	start := func() {
		cur.Reset()
		fmt.Fprintf(&cur, "#!/bin/bash\nset -euo pipefail\nmkdir -p %s\n", q(stage))
	}
	flush := func() {
		out = append(out, cur.String())
		start()
	}
	start()
	fmt.Fprintf(&cur, "rm -rf %s && mkdir -p %s\n", q(stage), q(stage))
	all := append(append([]File{}, p.Files...), p.ServerFiles...)
	for i, f := range all {
		b64 := base64.StdEncoding.EncodeToString([]byte(f.Content))
		dst := fmt.Sprintf("%s/%d.b64", stage, i)
		fmt.Fprintf(&cur, ": > %s\n", q(dst))
		for len(b64) > 0 {
			n := min(len(b64), chunk)
			if cur.Len()+n > chunk+4096 {
				flush()
			}
			fmt.Fprintf(&cur, "printf '%%s' '%s' >> %s\n", b64[:n], q(dst))
			b64 = b64[n:]
		}
	}
	out = append(out, cur.String())
	return append(out, installScript(p))
}

func installScript(p Payload) string {
	var b strings.Builder
	stage := stageDir(p.Key)
	dir := ScriptsDir(p.Key)
	unit := unitName(p.Key)
	fmt.Fprintf(&b, `#!/bin/bash
# Zabbix-template %[1]s: beheerd door ClusterForge (plugin Zabbix-templates).
set -euo pipefail
STAGE=%[2]s
DIR=%[3]s
UNIT=%[4]s
UPCONF=%[5]s
CONF=%[6]s
CHANGED=0
put() { # put <bron.b64> <doel> <modus>
  base64 -d "$1" > "$2.cf-nieuw"
  chmod "$3" "$2.cf-nieuw"
  if [ -f "$2" ] && cmp -s "$2" "$2.cf-nieuw"; then rm -f "$2.cf-nieuw"; else mv -f "$2.cf-nieuw" "$2"; echo "bijgewerkt: $2"; CHANGED=1; fi
}
needs_python() { head -n 1 "$1" | grep -q python; }
`, p.Key, q(stage), q(dir), q(unit), q(upConf(p.Key)), q(confFile(p.Key)))

	i := 0
	if p.Agent {
		b.WriteString(`install -d -m 0755 /etc/zabbix/scripts "$DIR" /etc/zabbix/cf-zbx /etc/zabbix/zabbix_agent2.d
`)
		var keep []string
		for _, f := range p.Files {
			fmt.Fprintf(&b, "put \"$STAGE/%d.b64\" \"$DIR/\"%s 0755\n", i, q(f.Name))
			keep = append(keep, f.Name)
			i++
		}
		// Oude bestanden van dit pakket weg.
		fmt.Fprintf(&b, `for f in "$DIR"/*; do
  [ -e "$f" ] || continue
  case " %s " in *" $(basename "$f") "*) ;; *) rm -f "$f"; echo "weg: $f" ;; esac
done
`, strings.Join(keep, " "))
		// python3 als een script het vraagt.
		b.WriteString(`for f in "$DIR"/*; do
  [ -f "$f" ] || continue
  if needs_python "$f" && ! command -v python3 >/dev/null; then
    echo "python3 installeren (nodig voor $(basename "$f"))"
    DEBIAN_FRONTEND=noninteractive apt-get install -y -q -o DPkg::Lock::Timeout=300 python3 >/dev/null
  fi
done
`)
		// Variabelen.
		fmt.Fprintf(&b, "cat > \"$CONF.cf-nieuw\" <<'CFZBXCONF'\n# Beheerd door ClusterForge (Zabbix-templates, pakket %s).\n%s\nCFZBXCONF\n", p.Key, p.Conf)
		b.WriteString(`chmod 0644 "$CONF.cf-nieuw"
if [ -f "$CONF" ] && cmp -s "$CONF" "$CONF.cf-nieuw"; then rm -f "$CONF.cf-nieuw"; else mv -f "$CONF.cf-nieuw" "$CONF"; echo "bijgewerkt: $CONF"; fi
`)
		// Handmatige installatie die dit pakket vervangt.
		for _, u := range p.LegacyUnits {
			fmt.Fprintf(&b, `if [ -e /etc/systemd/system/%[1]s ]; then
  systemctl disable --now %[1]s 2>/dev/null || true
  mv -f /etc/systemd/system/%[1]s /etc/systemd/system/%[1]s.voor-clusterforge
  echo "%[1]s (handmatig) uitgezet: ClusterForge neemt het over"
fi
`, u)
		}
		// UserParameters: dezelfde sleutel in een ander bestand laat de agent niet starten.
		keys := UserParamKeys(p.UserParams)
		fmt.Fprintf(&b, "UPNEW=$(mktemp)\ncat > \"$UPNEW\" <<'CFZBXUP'\n# Beheerd door ClusterForge (Zabbix-templates, pakket %s). Wijzigingen worden overschreven.\n%s\nCFZBXUP\n", p.Key, p.UserParams)
		if len(keys) > 0 {
			fmt.Fprintf(&b, `for f in /etc/zabbix/zabbix_agent2.d/*.conf /etc/zabbix/zabbix_agentd.d/*.conf; do
  [ -f "$f" ] || continue
  [ "$f" = "$UPCONF" ] && continue
  for k in %s; do
    if grep -Eq "^[[:space:]]*UserParameter[[:space:]]*=[[:space:]]*${k//./\\.}(\[|,)" "$f"; then
      mv -f "$f" "$f.voor-clusterforge"; echo "$f gaf ook $k: opzij gezet ($f.voor-clusterforge)"; CHANGED=1; break
    fi
  done
done
`, strings.Join(keys, " "))
		}
		b.WriteString(`if [ -f "$UPCONF" ] && cmp -s "$UPCONF" "$UPNEW"; then rm -f "$UPNEW"; else install -m 0644 "$UPNEW" "$UPCONF"; rm -f "$UPNEW"; echo "bijgewerkt: $UPCONF"; CHANGED=1; fi
`)
		if p.Collector != "" {
			fmt.Fprintf(&b, `cat > /etc/systemd/system/$UNIT.service.cf-nieuw <<CFZBXSVC
[Unit]
Description=Zabbix-template %[1]s: collector (ClusterForge)
After=network-online.target

[Service]
Type=oneshot
Environment=CF_ZBX_CONF=$CONF
ExecStart=$DIR/%[2]s
TimeoutStartSec=%[3]d
Nice=10
IOSchedulingClass=idle
MemoryMax=96M
CFZBXSVC
cat > /etc/systemd/system/$UNIT.timer.cf-nieuw <<CFZBXTMR
[Unit]
Description=Zabbix-template %[1]s: collector elke %[4]d s (ClusterForge)

[Timer]
OnBootSec=20s
OnUnitActiveSec=%[4]ds
AccuracySec=1s

[Install]
WantedBy=timers.target
CFZBXTMR
for u in service timer; do
  f=/etc/systemd/system/$UNIT.$u
  if [ -f "$f" ] && cmp -s "$f" "$f.cf-nieuw"; then rm -f "$f.cf-nieuw"; else mv -f "$f.cf-nieuw" "$f"; echo "bijgewerkt: $f"; fi
done
systemctl daemon-reload
systemctl enable --now "$UNIT.timer" >/dev/null 2>&1
systemctl start "$UNIT.service" || { journalctl -u "$UNIT.service" -n 15 --no-pager || true; echo "WAARSCHUWING: collector faalt (zie hierboven)"; }
`, p.Key, p.Collector, max(min(p.CollectEvery*2-5, 300), 20), p.CollectEvery)
		} else {
			b.WriteString(`if [ -e "/etc/systemd/system/$UNIT.timer" ]; then
  systemctl disable --now "$UNIT.timer" 2>/dev/null || true
  rm -f "/etc/systemd/system/$UNIT.timer" "/etc/systemd/system/$UNIT.service"; systemctl daemon-reload
fi
`)
		}
		b.WriteString(`if ! systemctl list-unit-files zabbix-agent2.service >/dev/null 2>&1; then
  echo "WAARSCHUWING: zabbix-agent2 staat niet op deze node (Monitoring > Zabbix > Agents)"
elif [ "$CHANGED" = 1 ] || ! systemctl is-active --quiet zabbix-agent2; then
  systemctl restart zabbix-agent2
  for n in 1 2 3 4 5; do sleep 1; systemctl is-active --quiet zabbix-agent2 && break; done
  if ! systemctl is-active --quiet zabbix-agent2; then journalctl -u zabbix-agent2 -n 20 --no-pager || true; echo "zabbix-agent2 start niet"; exit 1; fi
  echo "zabbix-agent2 herstart"
fi
`)
		for _, k := range UserParamKeys(p.UserParams) {
			fmt.Fprintf(&b, "timeout 10 zabbix_agent2 -t %s 2>/dev/null | head -c 300 || true\necho\n", q(k))
		}
	} else {
		b.WriteString(removeAgentPart())
	}
	for _, f := range p.ServerFiles {
		fmt.Fprintf(&b, "install -d -m 0755 %s\nput \"$STAGE/%d.b64\" %s 0755\n", q(ServerDir(f.Target)), i, q(ServerDir(f.Target)+"/"+f.Name))
		i++
	}
	b.WriteString("rm -rf \"$STAGE\"\necho klaar\n")
	return b.String()
}

// removeAgentPart haalt het pakket weg van een node die er niet meer bij hoort.
func removeAgentPart() string {
	return `if [ -e "/etc/systemd/system/$UNIT.timer" ]; then
  systemctl disable --now "$UNIT.timer" 2>/dev/null || true
  rm -f "/etc/systemd/system/$UNIT.timer" "/etc/systemd/system/$UNIT.service"
  systemctl daemon-reload
fi
rm -rf "$DIR" "$CONF"
if [ -f "$UPCONF" ]; then
  rm -f "$UPCONF"
  systemctl is-active --quiet zabbix-agent2 && systemctl restart zabbix-agent2 && echo "zabbix-agent2 herstart"
fi
`
}

// RemoveScript haalt het pakket helemaal weg, ook de serverbestanden.
func RemoveScript(key string, serverFiles []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "#!/bin/bash\nset -euo pipefail\nDIR=%s\nUNIT=%s\nUPCONF=%s\nCONF=%s\n",
		q(ScriptsDir(key)), q(unitName(key)), q(upConf(key)), q(confFile(key)))
	b.WriteString(removeAgentPart())
	for _, f := range serverFiles {
		target, name, ok := strings.Cut(f, "/")
		if !ok || (target != TargetExternal && target != TargetAlert) || !fileRe.MatchString(name) {
			continue
		}
		fmt.Fprintf(&b, "rm -f %s\n", q(ServerDir(target)+"/"+name))
	}
	fmt.Fprintf(&b, "rm -rf %s\necho weg\n", q(stageDir(key)))
	return b.String()
}
