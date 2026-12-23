// Package zfstune beheert ZFS-instellingen op de Proxmox-hosts (plugin
// zfs, bugs 7/12 punt 2).
//
// Op elitedeskmini ging de dnode-cache van ZFS boven zijn limiet
// (zfs_arc_dnode_limit_percent=10 is te laag bij veel CT's en Docker-lagen)
// en draaide arc_prune continu op 70-90 % CPU. De beheerder zette de limiet daar
// met de hand op 30 (live en in /etc/modprobe.d/zfs.conf). ClusterForge
// doet dat nu zelf:
//   - om de Every meet het per host met een agent de limiet (live en in
//     /etc/modprobe.d), de ARC, de dnode-cache en hoeveel CPU de
//     arc_prune-threads gebruiken;
//   - elke host met ZFS krijgt automatisch minstens Recommended (scan 7/12:
//     ook Z2mini stond op 10 %, I9 zat er net onder), nooit lager dan wat
//     er staat; per host kun je een eigen waarde kiezen of alleen meten
//     (Proxmox → Opslag → ZFS). ClusterForge zet de limiet live en blijvend
//     in /etc/modprobe.d/zfs.conf (met een nieuwe initramfs als / op ZFS
//     staat); wijkt hij later af, dan zet ClusterForge hem terug;
//   - arc_prune boven PruneAlarmPct CPU in twee metingen na elkaar, of een
//     dnode-cache boven zijn limiet, geeft een alarm (logboek + melding) en
//     een aandachtspunt, tot het weer normaal is.
//
// Alles loopt via een script in een run op de host: geen agentupdate.
package zfstune

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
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
	"github.com/Jonasz1996/clusterforge/internal/pvehost"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

const (
	// Recommended is de limiet die ClusterForge voorstelt (zoals op
	// elitedeskmini).
	Recommended = 30
	// MinPercent en MaxPercent begrenzen wat je kiest.
	MinPercent = 5
	MaxPercent = 75
)

var (
	// Every is hoe vaak de lus meet.
	Every = 10 * time.Minute
	// PruneAlarmPct is de CPU van arc_prune (som van de threads, % van één
	// kern) vanaf wanneer het een alarm is, in twee metingen na elkaar.
	PruneAlarmPct = 50.0
	// PruneClearPct: daaronder is het alarm voorbij.
	PruneClearPct = 20.0
)

// ErrNotFound: geen Proxmox-host met die node.
var ErrNotFound = errors.New("geen Proxmox-host met een agent")

// FieldError is een ongeldige waarde.
type FieldError struct{ Msg string }

func (e *FieldError) Error() string { return e.Msg }

// Runner voert een script uit op een node.
type Runner interface {
	DoWith(ctx context.Context, log noderun.Log, ss noderun.StepState, nodeID uuid.UUID, spec protocol.RunSpec) (protocol.RunStatus, error)
}

// Hosts geeft de Proxmox-hosts met een agent.
type Hosts interface {
	Hosts(ctx context.Context) ([]pvehost.Host, []pvehost.Missing, error)
}

// Measure is wat het statusscript van een host leest.
type Measure struct {
	ZFS bool `json:"zfs"`
	// Current is zfs_arc_dnode_limit_percent nu (live).
	Current int `json:"current"`
	// Configured is de waarde in /etc/modprobe.d (nil: niet gezet, dan
	// geldt na een herstart de standaard van ZFS, 10).
	Configured *int  `json:"configured"`
	ARCSize    int64 `json:"arc_size"`
	DnodeSize  int64 `json:"dnode_size"`
	DnodeLimit int64 `json:"dnode_limit"`
	// PruneCPU is de CPU van de arc_prune-threads over 5 s (% van één kern).
	PruneCPU float64 `json:"prune_cpu"`
	// PruneCount is de teller arc_prune uit arcstats.
	PruneCount int64 `json:"prune_count"`
}

// Host is de stand van één host.
type Host struct {
	NodeID   uuid.UUID `json:"node_id"`
	Hostname string    `json:"hostname"`
	Online   bool      `json:"online"`
	Measure
	// Mode is auto (minstens Recommended), manual (Desired) of off (alleen
	// meten).
	Mode string `json:"mode"`
	// Desired is de limiet die ClusterForge nu nastreeft (nil: geen).
	Desired *int `json:"desired,omitempty"`
	// Pending: de host wijkt (nog) af van Desired.
	Pending bool `json:"pending"`
	// Alarm zegt waarom de host nu een alarm heeft ("" = geen).
	Alarm      string     `json:"alarm,omitempty"`
	MeasuredAt *time.Time `json:"measured_at,omitempty"`
	AppliedAt  *time.Time `json:"applied_at,omitempty"`
	Error      string     `json:"error,omitempty"`
}

