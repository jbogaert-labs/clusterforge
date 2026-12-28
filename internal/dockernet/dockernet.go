// Package dockernet houdt de netwerken van Docker weg van het LAN (plugin
// docker-subnetten, bug 8/12).
//
// Op jbogaertmedia waren 172.17-31 op en gaf Docker het compose-netwerk
// cf-ondertitelaar_default het subnet 192.168.16.0/20. De node routeerde
// daarna 192.168.16.0-192.168.31.255 (VLAN 25, 30: domotica, HA, camera)
// via die bridge in plaats van via de gateway. De beheerder maakte het netwerk met
// de hand opnieuw als 10.203.16.0/24 en herstartte de GPU-helper.
// ClusterForge doet dat nu zelf, op elke node met Docker:
//   - /etc/docker/daemon.json krijgt default-address-pools buiten
//     192.168.0.0/16 (Pool, /24's). Alle andere instellingen blijven; een
//     bestaande pool buiten 192.168 ook. Vooraf een kopie, en met
//     dockerd --validate gecontroleerd waar Docker dat kent;
//   - de nieuwe pools gelden pas na een herstart van Docker. Die gebeurt
//     alleen waar ze veilig is: zonder draaiende containers, met
//     live-restore (de containers blijven draaien), of in het
//     updatevenster van het cluster (de containers die draaiden, start
//     ClusterForge daarna zelf weer). Anders wacht de herstart, met een
//     knop "Docker nu herstarten";
//   - een bridge-netwerk in 192.168.0.0/16 zonder containers (ook geen
//     gestopte) verwijdert ClusterForge;
//   - een bridge-netwerk in 192.168.0.0/16 met containers maakt ClusterForge
//     opnieuw met dezelfde naam, labels en opties in een vrij /24 uit Pool,
//     en hangt de containers er weer aan (met hun aliassen). Voor de
//     GPU-helpers van het mediaplatform doet platform-ctl.sh gpu dat, met
//     hun vaste subnet (Reserved). Komt een netwerk telkens terug in
//     192.168, dan stopt ClusterForge en geeft het een alarm;
//   - de standaardbridge docker0 in 192.168 (bip) past ClusterForge niet
//     aan; dat is een alarm;
//   - daemon.json krijgt registry-mirrors mirror.gcr.io erbij (8/12, zie
//     templates.DockerMirrorScript): een reload, geen herstart.
//
// Alles loopt via scripts in een run op de node: geen agentupdate.
package dockernet

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/dockerhost"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/freeze"
	"github.com/Jonasz1996/clusterforge/internal/noderun"
	"github.com/Jonasz1996/clusterforge/internal/planner"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/templates"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

var (
	// LAN is wat Docker nooit mag gebruiken: de VLAN's van het LAN.
	LAN = netip.MustParsePrefix("192.168.0.0/16")
	// Pool is de default-address-pool die ClusterForge zet, in /24's
	// (512 netwerken).
	Pool     = netip.MustParsePrefix("10.200.0.0/15")
	PoolSize = 24
	// Reserved is voor vaste subnetten (de GPU-helpers van het
	// mediaplatform); buiten Pool, zodat Docker ze nooit zelf uitdeelt.
	Reserved = netip.MustParsePrefix("10.203.0.0/16")
)

var (
	// Every is hoe vaak de lus kijkt.
	Every = 10 * time.Minute
	// MaxReplace: zo vaak per dag maakt ClusterForge hetzelfde netwerk
	// opnieuw; daarna een alarm.
	MaxReplace = 2
)

// SkipTrueNAS is de status van een TrueNAS-node.
const SkipTrueNAS = "niet van toepassing: TrueNAS beheert Docker zelf"

// ErrNotFound: geen node met Docker.
var ErrNotFound = errors.New("geen node met Docker")

// ErrInvalidMode: the mode is not auto or voorstel.
var ErrInvalidMode = errors.New("stand is auto of voorstel")

// Runner voert een script uit op een node.
type Runner interface {
	DoWith(ctx context.Context, log noderun.Log, ss noderun.StepState, nodeID uuid.UUID, spec protocol.RunSpec) (protocol.RunStatus, error)
}

// Hosts geeft de nodes met Docker.
type Hosts interface {
	Hosts(ctx context.Context) ([]dockerhost.Host, error)
}

// WindowFunc geeft het updatevenster van een node (zijn cluster of zijn
// omgeving).
type WindowFunc func(ctx context.Context, h dockerhost.Host) planner.Window

// Network is een bridge-netwerk van Docker.
type Network struct {
	Name    string   `json:"name"`
	ID      string   `json:"id"`
	Subnets []string `json:"subnets"`
	// Running is het aantal verbonden (draaiende) containers, All ook de
	// gestopte.
	Running int    `json:"running"`
	All     int    `json:"all"`
	Project string `json:"project,omitempty"`
}

// Conflict zegt of het netwerk in LAN valt.
func (n Network) Conflict() bool {
	for _, s := range n.Subnets {
		if p, err := netip.ParsePrefix(s); err == nil && p.Overlaps(LAN) {
			return true
		}
	}
	return false
}

// Measure is wat het statusscript leest.
type Measure struct {
	Docker bool `json:"docker"`
	// Active: dockerd antwoordt.
	Active      bool `json:"active"`
	LiveRestore bool `json:"live_restore"`
	Running     int  `json:"running"`
	// Started en Modified zijn unix-tijden: het starten van dockerd en de
	// laatste wijziging van daemon.json.
	Started  int64 `json:"started"`
	Modified int64 `json:"modified"`
	// DaemonJSON is /etc/docker/daemon.json (nil: bestaat niet).
	DaemonJSON []byte    `json:"-"`
	Networks   []Network `json:"networks"`
	// GPUFix: platform-ctl.sh kent de vaste subnetten van de GPU-helpers.
	GPUFix bool `json:"-"`
}

