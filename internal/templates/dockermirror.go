package templates

// Docker-registry-mirror voor elke rol met Docker (bug 8/12).
//
// De camera-rol (Pi, VLAN 30) faalde bij Toepassen op "camera-ctl.sh up":
// de build van debian:bookworm-slim liep in een time-out op
// registry-1.docker.io, omdat Docker Hub achter wisselende AWS-adressen zit
// die de firewall niet bijhoudt. Docker haalt images voortaan eerst via
// mirror.gcr.io (één vaste naam, al toegestaan op de firewall) en pas als
// die faalt rechtstreeks bij Docker Hub.
//
//   - Elke rol die Docker installeert of gebruikt, krijgt na de installatie
//     (en na een stap die daemon.json zelf schrijft) de stap DockerMirrorStep:
//     die voegt registry-mirrors samen in /etc/docker/daemon.json, laat al
//     de rest staan en herlaadt Docker (SIGHUP, geen herstart).
//   - Een file-stap die /etc/docker/daemon.json schrijft, krijgt de mirror
//     in zijn inhoud, zodat de twee elkaar niet overschrijven.
//   - De netwerkvereisten van zo'n rol (plugin firewallvereisten) vragen
//     mirror.gcr.io.
//
// Bestaande nodes met Docker buiten een Toepassen krijgt de plugin
// docker-subnetten (internal/dockernet) met hetzelfde script.

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

const (
	// DockerMirror is de registry-mirror die ClusterForge zet.
	DockerMirror = "https://mirror.gcr.io"
	// DockerMirrorHost is de naam voor de firewall.
	DockerMirrorHost = "mirror.gcr.io"
	// DockerDaemonJSON is het configbestand van Docker.
	DockerDaemonJSON = "/etc/docker/daemon.json"
	// DockerMirrorTitle is de titel van de stap.
	DockerMirrorTitle = "Docker: registry-mirror " + DockerMirrorHost
)