// View is wat de pagina toont.
type View struct {
	Hosts       []Host  `json:"hosts"`
	Recommended int     `json:"recommended"`
	Min         int     `json:"min"`
	Max         int     `json:"max"`
	PruneAlarm  float64 `json:"prune_alarm_pct"`
	EveryMin    int     `json:"every_minutes"`
}

// Notice is een aandachtspunt.
type Notice struct {
	Level string
	Text  string
}

type hostState struct {
	m          *Measure
	measuredAt time.Time
	appliedAt  *time.Time
	err        string
	highPrune  int
	alarm      string
	hostname   string
	online     bool
}

// Service meet en beheert.
type Service struct {
	pool  *pgxpool.Pool
	ev    *events.Writer
	log   *slog.Logger
	Run   Runner
	Hosts Hosts

	mu    sync.Mutex
	state map[uuid.UUID]*hostState
	// refresh zorgt dat er maar één meetronde tegelijk loopt.
	refresh sync.Mutex
}

func NewService(pool *pgxpool.Pool, ev *events.Writer, log *slog.Logger, run Runner, hosts Hosts) *Service {
	return &Service{pool: pool, ev: ev, log: log, Run: run, Hosts: hosts, state: map[uuid.UUID]*hostState{}}
}

const marker = "CFZFS "

// StatusScript leest de stand; het verandert niets.
const StatusScript = `p=/sys/module/zfs/parameters/zfs_arc_dnode_limit_percent
a=/proc/spl/kstat/zfs/arcstats
if [ ! -r "$p" ] || [ ! -r "$a" ]; then echo 'CFZFS {"zfs":false}'; exit 0; fi
cur=$(cat "$p")
conf=$(grep -hsE '^[[:space:]]*options[[:space:]]+zfs[[:space:]].*zfs_arc_dnode_limit_percent=[0-9]+' /etc/modprobe.d/*.conf | tail -n1 | sed -E 's/.*zfs_arc_dnode_limit_percent=([0-9]+).*/\1/')
[ -n "$conf" ] || conf=null
get() { awk -v k="$1" '$1==k {print $3; exit}' "$a"; }
size=$(get size); dn=$(get dnode_size); dl=$(get arc_dnode_limit); prune=$(get arc_prune)
ticks() { t=0; for d in /proc/[0-9]*; do [ "$(cat "$d/comm" 2>/dev/null)" = arc_prune ] || continue; for x in $(awk '{print $14+$15}' "$d/stat" 2>/dev/null); do t=$((t+x)); done; done; echo $t; }
t1=$(ticks); sleep 5; t2=$(ticks)
hz=$(getconf CLK_TCK 2>/dev/null || echo 100)
cpu=$(awk -v a="$t1" -v b="$t2" -v hz="$hz" 'BEGIN { d=(b-a)/hz/5*100; if (d<0) d=0; printf "%.1f", d }')
echo "CFZFS {\"zfs\":true,\"current\":${cur:-0},\"configured\":$conf,\"arc_size\":${size:-0},\"dnode_size\":${dn:-0},\"dnode_limit\":${dl:-0},\"prune_cpu\":$cpu,\"prune_count\":${prune:-0}}"
`