// Node is de stand van één node.
type Node struct {
	NodeID      uuid.UUID `json:"node_id"`
	Hostname    string    `json:"hostname"`
	Cluster     string    `json:"cluster,omitempty"`
	Online      bool      `json:"online"`
	Docker      bool      `json:"docker"`
	Active      bool      `json:"active"`
	LiveRestore bool      `json:"live_restore"`
	Running     int       `json:"running"`
	// PoolsOK: daemon.json heeft pools buiten 192.168.
	PoolsOK bool     `json:"pools_ok"`
	Pools   []string `json:"pools"`
	// RestartNeeded: daemon.json is gewijzigd na de start van Docker.
	RestartNeeded bool `json:"restart_needed"`
	// RestartAt is het volgende venster waarin ClusterForge herstart.
	RestartAt *time.Time `json:"restart_at,omitempty"`
	Window    string     `json:"window,omitempty"`
	// Conflicts zijn de bridge-netwerken die nog in 192.168 vallen.
	Conflicts  []Network  `json:"conflicts"`
	Networks   int        `json:"networks"`
	Alarm      string     `json:"alarm,omitempty"`
	Actions    []string   `json:"actions"`
	MeasuredAt *time.Time `json:"measured_at,omitempty"`
	Error      string     `json:"error,omitempty"`
	// Skipped: de plugin slaat deze node over, en waarom (TrueNAS).
	Skipped string `json:"skipped,omitempty"`
	// Proposals: what ClusterForge would change in proposal mode.
	Proposals []string `json:"proposals"`
}

// Modes: automatic applies the changes by itself; proposal ("voorstel")
// only measures and shows what it would change, until an administrator
// presses Apply for a node. A new installation starts with proposal;
// installations from before kept automatic (migration).
const (
	ModeAuto    = "auto"
	ModeSuggest = "voorstel"
)

// View is wat de pagina toont.
type View struct {
	Mode string `json:"mode"`
	// Held: in automatic mode a change freeze holds the changes back, and
	// until when. The nodes then show proposals, as in proposal mode.
	Held     string `json:"held,omitempty"`
	Nodes    []Node `json:"nodes"`
	LAN      string `json:"lan"`
	Pool     string `json:"pool"`
	PoolSize int    `json:"pool_size"`
	Reserved string `json:"reserved"`
	EveryMin int    `json:"every_minutes"`
}

// Notice is een aandachtspunt.
type Notice struct {
	Level string
	Text  string
}

type nodeState struct {
	m          *Measure
	measuredAt time.Time
	err        string
	alarm      string
	actions    []string
	proposals  []string
	hostname   string
	online     bool
	skipped    string
	// replaced telt per netwerknaam wanneer ClusterForge het opnieuw
	// maakte.
	replaced map[string][]time.Time
	// stuck: netwerken die telkens terugkomen in 192.168.
	stuck map[string]bool
}

// Service meet en herstelt.
type Service struct {
	// Pool stores the mode; without it the service runs in proposal mode.
	Pool   *pgxpool.Pool
	ev     *events.Writer
	log    *slog.Logger
	Run    Runner
	Hosts  Hosts
	Window WindowFunc
	Now    func() time.Time
	// Freeze holds the automatic round back during a change freeze (plugin
	// wijzigingsstop): it then only measures, as in proposal mode. The
	// buttons still work. The zero value holds nothing.
	Freeze freeze.Gate

	mu    sync.Mutex
	state map[uuid.UUID]*nodeState
	// refresh zorgt dat er maar één ronde tegelijk loopt.
	refresh sync.Mutex
}

func NewService(ev *events.Writer, log *slog.Logger, run Runner, hosts Hosts, window WindowFunc) *Service {
	return &Service{ev: ev, log: log, Run: run, Hosts: hosts, Window: window, Now: time.Now, state: map[uuid.UUID]*nodeState{}}
}

const (
	marker     = "CFDN "
	markerJSON = "CFDNJSON "
	markerNet  = "CFDNNET "
	markerInsp = "CFDNINSP "
	markerCtr  = "CFDNCTR "
	daemonPath = "/etc/docker/daemon.json"
	platformSh = "/usr/local/lib/clusterforge/platform-ctl.sh"
)

// StatusScript leest de stand; het verandert niets.
const StatusScript = `f=/etc/docker/daemon.json
if ! command -v dockerd >/dev/null 2>&1 && ! command -v docker >/dev/null 2>&1; then echo 'CFDN docker=0'; exit 0; fi
active=0; timeout 20 docker info >/dev/null 2>&1 && active=1
lr=false; running=0; started=0
if [ "$active" = 1 ]; then
  lr=$(timeout 20 docker info -f '{{.LiveRestoreEnabled}}' 2>/dev/null)
  running=$(timeout 20 docker ps -q 2>/dev/null | wc -l)
  pid=$(pidof dockerd 2>/dev/null | awk '{print $1}')
  if [ -n "$pid" ]; then
    et=$(ps -o etimes= -p "$pid" 2>/dev/null | tr -d ' ')
    [ -n "$et" ] && started=$(( $(date +%s) - et ))
  fi
  if [ "$started" = 0 ]; then
    ts=$(systemctl show -p ActiveEnterTimestamp --value docker 2>/dev/null)
    [ -n "$ts" ] && started=$(date -d "$ts" +%s 2>/dev/null || echo 0)
  fi
fi
mod=0; [ -f "$f" ] && mod=$(stat -c %Y "$f" 2>/dev/null || echo 0)
gpu=0; grep -qs GPU_SUBNET /usr/local/lib/clusterforge/platform-ctl.sh && gpu=1
echo "CFDN docker=1 active=$active live_restore=$lr running=$running started=$started modified=$mod gpufix=$gpu"
[ -f "$f" ] && echo "CFDNJSON $(base64 -w0 "$f")"
if [ "$active" = 1 ]; then
  nets=$(timeout 20 docker ps -a --format '{{.Networks}}' 2>/dev/null)
  for id in $(timeout 20 docker network ls -q --filter driver=bridge 2>/dev/null); do
    l=$(timeout 20 docker network inspect -f '{{.Name}}|{{.Id}}|{{range .IPAM.Config}}{{.Subnet}} {{end}}|{{len .Containers}}|{{with .Labels}}{{index . "com.docker.compose.project"}}{{end}}' "$id" 2>/dev/null) || continue
    # Ook gestopte en nooit gestarte containers tellen (op naam: de
    # filter network=<id> vindt die niet).
    all=$(echo "$nets" | tr ',' '\n' | grep -cxF -- "${l%%|*}")
    echo "CFDNNET $l|$all"
  done
fi
`