// DockerMirrorScript voegt DockerMirror samen in daemon.json: andere
// instellingen en mirrors blijven, vooraf een kopie, met dockerd --validate
// waar Docker dat kent. registry-mirrors geldt na een reload (SIGHUP), dus
// Docker herstart niet en de containers blijven draaien. Stond er nog geen
// herstart open (daemon.json niet nieuwer dan de start van dockerd), dan
// krijgt het bestand een tijd van vóór die start terug: anders denkt
// docker-subnetten dat Docker voor nieuwe adrespools moet herstarten.
const DockerMirrorScript = `set -u
f=` + DockerDaemonJSON + `
m=` + DockerMirror + `
if ! command -v dockerd >/dev/null 2>&1; then echo "geen Docker op deze node"; exit 0; fi
if [ -f "$f" ] && grep -qF -- "$m" "$f"; then echo "registry-mirror $m staat al in $f"; exit 0; fi
mkdir -p /etc/docker
pre=0; [ -f "$f" ] && pre=$(stat -c %Y "$f" 2>/dev/null || echo 0)
pid=$(pidof dockerd 2>/dev/null | awk '{print $1}')
started=0
if [ -n "$pid" ]; then
  et=$(ps -o etimes= -p "$pid" 2>/dev/null | tr -d ' ')
  [ -n "$et" ] && started=$(( $(date +%s) - et ))
fi
tmp=$(mktemp /etc/docker/.daemon.json.XXXXXX) || exit 1
cur=""; [ -f "$f" ] && cur=$(tr -d ' \t\r\n' < "$f")
if [ -z "$cur" ] || [ "$cur" = "{}" ]; then
  printf '{\n  "registry-mirrors": ["%s"]\n}\n' "$m" > "$tmp"
elif command -v python3 >/dev/null 2>&1; then
  python3 - "$f" "$m" "$tmp" <<'PY' || { rm -f "$tmp"; exit 1; }
import json, sys
f, m, out = sys.argv[1:4]
with open(f) as fh:
    d = json.load(fh)
if not isinstance(d, dict):
    sys.exit(f + " is geen JSON-object; niets aangepast")
l = d.get("registry-mirrors") or []
if not isinstance(l, list):
    sys.exit("registry-mirrors in " + f + " is geen lijst; niets aangepast")
if m not in l:
    l.append(m)
d["registry-mirrors"] = l
with open(out, "w") as fh:
    json.dump(d, fh, indent=2)
    fh.write("\n")
PY
elif command -v jq >/dev/null 2>&1; then
  jq --arg m "$m" 'if type != "object" then error("geen JSON-object") else .["registry-mirrors"] = (((.["registry-mirrors"] // []) - [$m]) + [$m]) end' "$f" > "$tmp" || { rm -f "$tmp"; exit 1; }
elif ! grep -q '"registry-mirrors"' "$f"; then
  sed '0,/{/s||{\n  "registry-mirrors": ["'"$m"'"],|' "$f" > "$tmp" || { rm -f "$tmp"; exit 1; }
else
  echo "$f heeft al registry-mirrors en python3/jq ontbreken: voeg $m met de hand toe"; rm -f "$tmp"; exit 1
fi
if dockerd --help 2>&1 | grep -q -- '--validate'; then
  if ! out=$(dockerd --validate --config-file "$tmp" 2>&1); then
    echo "dockerd keurt de nieuwe daemon.json af: $out"; rm -f "$tmp"; exit 1
  fi
fi
if [ -f "$f" ]; then
  b="$f.cf-$(date +%Y%m%d-%H%M%S).bak"
  cp -p "$f" "$b" && echo "kopie: $b"
  chmod --reference="$f" "$tmp" 2>/dev/null || chmod 0644 "$tmp"
else
  chmod 0644 "$tmp"
fi
mv -f "$tmp" "$f" || exit 1
echo "$f: registry-mirrors $m toegevoegd"
ls -1t "$f".cf-*.bak 2>/dev/null | tail -n +6 | xargs -r rm -f
if [ -n "$pid" ]; then
  systemctl reload docker 2>/dev/null || kill -HUP "$pid"
  echo "Docker herladen (geen herstart, containers blijven draaien)"
  if [ "$started" -gt 0 ] && [ "$pre" -le "$started" ]; then touch -d "@$((started - 5))" "$f"; fi
fi
`

// DockerMirrorStep is de stap die DockerMirrorScript uitvoert.
func DockerMirrorStep() Step {
	return Step{Step: protocol.Step{Command: &protocol.CommandStep{
		Run:    DockerMirrorScript,
		Unless: "! command -v dockerd >/dev/null 2>&1 || grep -qsF -- '" + DockerMirror + "' " + DockerDaemonJSON,
	}}, Title: DockerMirrorTitle}
}

var (
	// dockerWordRe: een stap die Docker gebruikt (docker, dockerd,
	// docker.io, docker-ce, docker compose, docker-compose).
	dockerWordRe = regexp.MustCompile(`\bdocker(d|\.io|-ce|-compose)?\b`)
	// dockerInstallRe: een stap die Docker installeert.
	dockerInstallRe = regexp.MustCompile(`(?s)(apt-get|apt)\s+install\b.*\b(docker\.io|docker-ce)\b|get\.docker\.com`)
)

// usesDocker zegt of een stap Docker installeert of gebruikt. De inhoud van
// een file-stap telt niet mee (een script dat Docker in een melding noemt),
// zijn pad wel.
func usesDocker(s Step) bool {
	switch {
	case s.Package != nil:
		return slices.ContainsFunc(s.Package.Names, isDockerPkg)
	case s.Command != nil:
		return dockerWordRe.MatchString(s.Command.Run)
	case s.Service != nil:
		return s.Service.Name == "docker"
	case s.File != nil:
		return strings.HasPrefix(s.File.Path, "/etc/docker/")
	}
	return false
}

