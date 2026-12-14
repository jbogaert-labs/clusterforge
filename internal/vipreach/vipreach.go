// Package vipreach is de plugin vip-bereik (incident 13/12, media-VIP
// onbereikbaar na failover). Na de overname van het VIP 192.168.10.145 hield
// OPNsense de MAC van de vorige houder in zijn ARP-tabel. Binnen VLAN 10 was
// alles gezond, maar vanuit andere VLAN's kwam alleen ping door: TCP strandde
// op de oude houder (ip_forward door Docker, FORWARD-policy DROP).
//
// Elke minuut vraagt de server (in een ander VLAN dan de meeste clusters)
// elk VIP op via TCP. De poorten die ooit antwoordden, zijn de maatstaf; een
// VIP dat de server nooit bereikte (firewall), telt niet mee. Antwoordt het
// twee keer na elkaar niet, dan kijkt de agent op de VIP-houder of het VIP
// daar staat en lokaal antwoordt. Zo ja, dan stuurt die node een gratuitous
// ARP (en installeert arping als het ontbreekt). Helpt dat, dan is het
// opgelost (melding info); helpt het niet, dan is het een alarm tot het VIP
// van buiten weer antwoordt.
//
// Daarnaast zet de plugin elke 6 uur iputils-arping op elke node van een
// cluster met een VIP, ook buiten de templates.
package vipreach

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/noderun"
	"github.com/Jonasz1996/clusterforge/internal/status"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Plugin is de sleutel in de catalogus van de plugins.
const Plugin = "vip-bereik"

// Events van de plugin.
const (
	EventGARPFixed   = "vipreach.garp_fixed"
	EventUnreachable = "vipreach.unreachable"
	EventReachable   = "vipreach.reachable"
	EventArping      = "vipreach.arping_installed"
)

// Actions zijn de events die een melding geven.
var Actions = []string{EventGARPFixed, EventUnreachable, EventReachable}

var (
	// Ports zijn de TCP-poorten die de server op elk VIP probeert.
	Ports = []int{80, 443, 5432, 3306, 8080, 22}
	// Every: zo vaak worden de VIP's opgevraagd.
	Every = time.Minute
	// DialTimeout per poort.
	DialTimeout = 3 * time.Second
	// FailsBeforeAction: zoveel rondes na elkaar onbereikbaar voor de
	// agent kijkt en een GARP stuurt.
	FailsBeforeAction = 2
	// GARPGap: hoogstens één GARP per VIP in deze tijd.
	GARPGap = 5 * time.Minute
	// RecheckAfter: zo lang na de GARP opnieuw opvragen.
	RecheckAfter = 3 * time.Second
	// ArpingEvery: zo vaak arping op de VIP-nodes nakijken.
	ArpingEvery = 6 * time.Hour
)

// Runner voert een script uit op een node.
type Runner interface {
	DoWith(ctx context.Context, log noderun.Log, ss noderun.StepState, nodeID uuid.UUID, spec protocol.RunSpec) (protocol.RunStatus, error)
}

// Service is de plugin.
type Service struct {
	pool *pgxpool.Pool
	ev   *events.Writer
	log  *slog.Logger
	Run  Runner
	Now  func() time.Time
	// Dial opent een TCP-verbinding; nil gebruikt het netwerk.
	Dial func(ctx context.Context, addr string) error
	// Sleep wacht; nil gebruikt time.Sleep met de context.
	Sleep func(ctx context.Context, d time.Duration)

	mu    sync.Mutex
	state map[uuid.UUID]*vipState
	// emitted: de geschreven acties (voor de tests).
	emitted []string
}

type vipState struct {
	Address  string
	Learned  []int
	Fails    int
	Alarm    bool
	LastGARP time.Time
	LastOK   time.Time
	Note     string
}

// NewService maakt de plugin.
func NewService(pool *pgxpool.Pool, ev *events.Writer, log *slog.Logger, run Runner) *Service {
	return &Service{pool: pool, ev: ev, log: log, Run: run, Now: time.Now, state: map[uuid.UUID]*vipState{}}
}