// Parse haalt de meting uit de uitvoer.
func Parse(lines []string) (Measure, bool) {
	var m Measure
	ok := false
	for _, l := range lines {
		switch {
		case strings.HasPrefix(l, markerJSON):
			b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(l[len(markerJSON):]))
			if err == nil {
				m.DaemonJSON = b
				if m.DaemonJSON == nil {
					m.DaemonJSON = []byte{}
				}
			}
		case strings.HasPrefix(l, markerNet):
			f := strings.Split(l[len(markerNet):], "|")
			if len(f) < 6 {
				continue
			}
			n := Network{Name: f[0], ID: f[1], Subnets: strings.Fields(f[2]), Project: f[4]}
			n.Running, _ = strconv.Atoi(strings.TrimSpace(f[3]))
			n.All, _ = strconv.Atoi(strings.TrimSpace(f[5]))
			n.All = max(n.All, n.Running)
			m.Networks = append(m.Networks, n)
		case strings.HasPrefix(l, marker):
			ok = true
			for _, kv := range strings.Fields(l[len(marker):]) {
				k, v, _ := strings.Cut(kv, "=")
				switch k {
				case "docker":
					m.Docker = v == "1"
				case "active":
					m.Active = v == "1"
				case "live_restore":
					m.LiveRestore = v == "true"
				case "running":
					m.Running, _ = strconv.Atoi(v)
				case "started":
					m.Started, _ = strconv.ParseInt(v, 10, 64)
				case "modified":
					m.Modified, _ = strconv.ParseInt(v, 10, 64)
				case "gpufix":
					m.GPUFix = v == "1"
				}
			}
		}
	}
	return m, ok
}

// Pools zijn de default-address-pools uit daemon.json.
type addrPool struct {
	Base string `json:"base"`
	Size int    `json:"size"`
}

// Merge zet default-address-pools buiten LAN in daemon.json en laat al de
// rest staan. Een pool buiten LAN blijft; staat er daarna geen meer, dan
// komt Pool erbij. changed is false als er niets te doen is. Een
// daemon.json die geen JSON-object is, raakt ClusterForge niet aan.
func Merge(cur []byte) (out []byte, pools []string, changed bool, err error) {
	doc := map[string]json.RawMessage{}
	if len(bytes.TrimSpace(cur)) > 0 {
		if err := json.Unmarshal(cur, &doc); err != nil {
			return nil, nil, false, fmt.Errorf("%s is geen geldig JSON-object: %v", daemonPath, err)
		}
	}
	var have []addrPool
	if raw, ok := doc["default-address-pools"]; ok {
		if err := json.Unmarshal(raw, &have); err != nil {
			return nil, nil, false, fmt.Errorf("default-address-pools in %s is ongeldig: %v", daemonPath, err)
		}
	}
	var keep []addrPool
	for _, p := range have {
		pr, err := netip.ParsePrefix(p.Base)
		if err != nil || pr.Overlaps(LAN) {
			continue
		}
		keep = append(keep, p)
	}
	if len(keep) == 0 {
		keep = []addrPool{{Base: Pool.String(), Size: PoolSize}}
	}
	for _, p := range keep {
		pools = append(pools, fmt.Sprintf("%s (/%d)", p.Base, p.Size))
	}
	if slices.Equal(keep, have) {
		return cur, pools, false, nil
	}
	raw, _ := json.Marshal(keep)
	doc["default-address-pools"] = raw
	out, err = json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, nil, false, err
	}
	return append(out, '\n'), pools, true, nil
}

// HasMirror zegt of daemon.json de registry-mirror van ClusterForge al
// heeft (templates.DockerMirror).
func HasMirror(cur []byte) bool {
	var doc struct {
		Mirrors []string `json:"registry-mirrors"`
	}
	if json.Unmarshal(cur, &doc) != nil {
		return false
	}
	return slices.Contains(doc.Mirrors, templates.DockerMirror)
}

// bipConflict zegt of daemon.json de standaardbridge (bip) in LAN zet.
func bipConflict(cur []byte) string {
	var doc struct {
		BIP string `json:"bip"`
	}
	if json.Unmarshal(cur, &doc) != nil || doc.BIP == "" {
		return ""
	}
	if p, err := netip.ParsePrefix(doc.BIP); err == nil && p.Overlaps(LAN) {
		return doc.BIP
	}
	return ""
}