// ApplyScript zet de limiet live en blijvend. percent is gecontroleerd.
func ApplyScript(percent int) string {
	n := strconv.Itoa(percent)
	return `set -e
p=/sys/module/zfs/parameters/zfs_arc_dnode_limit_percent
[ -w "$p" ] || { echo "geen ZFS-module op deze host"; exit 2; }
echo ` + n + ` > "$p"
echo "live: zfs_arc_dnode_limit_percent=$(cat "$p")"
f=/etc/modprobe.d/zfs.conf
touch "$f"
before=$(cat "$f")
if grep -qE '^[[:space:]]*options[[:space:]]+zfs[[:space:]].*zfs_arc_dnode_limit_percent=' "$f"; then
  sed -i -E 's/(zfs_arc_dnode_limit_percent=)[0-9]+/\1` + n + `/' "$f"
else
  echo "# Beheerd door ClusterForge (Proxmox -> Opslag -> ZFS)" >> "$f"
  echo "options zfs zfs_arc_dnode_limit_percent=` + n + `" >> "$f"
fi
for o in /etc/modprobe.d/*.conf; do
  [ "$o" = "$f" ] && continue
  if grep -qsE '^[[:space:]]*options[[:space:]]+zfs[[:space:]].*zfs_arc_dnode_limit_percent=' "$o"; then
    echo "let op: $o zet zfs_arc_dnode_limit_percent ook; de laatste wint na een herstart"
  fi
done
if [ "$(cat "$f")" != "$before" ]; then
  echo "$f bijgewerkt"
  if [ "$(findmnt -no FSTYPE / 2>/dev/null)" = zfs ] && command -v update-initramfs >/dev/null; then
    echo "/ staat op ZFS: initramfs opnieuw bouwen"
    update-initramfs -u -k all
  fi
fi
`
}

// Parse haalt de meting uit de uitvoer.
func Parse(lines []string) (Measure, bool) {
	for i := len(lines) - 1; i >= 0; i-- {
		l := lines[i]
		j := strings.Index(l, marker)
		if j < 0 {
			continue
		}
		var m Measure
		if json.Unmarshal([]byte(l[j+len(marker):]), &m) == nil {
			return m, true
		}
	}
	return Measure{}, false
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
	spec := protocol.RunSpec{ID: "cf-zfs-" + uuid.NewString(), Kind: protocol.RunScript, Title: title, Script: script, TimeoutSeconds: timeout}
	res, err := s.Run.DoWith(ctx, c, &memState{}, node, spec)
	if err != nil {
		return c.lines, err
	}
	if res.State != protocol.RunOK {
		return c.lines, fmt.Errorf("%s: %s", title, noderun.Describe(res))
	}
	return c.lines, nil
}

// Modes van een host.
const (
	ModeAuto   = "auto"
	ModeManual = "manual"
	ModeOff    = "off"
)

type choice struct {
	mode    string
	percent int
}

// want is de limiet die ClusterForge nastreeft (0 = niets).
func (c choice) want(m Measure) int {
	switch {
	case !m.ZFS || c.mode == ModeOff:
		return 0
	case c.mode == ModeManual:
		return c.percent
	}
	return max(Recommended, m.Current)
}

// choices leest de keuzes per host; zonder rij is het ModeAuto.
func (s *Service) choices(ctx context.Context) (map[uuid.UUID]choice, error) {
	rows, err := s.pool.Query(ctx, `SELECT node_id, managed, dnode_limit_percent FROM zfs_host_tuning`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]choice{}
	for rows.Next() {
		var id uuid.UUID
		var managed bool
		var p int
		if err := rows.Scan(&id, &managed, &p); err != nil {
			return nil, err
		}
		c := choice{mode: ModeManual, percent: p}
		if !managed {
			c.mode = ModeOff
		}
		out[id] = c
	}
	return out, rows.Err()
}

func choiceOf(m map[uuid.UUID]choice, id uuid.UUID) choice {
	if c, ok := m[id]; ok {
		return c
	}
	return choice{mode: ModeAuto}
}

// Decide zegt wat een meting betekent: of de host afwijkt van want (0 =
// niet beheerd), en het alarm.
func Decide(m Measure, want int, highBefore int) (pending bool, high int, alarm string) {
	if !m.ZFS {
		return false, 0, ""
	}
	if want > 0 && (m.Current != want || m.Configured == nil || *m.Configured != want) {
		pending = true
	}
	switch {
	case m.PruneCPU >= PruneAlarmPct:
		high = highBefore + 1
	case m.PruneCPU >= PruneClearPct && highBefore > 0:
		high = highBefore
	}
	if high >= 2 {
		alarm = fmt.Sprintf("arc_prune gebruikt %.0f%% CPU", m.PruneCPU)
	}
	if m.DnodeLimit > 0 && m.DnodeSize > m.DnodeLimit {
		over := fmt.Sprintf("dnode-cache %s boven zijn limiet %s", human(m.DnodeSize), human(m.DnodeLimit))
		if alarm == "" {
			alarm = over
		} else {
			alarm += "; " + over
		}
	}
	return pending, high, alarm
}