func isDockerPkg(n string) bool { return n == "docker.io" || n == "docker-ce" }

func installsDocker(s Step) bool {
	switch {
	case s.Package != nil:
		return slices.ContainsFunc(s.Package.Names, isDockerPkg)
	case s.Command != nil:
		return dockerInstallRe.MatchString(s.Command.Run)
	}
	return false
}

func writesDaemonJSON(s Step) bool {
	switch {
	case s.File != nil:
		return s.File.Path == DockerDaemonJSON
	case s.Command != nil:
		return strings.Contains(s.Command.Run, DockerDaemonJSON)
	}
	return false
}

// withDockerMirror zet DockerMirrorStep in de stappen van een rol met
// Docker: na de installatie van Docker en na de laatste stap die
// daemon.json schrijft, en anders vóór de eerste stap die Docker gebruikt.
// Een file-stap voor daemon.json krijgt de mirror in zijn inhoud.
func withDockerMirror(steps []Step) []Step {
	first, at := -1, -1
	for i := range steps {
		s := &steps[i]
		if s.File != nil && s.File.Path == DockerDaemonJSON {
			if c, ok := mergeMirror(s.File.Content); ok {
				f := *s.File
				f.Content = c
				s.File = &f
			}
		}
		if s.Command != nil && s.Command.Run == DockerMirrorScript {
			return steps
		}
		if first < 0 && usesDocker(*s) {
			first = i
		}
		if installsDocker(*s) || writesDaemonJSON(*s) {
			at = i + 1
		}
	}
	if first < 0 {
		return steps
	}
	if at < 0 {
		at = first
	}
	return slices.Insert(steps, at, DockerMirrorStep())
}

// mergeMirror zet DockerMirror in de registry-mirrors van een daemon.json;
// ok is false als er niets te doen is of de inhoud geen JSON-object is.
func mergeMirror(content string) (string, bool) {
	doc := map[string]json.RawMessage{}
	if json.Unmarshal([]byte(content), &doc) != nil {
		return content, false
	}
	var l []string
	if raw, ok := doc["registry-mirrors"]; ok {
		if json.Unmarshal(raw, &l) != nil {
			return content, false
		}
	}
	if slices.Contains(l, DockerMirror) {
		return content, false
	}
	raw, _ := json.Marshal(append(l, DockerMirror))
	doc["registry-mirrors"] = raw
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return content, false
	}
	return string(out) + "\n", true
}

// roleUsesDocker zegt of de (nog niet ingevulde) stappen van een rol
// Docker installeren of gebruiken.
func roleUsesDocker(r Role) bool {
	for _, raw := range r.Steps {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		var s Step
		if p, ok := m["package"].(map[string]any); ok {
			if names, ok := p["names"].([]any); ok {
				for _, n := range names {
					if str, ok := n.(string); ok && isDockerPkg(str) {
						return true
					}
				}
			}
		}
		if c, ok := m["command"].(map[string]any); ok {
			run, _ := c["run"].(string)
			s.Command = &protocol.CommandStep{Run: run}
		}
		if sv, ok := m["service"].(map[string]any); ok {
			name, _ := sv["name"].(string)
			s.Service = &protocol.ServiceStep{Name: name}
		}
		if f, ok := m["file"].(map[string]any); ok {
			p, _ := f["path"].(string)
			s.File = &protocol.FileStep{Path: p}
		}
		if usesDocker(s) {
			return true
		}
	}
	return false
}

// withMirrorEgress geeft een network-blok met DockerMirrorHost erbij.
func withMirrorEgress(n *Network) *Network {
	out := Network{}
	if n != nil {
		out = *n
	}
	if slices.Contains(out.EgressFQDN, DockerMirrorHost) {
		return &out
	}
	out.EgressFQDN = append(slices.Clone(out.EgressFQDN), DockerMirrorHost)
	return &out
}