func q(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// WriteScript zet daemon.json (met een kopie van de oude) zonder Docker te
// herstarten.
func WriteScript(content []byte) string {
	return `set -u
f=/etc/docker/daemon.json
tmp=$(mktemp /etc/docker/.daemon.json.XXXXXX 2>/dev/null) || { mkdir -p /etc/docker && tmp=$(mktemp /etc/docker/.daemon.json.XXXXXX); } || exit 1
echo ` + q(base64.StdEncoding.EncodeToString(content)) + ` | base64 -d > "$tmp" || { rm -f "$tmp"; exit 1; }
if command -v dockerd >/dev/null 2>&1 && dockerd --help 2>&1 | grep -q -- '--validate'; then
  if ! out=$(dockerd --validate --config-file "$tmp" 2>&1); then
    echo "dockerd keurt de nieuwe daemon.json af: $out"; rm -f "$tmp"; exit 1
  fi
fi
if [ -f "$f" ]; then
  cp -p "$f" "$f.cf-$(date +%Y%m%d-%H%M%S).bak" && echo "kopie: $f.cf-$(date +%Y%m%d-%H%M%S).bak"
  chmod --reference="$f" "$tmp" 2>/dev/null || chmod 0644 "$tmp"
else
  chmod 0644 "$tmp"
fi
mv -f "$tmp" "$f" && echo "$f bijgewerkt (default-address-pools); geldt na een herstart van Docker"
# Oude kopieën opruimen: de laatste 5 blijven.
ls -1t "$f".cf-*.bak 2>/dev/null | tail -n +6 | xargs -r rm -f
`
}

// RestartScript herstart Docker en start daarna de containers die draaiden
// en niet vanzelf terugkwamen.
const RestartScript = `set -u
ids=$(docker ps -q --no-trunc 2>/dev/null)
echo "Docker herstarten ($(echo "$ids" | grep -c . ) containers draaien)"
systemctl restart docker || exit 1
i=0
until timeout 10 docker info >/dev/null 2>&1; do
  i=$((i+1)); [ "$i" -ge 60 ] && { echo "Docker antwoordt niet na de herstart"; exit 1; }
  sleep 2
done
sleep 5
rc=0
for c in $ids; do
  [ "$(docker inspect -f '{{.State.Running}}' "$c" 2>/dev/null)" = true ] && continue
  if docker start "$c" >/dev/null 2>&1; then echo "container $(docker inspect -f '{{.Name}}' "$c") opnieuw gestart"; else echo "container $c start niet"; rc=1; fi
done
echo "Docker herstart"
exit $rc
`

// RemoveScript verwijdert een ongebruikt netwerk, als het nog altijd
// ongebruikt is.
func RemoveScript(n Network) string {
	return `set -u
n=` + q(n.Name) + `
if docker ps -a --format '{{.Networks}}' | tr ',' '\n' | grep -qxF -- "$n"; then echo "netwerk $n heeft weer containers; blijft"; exit 0; fi
docker network rm ` + q(n.ID) + ` >/dev/null && echo "netwerk $n (` + strings.Join(n.Subnets, " ") + `) verwijderd"
`
}

// InspectScript leest een netwerk en de netwerken van zijn containers.
func InspectScript(n Network) string {
	return `set -u
n=` + q(n.Name) + `
echo "CFDNINSP $(docker network inspect ` + q(n.ID) + ` | base64 -w0)"
for c in $(docker ps -a --no-trunc --format '{{.ID}} {{.Networks}}' | awk -v n="$n" '{k=split($2,a,","); for (i=1;i<=k;i++) if (a[i]==n) {print $1; break}}'); do
  echo "CFDNCTR $c $(docker inspect -f '{{json .NetworkSettings.Networks}}' "$c" | base64 -w0)"
done
`
}

type inspNet struct {
	Name       string            `json:"Name"`
	Driver     string            `json:"Driver"`
	EnableIPv6 bool              `json:"EnableIPv6"`
	Internal   bool              `json:"Internal"`
	Attachable bool              `json:"Attachable"`
	Options    map[string]string `json:"Options"`
	Labels     map[string]string `json:"Labels"`
	IPAM       struct {
		Driver string `json:"Driver"`
		Config []struct {
			Subnet  string `json:"Subnet"`
			Gateway string `json:"Gateway"`
		} `json:"Config"`
	} `json:"IPAM"`
}

type ctrNet struct {
	ID      string
	Aliases []string
}

// ParseInspect leest de uitvoer van InspectScript.
func ParseInspect(lines []string, name string) (inspNet, []ctrNet, error) {
	var nets []inspNet
	var ctrs []ctrNet
	for _, l := range lines {
		switch {
		case strings.HasPrefix(l, markerInsp):
			b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(l[len(markerInsp):]))
			if err != nil {
				return inspNet{}, nil, err
			}
			if err := json.Unmarshal(b, &nets); err != nil {
				return inspNet{}, nil, err
			}
		case strings.HasPrefix(l, markerCtr):
			f := strings.Fields(l[len(markerCtr):])
			if len(f) != 2 {
				continue
			}
			b, err := base64.StdEncoding.DecodeString(f[1])
			if err != nil {
				continue
			}
			var m map[string]struct {
				Aliases []string `json:"Aliases"`
			}
			if json.Unmarshal(b, &m) != nil {
				continue
			}
			c := ctrNet{ID: f[0]}
			if e, ok := m[name]; ok {
				for _, a := range e.Aliases {
					// Docker zet het korte id zelf.
					if a != "" && !strings.HasPrefix(c.ID, a) && !slices.Contains(c.Aliases, a) {
						c.Aliases = append(c.Aliases, a)
					}
				}
			}
			ctrs = append(ctrs, c)
		}
	}
	if len(nets) != 1 {
		return inspNet{}, nil, errors.New("netwerk niet gevonden")
	}
	return nets[0], ctrs, nil
}

// FreeSubnet kiest het hoogste vrije /24 uit Pool (Docker deelt van onder
// uit), dat met geen enkel bestaand netwerk overlapt.
func FreeSubnet(used []string) (netip.Prefix, error) {
	var taken []netip.Prefix
	for _, s := range used {
		if p, err := netip.ParsePrefix(s); err == nil {
			taken = append(taken, p.Masked())
		}
	}
	base := Pool.Masked().Addr().As4()
	n := 1 << (PoolSize - Pool.Bits())
	for i := n - 1; i >= 0; i-- {
		a := base
		v := uint32(a[0])<<24 | uint32(a[1])<<16 | uint32(a[2])<<8 | uint32(a[3])
		v += uint32(i) << (32 - PoolSize)
		p := netip.PrefixFrom(netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}), PoolSize)
		if !slices.ContainsFunc(taken, p.Overlaps) {
			return p, nil
		}
	}
	return netip.Prefix{}, errors.New("geen vrij subnet meer in " + Pool.String())
}

// ReplaceScript maakt het netwerk opnieuw in subnet, met dezelfde naam,
// labels en opties, en hangt de containers er weer aan. Lukt het nieuwe
// netwerk niet, dan komt het oude terug.
func ReplaceScript(n inspNet, ctrs []ctrNet, subnet netip.Prefix) string {
	create := func(sub string) string {
		args := []string{"docker", "network", "create", "--driver", "bridge"}
		if n.IPAM.Driver != "" && n.IPAM.Driver != "default" {
			args = append(args, "--ipam-driver", q(n.IPAM.Driver))
		}
		args = append(args, "--subnet", q(sub))
		if n.EnableIPv6 {
			args = append(args, "--ipv6")
			for _, c := range n.IPAM.Config {
				if p, err := netip.ParsePrefix(c.Subnet); err == nil && p.Addr().Is6() {
					args = append(args, "--subnet", q(c.Subnet))
				}
			}
		}
		if n.Internal {
			args = append(args, "--internal")
		}
		if n.Attachable {
			args = append(args, "--attachable")
		}
		for _, k := range sortedKeys(n.Labels) {
			args = append(args, "--label", q(k+"="+n.Labels[k]))
		}
		for _, k := range sortedKeys(n.Options) {
			args = append(args, "--opt", q(k+"="+n.Options[k]))
		}
		return strings.Join(append(args, q(n.Name)), " ")
	}
	var old string
	for _, c := range n.IPAM.Config {
		if p, err := netip.ParsePrefix(c.Subnet); err == nil && p.Addr().Is4() {
			old = c.Subnet
			break
		}
	}
	var b strings.Builder
	b.WriteString("set -u\nn=" + q(n.Name) + "\nrc=0\n")
	b.WriteString(`echo "netwerk $n opnieuw maken: ` + old + ` -> ` + subnet.String() + `"` + "\n")
	for _, c := range ctrs {
		b.WriteString("docker network disconnect -f \"$n\" " + q(c.ID) + " || true\n")
	}
	b.WriteString("if ! docker network rm \"$n\" >/dev/null; then echo \"netwerk $n verwijderen lukt niet\"; rc=1\n")
	b.WriteString("elif ! " + create(subnet.String()) + " >/dev/null; then\n")
	b.WriteString("  echo \"nieuw netwerk lukt niet; het oude ($n, " + old + ") komt terug\"; rc=1\n")
	if old != "" {
		b.WriteString("  " + create(old) + " >/dev/null || echo \"ook het oude netwerk lukt niet\"\n")
	}
	b.WriteString("fi\n")
	for _, c := range ctrs {
		args := []string{"docker", "network", "connect"}
		for _, a := range c.Aliases {
			args = append(args, "--alias", q(a))
		}
		args = append(args, "\"$n\"", q(c.ID))
		b.WriteString(strings.Join(args, " ") + " || { echo \"container " + c.ID[:min(12, len(c.ID))] + " weer verbinden lukt niet\"; rc=1; }\n")
	}
	b.WriteString("[ \"$rc\" = 0 ] && echo \"netwerk $n staat nu in " + subnet.String() + "\"\nexit $rc\n")
	return b.String()
}