func human(b int64) string {
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.1f GiB", float64(b)/(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.0f MiB", float64(b)/(1<<20))
	}
	return fmt.Sprintf("%d B", b)
}

// Refresh meet alle hosts (of één) en past de gekozen limiet toe waar ze
// afwijkt.
func (s *Service) Refresh(ctx context.Context, only *uuid.UUID) error {
	s.refresh.Lock()
	defer s.refresh.Unlock()
	hosts, _, err := s.Hosts.Hosts(ctx)
	if err != nil {
		return err
	}
	cs, err := s.choices(ctx)
	if err != nil {
		return err
	}
	for _, h := range hosts {
		if only != nil && h.NodeID != *only {
			continue
		}
		s.measure(ctx, h, choiceOf(cs, h.NodeID))
	}
	return nil
}

func (s *Service) measure(ctx context.Context, h pvehost.Host, c choice) {
	s.mu.Lock()
	st := s.state[h.NodeID]
	if st == nil {
		st = &hostState{}
		s.state[h.NodeID] = st
	}
	st.hostname, st.online = h.Hostname, h.Online
	high := st.highPrune
	s.mu.Unlock()
	if !h.Online {
		s.mu.Lock()
		st.err = "agent niet verbonden"
		s.mu.Unlock()
		return
	}
	lines, err := s.script(ctx, h.NodeID, "zfs-status", StatusScript, 60)
	var m Measure
	ok := false
	if err == nil {
		m, ok = Parse(lines)
		if !ok {
			err = errors.New("geen meting van de host")
		}
	}
	if err != nil {
		s.mu.Lock()
		st.err = err.Error()
		s.mu.Unlock()
		return
	}
	want := c.want(m)
	pending, high, alarm := Decide(m, want, high)
	var applied *time.Time
	if pending {
		if _, aerr := s.script(ctx, h.NodeID, "zfs-dnode-limiet", ApplyScript(want), 900); aerr != nil {
			s.event(ctx, h, "zfs.dnode_limit_failed", map[string]any{"percent": want, "error": aerr.Error()})
			err = aerr
		} else {
			now := time.Now()
			applied = &now
			s.event(ctx, h, "zfs.dnode_limit_applied", map[string]any{"percent": want, "before": m.Current, "mode": c.mode})
			m.Current, m.Configured = want, &want
		}
	}
	s.mu.Lock()
	was := st.alarm
	st.m, st.measuredAt, st.highPrune, st.alarm = &m, time.Now(), high, alarm
	if applied != nil {
		st.appliedAt = applied
	}
	st.err = ""
	if err != nil {
		st.err = err.Error()
	}
	s.mu.Unlock()
	switch {
	case alarm != "" && was == "":
		s.event(ctx, h, "zfs.arc_prune_alarm", map[string]any{"reason": alarm, "prune_cpu": m.PruneCPU, "dnode_limit_percent": m.Current})
	case alarm == "" && was != "":
		s.event(ctx, h, "zfs.arc_prune_resolved", map[string]any{"prune_cpu": m.PruneCPU})
	}
}

func (s *Service) event(ctx context.Context, h pvehost.Host, action string, payload map[string]any) {
	if s.ev == nil {
		return
	}
	payload["hostname"] = h.Hostname
	if err := s.ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "node", SubjectID: h.NodeID.String(), Action: action, Payload: payload}); err != nil {
		s.log.Warn("zfs: logboek", "err", err)
	}
}

// Watch meet om de Every.
func (s *Service) Watch(ctx context.Context) {
	t := time.NewTimer(2 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if err := s.Refresh(ctx, nil); err != nil && ctx.Err() == nil {
			s.log.Warn("zfs-instellingen meten", "err", err)
		}
		t.Reset(Every)
	}
}