// VIP is één VIP met zijn houder.
type VIP struct {
	ID        uuid.UUID
	ClusterID uuid.UUID
	Cluster   string
	Address   string
	Owner     *uuid.UUID
	Hostname  string
	Online    bool
}

func (s *Service) vips(ctx context.Context) ([]VIP, error) {
	rows, err := s.pool.Query(ctx, `
SELECT v.id, v.cluster_id, c.name, host(v.address), v.owner_node_id, coalesce(n.hostname, ''), a.last_seen_at
FROM vips v
JOIN clusters c ON c.id = v.cluster_id
LEFT JOIN nodes n ON n.id = v.owner_node_id
LEFT JOIN agents a ON a.node_id = n.id AND a.revoked_at IS NULL
ORDER BY c.name, v.address`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := s.Now()
	var out []VIP
	for rows.Next() {
		var v VIP
		var seen *time.Time
		if err := rows.Scan(&v.ID, &v.ClusterID, &v.Cluster, &v.Address, &v.Owner, &v.Hostname, &seen); err != nil {
			return nil, err
		}
		v.Online = seen != nil && now.Sub(*seen) < status.HeartbeatLate
		out = append(out, v)
	}
	return out, rows.Err()
}

// Loop vraagt om de Every alle VIP's op.
func (s *Service) Loop(ctx context.Context) {
	t := time.NewTimer(time.Minute)
	defer t.Stop()
	nextArping := s.Now().Add(5 * time.Minute)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if err := s.Check(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("vip-bereik", "err", err)
		}
		if !s.Now().Before(nextArping) {
			if err := s.EnsureArping(ctx); err != nil && ctx.Err() == nil {
				s.log.Warn("vip-bereik: arping", "err", err)
			}
			nextArping = s.Now().Add(ArpingEvery)
		}
		t.Reset(Every)
	}
}

// Check vraagt elk VIP één keer op.
func (s *Service) Check(ctx context.Context) error {
	vs, err := s.vips(ctx)
	if err != nil {
		return err
	}
	seen := map[uuid.UUID]bool{}
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for _, v := range vs {
		seen[v.ID] = true
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			s.checkVIP(ctx, v)
		}()
	}
	wg.Wait()
	s.mu.Lock()
	for id := range s.state {
		if !seen[id] {
			delete(s.state, id)
		}
	}
	s.mu.Unlock()
	return nil
}