// GPUScript laat platform-ctl.sh de GPU-helpers opnieuw zetten (met hun
// vaste subnet).
const GPUScript = `/usr/local/lib/clusterforge/platform-ctl.sh gpu`

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

type capture struct{ lines []string }

func (c *capture) Logf(format string, args ...any) {
	c.lines = append(c.lines, strings.Split(strings.TrimRight(fmt.Sprintf(format, args...), "\n"), "\n")...)
}
func (c *capture) Flush(context.Context) error { return nil }

type memState struct{ b []byte }

func (m *memState) State(v any) bool {
	if m.b == nil {
		return false
	}
	return json.Unmarshal(m.b, v) == nil
}

func (m *memState) SetState(_ context.Context, v any) error {
	b, err := json.Marshal(v)
	m.b = b
	return err
}

func (s *Service) script(ctx context.Context, node uuid.UUID, title, script string, timeout int) ([]string, error) {
	if s.Run == nil {
		return nil, errors.New("geen runner")
	}
	c := &capture{}
	spec := protocol.RunSpec{ID: "cf-dockernet-" + uuid.NewString(), Kind: protocol.RunScript, Title: title, Script: script, TimeoutSeconds: timeout}
	res, err := s.Run.DoWith(ctx, c, &memState{}, node, spec)
	if err != nil {
		return c.lines, err
	}
	if res.State != protocol.RunOK {
		return c.lines, fmt.Errorf("%s: %s%s", title, noderun.Describe(res), tail(c.lines))
	}
	return c.lines, nil
}

func tail(lines []string) string {
	var keep []string
	for _, l := range lines {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "CFDN") {
			keep = append(keep, l)
		}
	}
	if len(keep) == 0 {
		return ""
	}
	return ": " + strings.Join(keep[max(0, len(keep)-3):], "; ")
}

// gpuProjects zijn de compose-projecten van de GPU-helpers van het
// mediaplatform; platform-ctl.sh gpu geeft ze een vast subnet.
var gpuProjects = map[string]bool{"cf-upscaler": true, "cf-ondertitelaar": true}

// restartNeeded: daemon.json is na de start van Docker gewijzigd.
func restartNeeded(m Measure) bool {
	return m.Active && m.Modified > 0 && m.Started > 0 && m.Modified > m.Started
}

// poolsOK: daemon.json heeft al pools buiten 192.168 (dan heeft een
// herstart zin).
func poolsOK(cur []byte) bool {
	_, _, changed, err := Merge(cur)
	return err == nil && !changed
}

// SafeRestart zegt of Docker nu mag herstarten, en waarom.
func SafeRestart(m Measure, inWindow bool) (bool, string) {
	switch {
	case m.Running == 0:
		return true, "er draaien geen containers"
	case m.LiveRestore:
		return true, "live-restore staat aan: de containers blijven draaien"
	case inWindow:
		return true, "in het updatevenster"
	}
	return false, ""
}

// Refresh kijkt alle nodes (of één) na en herstelt wat veilig kan; in
// proposal mode only measures.
func (s *Service) Refresh(ctx context.Context, only *uuid.UUID) error {
	s.refresh.Lock()
	defer s.refresh.Unlock()
	hosts, err := s.Hosts.Hosts(ctx)
	if err != nil {
		return err
	}
	apply := s.Mode(ctx) == ModeAuto
	for _, h := range hosts {
		if only != nil && h.NodeID != *only {
			continue
		}
		s.check(ctx, h, false, apply, true)
	}
	return nil
}

// pending says whether an automatic round would change something on a node.
func pending(m Measure) bool {
	if !m.Docker {
		return false
	}
	_, _, changed, merr := Merge(m.DaemonJSON)
	if merr == nil && (changed || !HasMirror(m.DaemonJSON) || (m.Active && restartNeeded(m) && poolsOK(m.DaemonJSON))) {
		return true
	}
	return slices.ContainsFunc(m.Networks, func(n Network) bool { return n.Conflict() && n.Name != "bridge" })
}

// Proposals says in words what an automatic round would change on a node.
func Proposals(m Measure) []string {
	var out []string
	if !m.Docker {
		return nil
	}
	_, _, changed, merr := Merge(m.DaemonJSON)
	switch {
	case merr != nil:
		out = append(out, "daemon.json is niet te lezen: "+merr.Error())
	case changed:
		out = append(out, "daemon.json: default-address-pools "+Pool.String()+" erbij (de rest blijft)")
	}
	if merr == nil && !HasMirror(m.DaemonJSON) {
		out = append(out, "daemon.json: registry-mirrors "+templates.DockerMirror+" erbij (reload, geen herstart)")
	}
	if m.Active && (changed || (restartNeeded(m) && poolsOK(m.DaemonJSON))) {
		out = append(out, "Docker herstarten zodra dat veilig is (geen containers, live-restore of het updatevenster)")
	}
	for _, n := range m.Networks {
		if !n.Conflict() || n.Name == "bridge" {
			continue
		}
		if n.All == 0 {
			out = append(out, fmt.Sprintf("ongebruikt netwerk %s (%s) verwijderen", n.Name, strings.Join(n.Subnets, " ")))
		} else {
			out = append(out, fmt.Sprintf("netwerk %s (%s) opnieuw maken in een vrij subnet uit %s", n.Name, strings.Join(n.Subnets, " "), Pool))
		}
	}
	return out
}