// View geeft de stand van alle hosts.
func (s *Service) View(ctx context.Context) (View, error) {
	hosts, _, err := s.Hosts.Hosts(ctx)
	if err != nil {
		return View{}, err
	}
	cs, err := s.choices(ctx)
	if err != nil {
		return View{}, err
	}
	v := View{Hosts: []Host{}, Recommended: Recommended, Min: MinPercent, Max: MaxPercent, PruneAlarm: PruneAlarmPct, EveryMin: int(Every / time.Minute)}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, h := range hosts {
		c := choiceOf(cs, h.NodeID)
		out := Host{NodeID: h.NodeID, Hostname: h.Hostname, Online: h.Online, Mode: c.mode}
		if c.mode == ModeManual {
			p := c.percent
			out.Desired = &p
		}
		if st := s.state[h.NodeID]; st != nil {
			if st.m != nil {
				out.Measure = *st.m
				t := st.measuredAt
				out.MeasuredAt = &t
				if w := c.want(*st.m); w > 0 {
					out.Desired = &w
					out.Pending, _, _ = Decide(*st.m, w, 0)
				}
			}
			out.Alarm, out.AppliedAt, out.Error = st.alarm, st.appliedAt, st.err
		}
		v.Hosts = append(v.Hosts, out)
	}
	sort.Slice(v.Hosts, func(i, j int) bool { return v.Hosts[i].Hostname < v.Hosts[j].Hostname })
	return v, nil
}

// Set zet (managed) of wist (niet beheerd) de limiet van een host en past
// hem meteen toe.
func (s *Service) Set(ctx context.Context, actor events.Actor, user *uuid.UUID, node uuid.UUID, mode string, percent int) (Host, error) {
	hosts, _, err := s.Hosts.Hosts(ctx)
	if err != nil {
		return Host{}, err
	}
	i := slices.IndexFunc(hosts, func(h pvehost.Host) bool { return h.NodeID == node })
	if i < 0 {
		return Host{}, ErrNotFound
	}
	h := hosts[i]
	switch mode {
	case ModeManual, ModeOff:
		if mode == ModeOff {
			percent = Recommended
		} else if percent < MinPercent || percent > MaxPercent {
			return Host{}, &FieldError{Msg: fmt.Sprintf("kies een limiet van %d tot %d %%", MinPercent, MaxPercent)}
		}
		if _, err := s.pool.Exec(ctx, `INSERT INTO zfs_host_tuning (node_id, managed, dnode_limit_percent, updated_by) VALUES ($1, $2, $3, $4)
ON CONFLICT (node_id) DO UPDATE SET managed = EXCLUDED.managed, dnode_limit_percent = EXCLUDED.dnode_limit_percent,
    updated_by = EXCLUDED.updated_by, updated_at = now()`,
			node, mode == ModeManual, percent, user); err != nil {
			return Host{}, err
		}
	case ModeAuto:
		if _, err := s.pool.Exec(ctx, `DELETE FROM zfs_host_tuning WHERE node_id = $1`, node); err != nil {
			return Host{}, err
		}
	default:
		return Host{}, &FieldError{Msg: "mode is auto, manual of off"}
	}
	if s.ev != nil {
		p := map[string]any{"hostname": h.Hostname, "mode": mode}
		if mode == ModeManual {
			p["percent"] = percent
		}
		_ = s.ev.Write(ctx, nil, events.Event{Actor: actor, SubjectType: "node", SubjectID: node.String(), Action: "zfs.dnode_limit_set", Payload: p})
	}
	// Meten en toepassen op de achtergrond: een nieuwe initramfs duurt al
	// eens een minuut.
	go func() {
		bctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Minute)
		defer cancel()
		if err := s.Refresh(bctx, &node); err != nil {
			s.log.Warn("zfs-limiet toepassen", "host", h.Hostname, "err", err)
		}
	}()
	v, err := s.View(ctx)
	if err != nil {
		return Host{}, err
	}
	for _, x := range v.Hosts {
		if x.NodeID == node {
			return x, nil
		}
	}
	return Host{}, ErrNotFound
}

// Notices zijn de aandachtspunten: een alarm per host, en een beheerde host
// die afwijkt.
func (s *Service) Notices(ctx context.Context) []Notice {
	v, err := s.View(ctx)
	if err != nil {
		return nil
	}
	var out []Notice
	for _, h := range v.Hosts {
		switch {
		case h.Alarm != "":
			out = append(out, Notice{Level: "crit", Text: fmt.Sprintf("%s: %s (dnode-limiet %d%%)", h.Hostname, h.Alarm, h.Current)})
		case h.Desired != nil && h.Pending && h.Error != "":
			out = append(out, Notice{Level: "warn", Text: fmt.Sprintf("%s: dnode-limiet %d%% niet toegepast: %s", h.Hostname, *h.Desired, h.Error)})
		}
	}
	return out
}