// open geeft de poorten van ports die op het adres antwoorden.
func (s *Service) open(ctx context.Context, addr string, ports []int) []int {
	var mu sync.Mutex
	var out []int
	var wg sync.WaitGroup
	for _, p := range ports {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if s.dial(ctx, net.JoinHostPort(addr, strconv.Itoa(p))) == nil {
				mu.Lock()
				out = append(out, p)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	sort.Ints(out)
	return out
}

func (s *Service) dial(ctx context.Context, addr string) error {
	if s.Dial != nil {
		return s.Dial(ctx, addr)
	}
	ctx, cancel := context.WithTimeout(ctx, DialTimeout)
	defer cancel()
	var d net.Dialer
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	return c.Close()
}

func (s *Service) sleep(ctx context.Context, d time.Duration) {
	if s.Sleep != nil {
		s.Sleep(ctx, d)
		return
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

func (s *Service) get(v VIP) *vipState {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.state[v.ID]
	if st == nil || st.Address != v.Address {
		st = &vipState{Address: v.Address}
		s.state[v.ID] = st
	}
	return st
}

func (s *Service) checkVIP(ctx context.Context, v VIP) {
	st := s.get(v)
	s.mu.Lock()
	learned := slices.Clone(st.Learned)
	s.mu.Unlock()
	probe := learned
	if len(probe) == 0 {
		probe = Ports
	}
	open := s.open(ctx, v.Address, probe)
	now := s.Now()
	if len(open) > 0 {
		s.mu.Lock()
		for _, p := range open {
			if !slices.Contains(st.Learned, p) {
				st.Learned = append(st.Learned, p)
			}
		}
		sort.Ints(st.Learned)
		wasAlarm := st.Alarm
		st.Fails, st.Alarm, st.LastOK, st.Note = 0, false, now, ""
		s.mu.Unlock()
		if wasAlarm {
			s.event(ctx, v, EventReachable, map[string]any{"ports": portsText(open)})
		}
		return
	}
	if len(learned) == 0 {
		// Nooit bereikt vanaf de server (firewall of geen TCP-dienst):
		// daar zegt deze controle niets over.
		return
	}
	s.mu.Lock()
	st.Fails++
	fails, lastGARP, alarm := st.Fails, st.LastGARP, st.Alarm
	s.mu.Unlock()
	if fails < FailsBeforeAction || v.Owner == nil || !v.Online || s.Run == nil {
		return
	}
	garp := now.Sub(lastGARP) >= GARPGap
	if !garp && alarm {
		return
	}
	in, err := s.inside(ctx, *v.Owner, v.Address, learned, garp)
	if err != nil {
		s.log.Warn("vip-bereik: controle op de houder", "vip", v.Address, "node", v.Hostname, "err", err)
		return
	}
	s.mu.Lock()
	st.Note = in.Note()
	if in.GARP {
		st.LastGARP = now
	}
	s.mu.Unlock()
	if !in.Present || !in.Inside {
		// Het VIP staat niet (meer) op de houder, of de dienst zelf is plat:
		// geen ARP-probleem; daar zijn de andere controles voor.
		return
	}
	if in.GARP {
		s.sleep(ctx, RecheckAfter)
		if open := s.open(ctx, v.Address, learned); len(open) > 0 {
			s.mu.Lock()
			st.Fails, st.Alarm, st.LastOK = 0, false, s.Now()
			s.mu.Unlock()
			s.event(ctx, v, EventGARPFixed, map[string]any{"ports": portsText(open), "interface": in.Dev, "was_alarm": alarm})
			return
		}
	}
	if alarm {
		return
	}
	s.mu.Lock()
	st.Alarm = true
	s.mu.Unlock()
	p := map[string]any{"ports": portsText(learned), "inside_port": in.Port, "garp": in.GARP, "interface": in.Dev}
	if in.NoArping {
		p["no_arping"] = true
	}
	s.event(ctx, v, EventUnreachable, p)
}

func portsText(ps []int) string {
	var out []string
	for _, p := range ps {
		out = append(out, strconv.Itoa(p))
	}
	return strings.Join(out, ", ")
}

// Inside is wat de agent op de houder zag.
type Inside struct {
	Present  bool
	Dev      string
	Inside   bool
	Port     int
	GARP     bool
	NoArping bool
}

// Note beschrijft het voor de status.
func (in Inside) Note() string {
	switch {
	case !in.Present:
		return "het VIP staat niet op de houder"
	case !in.Inside:
		return "het VIP antwoordt ook op de houder zelf niet"
	case in.GARP:
		return "intern bereikbaar, extern niet; GARP gestuurd"
	case in.NoArping:
		return "intern bereikbaar, extern niet; arping ontbreekt"
	}
	return "intern bereikbaar, extern niet"
}

// InsideScript kijkt op de houder of het VIP er staat en lokaal antwoordt,
// en stuurt met garp een gratuitous ARP (arping wordt zo nodig
// geïnstalleerd).
func InsideScript(vip string, ports []int, garp bool) string {
	ps := make([]string, 0, len(ports))
	for _, p := range ports {
		ps = append(ps, strconv.Itoa(p))
	}
	g := "0"
	if garp {
		g = "1"
	}
	return `set -u
VIP='` + vip + `'
PORTS='` + strings.Join(ps, " ") + `'
GARP=` + g + `
dev=$(ip -o -4 addr show 2>/dev/null | awk -v v="$VIP" '{split($4, a, "/"); if (a[1] == v) {print $2; exit}}')
if [ -z "$dev" ]; then echo "vip=absent"; exit 0; fi
echo "vip=present dev=$dev"
ok=
for p in $PORTS; do
  if timeout 3 bash -c "exec 3<>/dev/tcp/$VIP/$p" >/dev/null 2>&1; then ok=$p; break; fi
done
if [ -z "$ok" ]; then echo "inside=fail"; exit 0; fi
echo "inside=ok port=$ok"
[ "$GARP" = 1 ] || exit 0
if ! command -v arping >/dev/null 2>&1 && command -v apt-get >/dev/null 2>&1; then
  DEBIAN_FRONTEND=noninteractive timeout 180 apt-get install -y -q iputils-arping >/dev/null 2>&1
fi
if command -v arping >/dev/null 2>&1; then
  arping -q -U -c 3 -I "$dev" "$VIP" </dev/null >/dev/null 2>&1
  arping -q -A -c 3 -I "$dev" "$VIP" </dev/null >/dev/null 2>&1
  logger -t cf-vip-garp "ClusterForge: $VIP extern onbereikbaar, gratuitous ARP gestuurd op $dev" 2>/dev/null
  echo "garp=sent"
else
  echo "garp=noarping"
fi
`
}

// ParseInside leest de uitvoer van InsideScript.
func ParseInside(lines []string) (Inside, bool) {
	var in Inside
	seen := false
	for _, l := range lines {
		for _, f := range strings.Fields(l) {
			k, v, _ := strings.Cut(f, "=")
			switch k {
			case "vip":
				seen, in.Present = true, v == "present"
			case "dev":
				in.Dev = v
			case "inside":
				in.Inside = v == "ok"
			case "port":
				in.Port, _ = strconv.Atoi(v)
			case "garp":
				in.GARP, in.NoArping = v == "sent", v == "noarping"
			}
		}
	}
	return in, seen
}

func (s *Service) inside(ctx context.Context, node uuid.UUID, vip string, ports []int, garp bool) (Inside, error) {
	cctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	lines, err := s.script(cctx, node, "VIP "+vip+": bereikbaar op de houder?", InsideScript(vip, ports, garp), 4*time.Minute)
	if err != nil {
		return Inside{}, err
	}
	in, ok := ParseInside(lines)
	if !ok {
		return Inside{}, errors.New("geen uitvoer")
	}
	return in, nil
}

// ArpingScript installeert iputils-arping als arping ontbreekt.
const ArpingScript = `if command -v arping >/dev/null 2>&1; then echo "arping=present"; exit 0; fi
if ! command -v apt-get >/dev/null 2>&1; then echo "arping=noapt"; exit 0; fi
if DEBIAN_FRONTEND=noninteractive timeout 300 apt-get install -y -q iputils-arping >/dev/null 2>&1 && command -v arping >/dev/null 2>&1; then
  echo "arping=installed"
else
  echo "arping=failed"
fi
`

// EnsureArping zet arping op elke online node van een cluster met een VIP
// (geen OPNsense of TrueNAS).
func (s *Service) EnsureArping(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `
SELECT n.id, n.cluster_id, n.hostname, a.last_seen_at, coalesce(f.facts, '{}'::jsonb)
FROM nodes n
JOIN agents a ON a.node_id = n.id AND a.revoked_at IS NULL
LEFT JOIN node_facts f ON f.node_id = n.id
WHERE n.cluster_id IN (SELECT cluster_id FROM vips)
ORDER BY lower(n.hostname)`)
	if err != nil {
		return err
	}
	type node struct {
		id, cluster uuid.UUID
		host        string
	}
	var nodes []node
	now := s.Now()
	for rows.Next() {
		var n node
		var seen *time.Time
		var raw []byte
		if err := rows.Scan(&n.id, &n.cluster, &n.host, &seen, &raw); err != nil {
			rows.Close()
			return err
		}
		if seen == nil || now.Sub(*seen) >= status.HeartbeatLate {
			continue
		}
		var f protocol.Facts
		if json.Unmarshal(raw, &f) == nil && f.Appliance() != "" {
			continue
		}
		nodes = append(nodes, n)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var errs []error
	for _, n := range nodes {
		cctx, cancel := context.WithTimeout(ctx, 6*time.Minute)
		lines, err := s.script(cctx, n.id, "arping nakijken", ArpingScript, 5*time.Minute)
		cancel()
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", n.host, err))
			continue
		}
		if slices.Contains(lines, "arping=installed") {
			c := n.cluster
			s.eventRaw(ctx, "node", n.id.String(), &c, EventArping, map[string]any{"hostname": n.host})
		}
	}
	return errors.Join(errs...)
}

// --- status -----------------------------------------------------------------

// Status is de stand van één VIP.
type Status struct {
	VIPID    uuid.UUID  `json:"vip_id"`
	Address  string     `json:"address"`
	Ports    []int      `json:"ports"`
	Fails    int        `json:"fails"`
	Alarm    bool       `json:"alarm"`
	LastOK   *time.Time `json:"last_ok,omitempty"`
	LastGARP *time.Time `json:"last_garp,omitempty"`
	Note     string     `json:"note,omitempty"`
}

// Statuses geeft de stand van alle gekende VIP's.
func (s *Service) Statuses() []Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Status, 0, len(s.state))
	for id, st := range s.state {
		x := Status{VIPID: id, Address: st.Address, Ports: slices.Clone(st.Learned), Fails: st.Fails, Alarm: st.Alarm, Note: st.Note}
		if !st.LastOK.IsZero() {
			t := st.LastOK
			x.LastOK = &t
		}
		if !st.LastGARP.IsZero() {
			t := st.LastGARP
			x.LastGARP = &t
		}
		out = append(out, x)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Address < out[j].Address })
	return out
}