// Mode reads the mode; without a stored choice it is proposal.
func (s *Service) Mode(ctx context.Context) string {
	if s.Pool == nil {
		return ModeSuggest
	}
	var mode string
	err := s.Pool.QueryRow(ctx, `SELECT mode FROM dockernet_settings`).Scan(&mode)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			s.log.Warn("docker-subnetten: stand lezen", "err", err)
		}
		return ModeSuggest
	}
	return mode
}

// SetMode stores the mode (admin).
func (s *Service) SetMode(ctx context.Context, actor events.Actor, mode string) error {
	if mode != ModeAuto && mode != ModeSuggest {
		return ErrInvalidMode
	}
	if s.Pool == nil {
		return errors.New("geen database")
	}
	var by *uuid.UUID
	if id, err := uuid.Parse(actor.ID); err == nil && actor.Type == store.ActorTypeUser {
		by = &id
	}
	if _, err := s.Pool.Exec(ctx, `INSERT INTO dockernet_settings (id, mode, updated_by, updated_at) VALUES (true, $1, $2, now())
		ON CONFLICT (id) DO UPDATE SET mode = EXCLUDED.mode, updated_by = EXCLUDED.updated_by, updated_at = now()`, mode, by); err != nil {
		return err
	}
	if s.ev != nil {
		_ = s.ev.Write(ctx, nil, events.Event{Actor: actor, SubjectType: "settings", SubjectID: "docker-subnets", Action: "dockernet.mode_changed", Payload: map[string]any{"mode": mode}})
	}
	return nil
}

// Apply applies the proposals on one node now (button), in the background.
func (s *Service) Apply(ctx context.Context, actor events.Actor, node uuid.UUID) error {
	h, err := s.host(ctx, node)
	if err != nil {
		return err
	}
	if s.ev != nil {
		_ = s.ev.Write(ctx, nil, events.Event{Actor: actor, SubjectType: "node", SubjectID: node.String(), Action: "dockernet.apply_requested", Payload: map[string]any{"hostname": h.Hostname}})
	}
	go func() {
		bctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Minute)
		defer cancel()
		s.refresh.Lock()
		defer s.refresh.Unlock()
		s.check(bctx, h, false, true, false)
	}()
	return nil
}

func (s *Service) st(h dockerhost.Host) *nodeState {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.state[h.NodeID]
	if st == nil {
		st = &nodeState{replaced: map[string][]time.Time{}, stuck: map[string]bool{}}
		s.state[h.NodeID] = st
	}
	st.hostname, st.online = h.Hostname, h.Online
	return st
}

func (s *Service) measure(ctx context.Context, h dockerhost.Host) (Measure, error) {
	lines, err := s.script(ctx, h.NodeID, "docker-subnetten", StatusScript, 180)
	if err != nil {
		return Measure{}, err
	}
	m, ok := Parse(lines)
	if !ok {
		return Measure{}, errors.New("geen meting van de node")
	}
	return m, nil
}