// --- hulp -------------------------------------------------------------------

type capture struct{ lines []string }

func (c *capture) Logf(format string, args ...any) {
	c.lines = append(c.lines, strings.Split(strings.TrimRight(fmt.Sprintf(format, args...), "\n"), "\n")...)
}
func (c *capture) Flush(context.Context) error { return nil }

type memState struct{ b []byte }

func (m *memState) State(v any) bool { return m.b != nil && json.Unmarshal(m.b, v) == nil }
func (m *memState) SetState(_ context.Context, v any) error {
	b, err := json.Marshal(v)
	m.b = b
	return err
}

func (s *Service) script(ctx context.Context, node uuid.UUID, title, script string, timeout time.Duration) ([]string, error) {
	c := &capture{}
	spec := protocol.RunSpec{ID: "cf-vipreach-" + uuid.NewString(), Kind: protocol.RunScript, Title: title, Script: script, TimeoutSeconds: int(timeout / time.Second)}
	res, err := s.Run.DoWith(ctx, c, &memState{}, node, spec)
	if err != nil {
		return c.lines, err
	}
	if res.State != protocol.RunOK {
		return c.lines, fmt.Errorf("%s: %s", title, noderun.Describe(res))
	}
	return c.lines, nil
}

func (s *Service) event(ctx context.Context, v VIP, action string, payload map[string]any) {
	payload["address"], payload["name"], payload["hostname"] = v.Address, v.Cluster, v.Hostname
	c := v.ClusterID
	s.eventRaw(ctx, "vip", v.ID.String(), &c, action, payload)
}

func (s *Service) eventRaw(ctx context.Context, subjectType, subjectID string, cluster *uuid.UUID, action string, payload map[string]any) {
	s.mu.Lock()
	s.emitted = append(s.emitted, action)
	s.mu.Unlock()
	if s.ev == nil {
		return
	}
	if err := s.ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: subjectType, SubjectID: subjectID, ClusterID: cluster, Action: action, Payload: payload}); err != nil {
		s.log.Warn("vip-bereik: logboek", "err", err)
	}
}