// check meet één node en herstelt; forceRestart herstart Docker ook buiten
// het venster (knop). Without apply (proposal mode) it only measures and
// records what it would change. round: this is the automatic round, which a
// change freeze holds back; a button is not.
func (s *Service) check(ctx context.Context, h dockerhost.Host, forceRestart, apply, round bool) {
	st := s.st(h)
	// TrueNAS (8/12): Docker en daemon.json zijn van TrueNAS zelf (Apps,
	// alleen-lezen rootfs, de middleware schrijft daemon.json terug), en de
	// agent staat er niet in /usr/local/bin. Niets meten of aanpassen.
	if h.TrueNAS {
		s.mu.Lock()
		st.err, st.alarm, st.skipped = "", "", SkipTrueNAS
		s.mu.Unlock()
		return
	}
	if !h.Online {
		s.mu.Lock()
		st.err = "agent niet verbonden"
		s.mu.Unlock()
		return
	}
	m, err := s.measure(ctx, h)
	if err != nil {
		s.mu.Lock()
		st.err = err.Error()
		s.mu.Unlock()
		return
	}
	var actions, errs, proposals []string
	now := s.Now()
	if apply && round && pending(m) && s.Freeze.Hold(ctx, h.Hostname) != "" {
		apply = false
	}
	if m.Docker && !apply {
		proposals = Proposals(m)
	}
	if m.Docker && apply {
		// 1. daemon.json
		out, _, changed, merr := Merge(m.DaemonJSON)
		written := false
		switch {
		case merr != nil:
			errs = append(errs, merr.Error())
		case changed:
			if _, werr := s.script(ctx, h.NodeID, "daemon.json: default-address-pools", WriteScript(out), 120); werr != nil {
				errs = append(errs, werr.Error())
				s.event(ctx, h, "dockernet.daemon_json_failed", map[string]any{"error": werr.Error()})
			} else {
				actions = append(actions, "daemon.json: default-address-pools "+Pool.String())
				s.event(ctx, h, "dockernet.daemon_json_updated", map[string]any{"pool": Pool.String(), "size": PoolSize})
				m.DaemonJSON = out
				m.Modified = now.Unix()
				written = true
			}
		}
		// 1b. registry-mirror (8/12): Docker haalt images via
		// mirror.gcr.io in plaats van de roterende AWS-adressen van Docker
		// Hub. Samenvoegen met de rest van daemon.json, en een reload in
		// plaats van een herstart (zelfde script als de templates).
		if merr == nil && !HasMirror(m.DaemonJSON) {
			if _, werr := s.script(ctx, h.NodeID, templates.DockerMirrorTitle, templates.DockerMirrorScript, 120); werr != nil {
				errs = append(errs, werr.Error())
				s.event(ctx, h, "dockernet.mirror_failed", map[string]any{"error": werr.Error(), "mirror": templates.DockerMirror})
			} else {
				actions = append(actions, "daemon.json: registry-mirrors "+templates.DockerMirror)
				s.event(ctx, h, "dockernet.mirror_set", map[string]any{"mirror": templates.DockerMirror})
			}
		}
		// 2. herstart, alleen waar veilig
		if m.Active && (written || (restartNeeded(m) && poolsOK(m.DaemonJSON))) {
			in := s.inWindow(ctx, h, now)
			ok, why := SafeRestart(m, in)
			if forceRestart {
				ok, why = true, "Docker nu herstarten (knop)"
			}
			if ok {
				if _, rerr := s.script(ctx, h.NodeID, "Docker herstarten (nieuwe subnetten)", RestartScript, 600); rerr != nil {
					errs = append(errs, rerr.Error())
					s.event(ctx, h, "dockernet.restart_failed", map[string]any{"error": rerr.Error(), "reason": why})
				} else {
					actions = append(actions, "Docker herstart: "+why)
					s.event(ctx, h, "dockernet.docker_restarted", map[string]any{"reason": why, "running": m.Running})
				}
			}
		}
		// 3. netwerken in 192.168
		used := []string{Reserved.String()}
		for _, n := range m.Networks {
			used = append(used, n.Subnets...)
		}
		for _, n := range m.Networks {
			if !n.Conflict() {
				continue
			}
			if n.Name == "bridge" {
				// docker0: bip, niet automatisch.
				continue
			}
			if st.stuck[n.Name] {
				continue
			}
			switch {
			case n.All == 0:
				if _, rerr := s.script(ctx, h.NodeID, "ongebruikt netwerk "+n.Name+" opruimen", RemoveScript(n), 120); rerr != nil {
					errs = append(errs, rerr.Error())
				} else {
					actions = append(actions, fmt.Sprintf("netwerk %s (%s) verwijderd", n.Name, strings.Join(n.Subnets, " ")))
					s.event(ctx, h, "dockernet.network_removed", map[string]any{"network": n.Name, "subnets": n.Subnets})
				}
			case s.tooOften(st, n.Name, now):
				s.mu.Lock()
				st.stuck[n.Name] = true
				s.mu.Unlock()
				s.event(ctx, h, "dockernet.network_stuck", map[string]any{"network": n.Name, "subnets": n.Subnets, "project": n.Project})
			case gpuProjects[n.Project] && m.GPUFix:
				if _, rerr := s.script(ctx, h.NodeID, "GPU-helper "+n.Project+" met vast subnet", GPUScript, 1800); rerr != nil {
					errs = append(errs, rerr.Error())
					s.event(ctx, h, "dockernet.network_failed", map[string]any{"network": n.Name, "error": rerr.Error()})
				} else {
					s.noteReplace(st, n.Name, now)
					actions = append(actions, fmt.Sprintf("GPU-helper %s opnieuw gezet met vast subnet (platform-ctl.sh gpu)", n.Project))
					s.event(ctx, h, "dockernet.network_replaced", map[string]any{"network": n.Name, "old": n.Subnets, "via": "platform-ctl.sh gpu"})
				}
			default:
				sub, ferr := FreeSubnet(used)
				if ferr != nil {
					errs = append(errs, ferr.Error())
					continue
				}
				if rerr := s.replace(ctx, h, n, sub); rerr != nil {
					errs = append(errs, rerr.Error())
					s.event(ctx, h, "dockernet.network_failed", map[string]any{"network": n.Name, "error": rerr.Error()})
					continue
				}
				used = append(used, sub.String())
				s.noteReplace(st, n.Name, now)
				actions = append(actions, fmt.Sprintf("netwerk %s van %s naar %s", n.Name, strings.Join(n.Subnets, " "), sub))
				s.event(ctx, h, "dockernet.network_replaced", map[string]any{"network": n.Name, "old": n.Subnets, "new": sub.String(), "containers": n.All})
			}
		}
		// Opnieuw meten na een wijziging: de pagina toont de stand van nu.
		if len(actions) > 0 {
			if m2, err := s.measure(ctx, h); err == nil {
				m = m2
			}
		}
	}
	alarm := s.alarmFor(st, m)
	s.mu.Lock()
	was := st.alarm
	st.m, st.measuredAt, st.alarm = &m, now, alarm
	if len(actions) > 0 {
		st.actions = append(actions, st.actions...)[:min(10, len(actions)+len(st.actions))]
	}
	st.proposals = proposals
	st.err = strings.Join(errs, "; ")
	s.mu.Unlock()
	switch {
	case alarm != "" && was == "":
		s.event(ctx, h, "dockernet.conflict_alarm", map[string]any{"reason": alarm})
	case alarm == "" && was != "":
		s.event(ctx, h, "dockernet.conflict_resolved", map[string]any{})
	}
}

func (s *Service) replace(ctx context.Context, h dockerhost.Host, n Network, sub netip.Prefix) error {
	lines, err := s.script(ctx, h.NodeID, "netwerk "+n.Name+" lezen", InspectScript(n), 120)
	if err != nil {
		return err
	}
	in, ctrs, err := ParseInspect(lines, n.Name)
	if err != nil {
		return fmt.Errorf("netwerk %s lezen: %w", n.Name, err)
	}
	if in.Driver != "bridge" {
		return nil
	}
	_, err = s.script(ctx, h.NodeID, "netwerk "+n.Name+" opnieuw maken in "+sub.String(), ReplaceScript(in, ctrs, sub), 300)
	return err
}

func (s *Service) noteReplace(st *nodeState, name string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st.replaced[name] = append(st.replaced[name], now)
}

// tooOften: het netwerk werd vandaag al MaxReplace keer opnieuw gemaakt en
// staat weer in 192.168 (een vast subnet in een compose-bestand?).
func (s *Service) tooOften(st *nodeState, name string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	var keep []time.Time
	for _, t := range st.replaced[name] {
		if now.Sub(t) < 24*time.Hour {
			keep = append(keep, t)
		}
	}
	st.replaced[name] = keep
	return len(keep) >= MaxReplace
}

func (s *Service) alarmFor(st *nodeState, m Measure) string {
	var why []string
	for _, n := range m.Networks {
		if !n.Conflict() {
			continue
		}
		s.mu.Lock()
		stuck := st.stuck[n.Name]
		s.mu.Unlock()
		switch {
		case n.Name == "bridge":
			why = append(why, fmt.Sprintf("docker0 staat in %s (bip in daemon.json); pas bip met de hand aan", strings.Join(n.Subnets, " ")))
		case stuck:
			why = append(why, fmt.Sprintf("netwerk %s komt telkens terug in %s (vast subnet in het compose-bestand?)", n.Name, strings.Join(n.Subnets, " ")))
		default:
			why = append(why, fmt.Sprintf("netwerk %s staat in %s", n.Name, strings.Join(n.Subnets, " ")))
		}
	}
	if b := bipConflict(m.DaemonJSON); b != "" && !slices.ContainsFunc(m.Networks, func(n Network) bool { return n.Name == "bridge" && n.Conflict() }) {
		why = append(why, "bip "+b+" in daemon.json valt in 192.168")
	}
	return strings.Join(why, "; ")
}

func (s *Service) inWindow(ctx context.Context, h dockerhost.Host, now time.Time) bool {
	w := s.window(ctx, h)
	start, end := w.Next(now)
	return !start.IsZero() && !now.Before(start) && now.Before(end)
}

func (s *Service) window(ctx context.Context, h dockerhost.Host) planner.Window {
	if s.Window == nil {
		return planner.DefaultWindow
	}
	return s.Window(ctx, h)
}

func (s *Service) event(ctx context.Context, h dockerhost.Host, action string, payload map[string]any) {
	if s.ev == nil {
		return
	}
	payload["hostname"] = h.Hostname
	if err := s.ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "node", SubjectID: h.NodeID.String(), Action: action, Payload: payload}); err != nil {
		s.log.Warn("docker-subnetten: logboek", "err", err)
	}
}

// Watch kijkt om de Every.
func (s *Service) Watch(ctx context.Context) {
	t := time.NewTimer(3 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if err := s.Refresh(ctx, nil); err != nil && ctx.Err() == nil {
			s.log.Warn("docker-subnetten nakijken", "err", err)
		}
		t.Reset(Every)
	}
}

// View geeft de stand van alle nodes met Docker.
func (s *Service) View(ctx context.Context) (View, error) {
	hosts, err := s.Hosts.Hosts(ctx)
	if err != nil {
		return View{}, err
	}
	v := View{Mode: s.Mode(ctx), Nodes: []Node{}, LAN: LAN.String(), Pool: Pool.String(), PoolSize: PoolSize, Reserved: Reserved.String(), EveryMin: int(Every / time.Minute)}
	if v.Mode == ModeAuto {
		v.Held = s.Freeze.Reason(ctx)
	}
	now := s.Now()
	for _, h := range hosts {
		out := Node{NodeID: h.NodeID, Hostname: h.Hostname, Cluster: h.Cluster, Online: h.Online, Conflicts: []Network{}, Actions: []string{}, Pools: []string{}, Proposals: []string{}}
		if h.TrueNAS {
			// Ook zonder controle: geen "nog niet nagekeken" of oude fout.
			out.Skipped = SkipTrueNAS
			v.Nodes = append(v.Nodes, out)
			continue
		}
		s.mu.Lock()
		st := s.state[h.NodeID]
		if st != nil {
			if st.m != nil {
				m := *st.m
				t := st.measuredAt
				out.MeasuredAt = &t
				out.Docker, out.Active, out.LiveRestore, out.Running = m.Docker, m.Active, m.LiveRestore, m.Running
				out.Networks = len(m.Networks)
				if _, pools, changed, err := Merge(m.DaemonJSON); err == nil {
					out.PoolsOK, out.Pools = !changed, pools
				}
				out.RestartNeeded = restartNeeded(m) && out.PoolsOK

				for _, n := range m.Networks {
					if n.Conflict() {
						out.Conflicts = append(out.Conflicts, n)
					}
				}
			}
			out.Alarm, out.Error = st.alarm, st.err
			out.Actions = append(out.Actions, st.actions...)
			out.Proposals = append(out.Proposals, st.proposals...)
		}
		s.mu.Unlock()
		if out.RestartNeeded && v.Held == "" {
			// Het venster alleen lezen waar het telt (het beleid komt uit de
			// database).
			w := s.window(ctx, h)
			out.Window = w.String()
			if start, _ := w.Next(now); !start.IsZero() {
				out.RestartAt = &start
			}
		}
		v.Nodes = append(v.Nodes, out)
	}
	sort.Slice(v.Nodes, func(i, j int) bool {
		if v.Nodes[i].Cluster != v.Nodes[j].Cluster {
			return v.Nodes[i].Cluster < v.Nodes[j].Cluster
		}
		return v.Nodes[i].Hostname < v.Nodes[j].Hostname
	})
	return v, nil
}

func (s *Service) host(ctx context.Context, node uuid.UUID) (dockerhost.Host, error) {
	hosts, err := s.Hosts.Hosts(ctx)
	if err != nil {
		return dockerhost.Host{}, err
	}
	i := slices.IndexFunc(hosts, func(h dockerhost.Host) bool { return h.NodeID == node })
	if i < 0 {
		return dockerhost.Host{}, ErrNotFound
	}
	return hosts[i], nil
}

// Restart herstart Docker op een node nu (knop), op de achtergrond.
func (s *Service) Restart(ctx context.Context, actor events.Actor, node uuid.UUID) error {
	h, err := s.host(ctx, node)
	if err != nil {
		return err
	}
	if s.ev != nil {
		_ = s.ev.Write(ctx, nil, events.Event{Actor: actor, SubjectType: "node", SubjectID: node.String(), Action: "dockernet.restart_requested", Payload: map[string]any{"hostname": h.Hostname}})
	}
	go func() {
		bctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Minute)
		defer cancel()
		s.refresh.Lock()
		defer s.refresh.Unlock()
		s.check(bctx, h, true, true, false)
	}()
	return nil
}

// Check kijkt één node of alle nodes (node nil) meteen na, op de
// achtergrond.
func (s *Service) Check(ctx context.Context, node *uuid.UUID) error {
	if node != nil {
		if _, err := s.host(ctx, *node); err != nil {
			return err
		}
	}
	go func() {
		bctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Minute)
		defer cancel()
		if err := s.Refresh(bctx, node); err != nil {
			s.log.Warn("docker-subnetten nakijken", "err", err)
		}
	}()
	return nil
}

// Notices zijn de aandachtspunten.
func (s *Service) Notices(ctx context.Context) []Notice {
	v, err := s.View(ctx)
	if err != nil {
		return nil
	}
	var out []Notice
	for _, n := range v.Nodes {
		switch {
		case n.Alarm != "":
			out = append(out, Notice{Level: "crit", Text: n.Hostname + ": " + n.Alarm})
		case n.RestartNeeded:
			when := ""
			if n.RestartAt != nil {
				when = " (gepland " + n.RestartAt.In(time.Local).Format("02/01 15:04") + ")"
			}
			out = append(out, Notice{Level: "warn", Text: n.Hostname + ": Docker moet herstarten voor de nieuwe subnetten" + when})
		case n.Error != "":
			out = append(out, Notice{Level: "warn", Text: n.Hostname + ": " + n.Error})
		}
	}
	return out
}
