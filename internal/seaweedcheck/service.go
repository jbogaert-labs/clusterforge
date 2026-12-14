// Package seaweedcheck is de plugin seaweed-controle (opdracht Jonas 8/12,
// na 32 kapotte bestanden in het media-SeaweedFS): bestanden in de filer
// waarvan chunks in de volumes ontbreken, op tijd zien in plaats van pas als
// een app EIO krijgt.
//
//   - Elke week (zondag 10:00) per SeaweedFS-cluster een read-only
//     volume.fsck -findMissingChunksInFiler op één node met een master (de
//     leider als het kan). De lijst (pad, volumes, nodes, op alle kopieën of
//     niet) staat per run in seaweed_fsck_runs; een melding via de centrale
//     meldingen met een vaste probleem-ID, en Opgelost zodra een run niets
//     meer vindt. Na een harde herstart van weed mount (OOM, kill) volgt een
//     extra run.
//   - Elke 5 min per node met weed mount het journal van de mount: een storm
//     van 404's (chunks die de volume servers niet hebben) is een alarm, en
//     een harde herstart van de mount ook.
//   - Nooit automatisch purge, reallyDelete of iets anders dat wist: de
//     scripts bevatten het niet en FsckScript weigert het. Herstellen (het
//     bestand opnieuw laten maken) doet de app zelf.
package seaweedcheck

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
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/noderun"
	"github.com/Jonasz1996/clusterforge/internal/status"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Plugin is de sleutel in de catalogus van de plugins.
const Plugin = "seaweed-controle"

// Events van de plugin.
const (
	EventFsckLost            = "seaweed.fsck_lost"
	EventFsckLostResolved    = "seaweed.fsck_lost_resolved"
	EventFsckPartial         = "seaweed.fsck_partial"
	EventFsckPartialResolved = "seaweed.fsck_partial_resolved"
	EventFsckFailed          = "seaweed.fsck_failed"
	EventFsckClean           = "seaweed.fsck_clean"
	EventFsckRequested       = "seaweed.fsck_requested"
	EventMountStorm          = "seaweed.mount_404_storm"
	EventMountStormOver      = "seaweed.mount_404_ok"
	EventMountRestarted      = "seaweed.mount_restarted"
)

var (
	// FsckWeekday en FsckHour: wanneer de wekelijkse controle loopt (tijd
	// van de server). Overdag, zodat een melding van prio 5 niemand wekt.
	FsckWeekday = time.Sunday
	FsckHour    = 10
	// FsckTimeout: zo lang mag volume.fsck duren.
	FsckTimeout = 4 * time.Hour
	// MountEvery: zo vaak leest de plugin het journal van weed mount.
	MountEvery = 5 * time.Minute
	// StormWindowMin, StormLines en StormClear: een storm is StormLines of
	// meer regels over een niet gevonden chunk in StormWindowMin minuten;
	// voorbij onder StormClear.
	StormWindowMin = 15
	StormLines     = 100
	StormClear     = 10
	// ExtraAfter: zo lang na een harde herstart van de mount een extra
	// controle; hoogstens één per ExtraGap.
	ExtraAfter = time.Hour
	ExtraGap   = 24 * time.Hour
	// MaxFiles: zoveel bestanden bewaart een run; de rest telt alleen.
	MaxFiles = 5000
)

// ErrNotFound: geen SeaweedFS-cluster of run met die id.
var ErrNotFound = errors.New("niet gevonden")

// ErrBusy: er loopt al een controle op dat cluster.
var ErrBusy = errors.New("er loopt al een controle op dit cluster")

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
	Loc  *time.Location

	mu      sync.Mutex
	mounts  map[uuid.UUID]*mountState
	running map[uuid.UUID]bool
	unclean map[uuid.UUID]time.Time
	fsck    sync.Mutex
}

type mountState struct {
	unit       string
	measuredAt time.Time
	m          *MountMeasure
	storm      bool
	err        string
	unclean    *time.Time
}

// NewService maakt de plugin.
func NewService(pool *pgxpool.Pool, ev *events.Writer, log *slog.Logger, run Runner) *Service {
	return &Service{pool: pool, ev: ev, log: log, Run: run, Now: time.Now, Loc: time.Local,
		mounts: map[uuid.UUID]*mountState{}, running: map[uuid.UUID]bool{}, unclean: map[uuid.UUID]time.Time{}}
}

// --- nodes met SeaweedFS ---------------------------------------------------------

type target struct {
	NodeID    uuid.UUID
	ClusterID uuid.UUID
	Cluster   string
	Hostname  string
	Address   string
	Online    bool
	Active    bool
	Facts     *protocol.SeaweedFacts
}

func (s *Service) targets(ctx context.Context) ([]target, error) {
	rows, err := s.pool.Query(ctx, `
SELECT n.id, n.cluster_id, c.name, n.hostname, coalesce(host(n.primary_ip), ''), a.last_seen_at,
       n.lifecycle::text = 'active', f.facts->'seaweed'
FROM nodes n
JOIN clusters c ON c.id = n.cluster_id
JOIN node_facts f ON f.node_id = n.id
LEFT JOIN agents a ON a.node_id = n.id AND a.revoked_at IS NULL
WHERE f.facts ? 'seaweed' AND jsonb_typeof(f.facts->'seaweed') = 'object'
ORDER BY c.name, lower(n.hostname)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := s.Now()
	var out []target
	for rows.Next() {
		var t target
		var seen *time.Time
		var raw []byte
		if err := rows.Scan(&t.NodeID, &t.ClusterID, &t.Cluster, &t.Hostname, &t.Address, &seen, &t.Active, &raw); err != nil {
			return nil, err
		}
		var f protocol.SeaweedFacts
		if json.Unmarshal(raw, &f) != nil {
			continue
		}
		t.Facts = &f
		t.Online = seen != nil && now.Sub(*seen) < status.HeartbeatLate
		out = append(out, t)
	}
	return out, rows.Err()
}

func byCluster(ts []target) (map[uuid.UUID][]target, []uuid.UUID) {
	m := map[uuid.UUID][]target{}
	var order []uuid.UUID
	for _, t := range ts {
		if _, ok := m[t.ClusterID]; !ok {
			order = append(order, t.ClusterID)
		}
		m[t.ClusterID] = append(m[t.ClusterID], t)
	}
	return m, order
}

func masterProc(f *protocol.SeaweedFacts) *protocol.SeaweedProcess {
	for i, p := range f.Processes {
		if p.Role == "master" || p.Role == "server" {
			return &f.Processes[i]
		}
	}
	return nil
}

func isLeader(t target) bool {
	m := t.Facts.Master
	return m != nil && (m.IsLeader || protocol.SeaweedLeaderIs(m.Leader, t.Address))
}

// pickFsckNode kiest de node voor volume.fsck: online, actief, met een
// master; de leider eerst. Met het adres van die master en zijn container.
func pickFsckNode(nodes []target) (target, string, string, bool) {
	var cands []target
	for _, t := range nodes {
		if t.Online && t.Active && masterProc(t.Facts) != nil {
			cands = append(cands, t)
		}
	}
	if len(cands) == 0 {
		return target{}, "", "", false
	}
	sort.SliceStable(cands, func(i, j int) bool { return isLeader(cands[i]) && !isLeader(cands[j]) })
	t := cands[0]
	p := masterProc(t.Facts)
	ip := p.IP
	if ip == "" || ip == "0.0.0.0" || ip == "::" {
		ip = "127.0.0.1"
	}
	port := 9333
	if v := p.Ports["master"]; v > 0 {
		port = v
	}
	return t, net.JoinHostPort(ip, strconv.Itoa(port)), p.Container, true
}

// mountUnits geeft de systemd-units van weed mount op een node.
func mountUnits(f *protocol.SeaweedFacts) []string {
	var out []string
	for _, p := range f.Processes {
		if p.Role == "mount" && p.Unit != "" && !slices.Contains(out, p.Unit) {
			out = append(out, p.Unit)
		}
	}
	return out
}

// --- scripts uitvoeren -----------------------------------------------------------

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
	if s.Run == nil {
		return nil, errors.New("geen runner")
	}
	c := &capture{}
	spec := protocol.RunSpec{ID: "cf-seaweed-" + uuid.NewString(), Kind: protocol.RunScript, Title: title, Script: script, TimeoutSeconds: int(timeout / time.Second)}
	res, err := s.Run.DoWith(ctx, c, &memState{}, node, spec)
	if err != nil {
		return c.lines, err
	}
	if res.State != protocol.RunOK {
		return c.lines, fmt.Errorf("%s: %s", title, noderun.Describe(res))
	}
	return c.lines, nil
}

func (s *Service) event(ctx context.Context, actor events.Actor, subjectType, subjectID string, cluster *uuid.UUID, action string, payload map[string]any) {
	if s.ev == nil {
		return
	}
	if err := s.ev.Write(ctx, nil, events.Event{Actor: actor, SubjectType: subjectType, SubjectID: subjectID, ClusterID: cluster, Action: action, Payload: payload}); err != nil {
		s.log.Warn("seaweed-controle: logboek", "err", err)
	}
}

// --- volume.fsck ------------------------------------------------------------------

// Run is één controle van een cluster.
type Run struct {
	ID         uuid.UUID  `json:"id"`
	ClusterID  uuid.UUID  `json:"cluster_id"`
	NodeID     *uuid.UUID `json:"node_id,omitempty"`
	Hostname   string     `json:"hostname"`
	Trigger    string     `json:"trigger"`
	State      string     `json:"state"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	Lost       int        `json:"lost"`
	Partial    int        `json:"partial"`
	Files      []File     `json:"files"`
	Error      string     `json:"error"`
	Output     string     `json:"output,omitempty"`
}

const runCols = `id, cluster_id, node_id, hostname, trigger, state, started_at, finished_at, lost, partial, files, error, output`

func scanRun(row pgx.Row) (Run, error) {
	var r Run
	var files []byte
	err := row.Scan(&r.ID, &r.ClusterID, &r.NodeID, &r.Hostname, &r.Trigger, &r.State, &r.StartedAt, &r.FinishedAt, &r.Lost, &r.Partial, &files, &r.Error, &r.Output)
	if err != nil {
		return r, err
	}
	if json.Unmarshal(files, &r.Files) != nil || r.Files == nil {
		r.Files = []File{}
	}
	return r, nil
}

// lastFinished is de laatste afgeronde run (clean of missing) van een cluster.
func (s *Service) lastFinished(ctx context.Context, cluster uuid.UUID) (*Run, error) {
	r, err := scanRun(s.pool.QueryRow(ctx, `SELECT `+runCols+` FROM seaweed_fsck_runs
WHERE cluster_id = $1 AND state IN ('clean', 'missing') ORDER BY started_at DESC LIMIT 1`, cluster))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// lastStarted is wanneer de laatste run (welke ook) begon.
func (s *Service) lastStarted(ctx context.Context, cluster uuid.UUID) (time.Time, error) {
	var t *time.Time
	err := s.pool.QueryRow(ctx, `SELECT max(started_at) FROM seaweed_fsck_runs WHERE cluster_id = $1`, cluster).Scan(&t)
	if err != nil || t == nil {
		return time.Time{}, err
	}
	return *t, nil
}

// LastSlot is het laatste moment van de wekelijkse controle op of voor now.
func LastSlot(now time.Time, loc *time.Location) time.Time {
	t := now.In(loc)
	d := (int(t.Weekday()) - int(FsckWeekday) + 7) % 7
	slot := time.Date(t.Year(), t.Month(), t.Day()-d, FsckHour, 0, 0, 0, loc)
	if slot.After(now) {
		slot = slot.AddDate(0, 0, -7)
	}
	return slot
}

// Due zegt of een cluster aan de beurt is, en waarom.
func Due(now time.Time, loc *time.Location, last, unclean time.Time) (string, bool) {
	if last.Before(LastSlot(now, loc)) {
		return "schedule", true
	}
	if !unclean.IsZero() && last.Before(unclean) && now.Sub(unclean) >= ExtraAfter && now.Sub(last) >= ExtraGap {
		return "mount_restart", true
	}
	return "", false
}

// FsckLoop kijkt om de 10 min welk cluster aan de beurt is.
func (s *Service) FsckLoop(ctx context.Context) {
	// Runs die bleven hangen (ClusterForge herstartte tijdens de controle).
	if _, err := s.pool.Exec(ctx, `UPDATE seaweed_fsck_runs SET state = 'failed', finished_at = now(),
error = 'ClusterForge herstartte tijdens de controle' WHERE state = 'running'`); err != nil && ctx.Err() == nil {
		s.log.Warn("seaweed-controle: oude runs", "err", err)
	}
	t := time.NewTimer(5 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if err := s.fsckDue(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("seaweed-controle: fsck", "err", err)
		}
		t.Reset(10 * time.Minute)
	}
}

func (s *Service) fsckDue(ctx context.Context) error {
	ts, err := s.targets(ctx)
	if err != nil {
		return err
	}
	groups, order := byCluster(ts)
	now := s.Now()
	for _, id := range order {
		last, err := s.lastStarted(ctx, id)
		if err != nil {
			return err
		}
		s.mu.Lock()
		unclean := s.unclean[id]
		s.mu.Unlock()
		trigger, due := Due(now, s.Loc, last, unclean)
		if !due {
			continue
		}
		if _, err := s.runFsck(ctx, groups[id], trigger, false); err != nil && !errors.Is(err, ErrBusy) {
			s.log.Warn("seaweed-controle: fsck", "cluster", groups[id][0].Cluster, "err", err)
		}
	}
	return nil
}

// Check start een controle van een cluster nu, op de achtergrond.
func (s *Service) Check(ctx context.Context, actor events.Actor, cluster uuid.UUID) (uuid.UUID, error) {
	ts, err := s.targets(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	groups, _ := byCluster(ts)
	nodes := groups[cluster]
	if len(nodes) == 0 {
		return uuid.Nil, ErrNotFound
	}
	s.mu.Lock()
	busy := s.running[cluster]
	s.mu.Unlock()
	if busy {
		return uuid.Nil, ErrBusy
	}
	s.event(ctx, actor, "cluster", cluster.String(), &cluster, EventFsckRequested, map[string]any{"name": nodes[0].Cluster})
	bctx := context.WithoutCancel(ctx)
	return s.runFsck(bctx, nodes, "manual", true)
}

// runFsck maakt de run aan en draait hem; met async op de achtergrond.
func (s *Service) runFsck(ctx context.Context, nodes []target, trigger string, async bool) (uuid.UUID, error) {
	cluster := nodes[0].ClusterID
	s.mu.Lock()
	if s.running[cluster] {
		s.mu.Unlock()
		return uuid.Nil, ErrBusy
	}
	s.running[cluster] = true
	s.mu.Unlock()
	done := func() {
		s.mu.Lock()
		delete(s.running, cluster)
		s.mu.Unlock()
	}
	t, master, ctr, ok := pickFsckNode(nodes)
	id := uuid.New()
	now := s.Now()
	var nodeID *uuid.UUID
	if ok {
		nodeID = &t.NodeID
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO seaweed_fsck_runs (id, cluster_id, node_id, hostname, trigger, state, started_at)
VALUES ($1, $2, $3, $4, $5, 'running', $6)`, id, cluster, nodeID, t.Hostname, trigger, now); err != nil {
		done()
		return uuid.Nil, err
	}
	work := func() {
		defer done()
		s.fsck.Lock()
		defer s.fsck.Unlock()
		if !ok {
			s.finish(ctx, nodes, id, Result{RC: -1}, "geen node met een master van SeaweedFS online", "")
			return
		}
		script, err := FsckScript(master, ctr, int(FsckTimeout/time.Second))
		if err != nil {
			s.finish(ctx, nodes, id, Result{RC: -1}, err.Error(), "")
			return
		}
		rctx, cancel := context.WithTimeout(ctx, FsckTimeout+15*time.Minute)
		defer cancel()
		lines, err := s.script(rctx, t.NodeID, "SeaweedFS: ontbrekende chunks zoeken (volume.fsck, read-only)", script, FsckTimeout+10*time.Minute)
		res := ParseFsck(lines)
		msg := ""
		if err != nil {
			msg = err.Error()
		} else {
			msg = res.Failed()
		}
		s.finish(ctx, nodes, id, res, msg, tailText(lines, 60))
	}
	if async {
		go work()
	} else {
		work()
	}
	return id, nil
}

func tailText(lines []string, n int) string {
	var keep []string
	for _, l := range lines {
		if !strings.HasPrefix(strings.TrimSpace(l), "/") {
			keep = append(keep, l)
		}
	}
	keep = keep[max(0, len(keep)-n):]
	out := strings.Join(keep, "\n")
	if len(out) > 16000 {
		out = out[len(out)-16000:]
	}
	return out
}

func paths(fs []File, all bool, n int) []string {
	var out []string
	for _, f := range fs {
		if f.AllCopies == all {
			out = append(out, f.Path)
			if len(out) == n {
				break
			}
		}
	}
	return out
}

// finish slaat de uitkomst op en schrijft de events: verloren bestanden
// (alle kopieën), gedeeltelijk ontbrekend, of mislukt; en Opgelost als de
// vorige run iets vond en deze niet.
func (s *Service) finish(ctx context.Context, nodes []target, id uuid.UUID, res Result, failMsg, output string) {
	cluster := nodes[0].ClusterID
	name := nodes[0].Cluster
	prev, perr := s.lastFinished(ctx, cluster)
	if perr != nil {
		s.log.Warn("seaweed-controle: vorige run", "err", perr)
	}
	state := "clean"
	switch {
	case failMsg != "":
		state = "failed"
	case len(res.Files) > 0:
		state = "missing"
	}
	files := res.Files
	if len(files) > MaxFiles {
		files = files[:MaxFiles]
	}
	if files == nil {
		files = []File{}
	}
	raw, _ := json.Marshal(files)
	if _, err := s.pool.Exec(ctx, `UPDATE seaweed_fsck_runs SET state = $2, finished_at = $3, lost = $4, partial = $5, files = $6, error = $7, output = $8 WHERE id = $1`,
		id, state, s.Now(), res.Lost(), res.Partial(), raw, failMsg, output); err != nil {
		s.log.Warn("seaweed-controle: run opslaan", "err", err)
	}
	host := ""
	if t, _, _, ok := pickFsckNode(nodes); ok {
		host = t.Hostname
	}
	base := func() map[string]any {
		return map[string]any{"name": name, "run_id": id.String(), "hostname": host}
	}
	subj := cluster.String()
	if state == "failed" {
		p := base()
		p["error"] = failMsg
		s.event(ctx, events.System(), "cluster", subj, &cluster, EventFsckFailed, p)
		return
	}
	lost, partial := res.Lost(), res.Partial()
	if lost > 0 {
		p := base()
		p["lost"], p["files"] = lost, paths(res.Files, true, 10)
		p["new"] = newCount(prev, res.Files, true)
		s.event(ctx, events.System(), "cluster", subj, &cluster, EventFsckLost, p)
	} else if prev != nil && prev.Lost > 0 {
		p := base()
		p["was"] = prev.Lost
		s.event(ctx, events.System(), "cluster", subj, &cluster, EventFsckLostResolved, p)
	}
	if partial > 0 {
		p := base()
		p["partial"], p["files"] = partial, paths(res.Files, false, 10)
		s.event(ctx, events.System(), "cluster", subj, &cluster, EventFsckPartial, p)
	} else if prev != nil && prev.Partial > 0 {
		p := base()
		p["was"] = prev.Partial
		s.event(ctx, events.System(), "cluster", subj, &cluster, EventFsckPartialResolved, p)
	}
	if lost == 0 && partial == 0 {
		p := base()
		p["checked"] = res.Checked
		s.event(ctx, events.System(), "cluster", subj, &cluster, EventFsckClean, p)
	}
}

// newCount telt de bestanden die de vorige run nog niet had.
func newCount(prev *Run, files []File, all bool) int {
	had := map[string]bool{}
	if prev != nil {
		for _, f := range prev.Files {
			had[f.Path] = true
		}
	}
	n := 0
	for _, f := range files {
		if f.AllCopies == all && !had[f.Path] {
			n++
		}
	}
	return n
}

// --- weed mount -------------------------------------------------------------------

// MountLoop leest om de MountEvery het journal van elke weed mount.
func (s *Service) MountLoop(ctx context.Context) {
	t := time.NewTimer(2 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if err := s.CheckMounts(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("seaweed-controle: mounts", "err", err)
		}
		t.Reset(MountEvery)
	}
}

// CheckMounts meet elke weed mount één keer.
func (s *Service) CheckMounts(ctx context.Context) error {
	ts, err := s.targets(ctx)
	if err != nil {
		return err
	}
	for _, t := range ts {
		if !t.Online {
			continue
		}
		for _, unit := range mountUnits(t.Facts) {
			s.checkMount(ctx, t, unit)
		}
	}
	return nil
}

func (s *Service) checkMount(ctx context.Context, t target, unit string) {
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	lines, err := s.script(cctx, t.NodeID, "SeaweedFS: journal van "+unit, MountScript(unit, StormWindowMin), 90*time.Second)
	m, ok := ParseMount(lines)
	now := s.Now()
	s.mu.Lock()
	st := s.mounts[t.NodeID]
	if st == nil || st.unit != unit {
		st = &mountState{unit: unit}
		s.mounts[t.NodeID] = st
	}
	if err != nil || !ok {
		if err == nil {
			err = errors.New("geen uitvoer van het journal")
		}
		st.err = err.Error()
		s.mu.Unlock()
		return
	}
	prev := st.m
	st.m, st.measuredAt, st.err = &m, now, ""
	var actions []string
	if m.Lines >= StormLines && !st.storm {
		st.storm = true
		actions = append(actions, EventMountStorm)
	} else if st.storm && m.Lines < StormClear {
		st.storm = false
		actions = append(actions, EventMountStormOver)
	}
	// NRestarts telt alleen de herstarts door systemd zelf (Restart=always na
	// een crash, OOM of kill), niet een gewone systemctl restart.
	if prev != nil && prev.Restarts >= 0 && m.Restarts > prev.Restarts {
		u := now
		st.unclean = &u
		s.unclean[t.ClusterID] = now
		actions = append(actions, EventMountRestarted)
	}
	s.mu.Unlock()
	for _, a := range actions {
		p := map[string]any{"hostname": t.Hostname, "unit": unit, "name": t.Cluster}
		switch a {
		case EventMountStorm, EventMountStormOver:
			p["lines"], p["fids"], p["minutes"] = m.Lines, m.Fids, StormWindowMin
			if len(m.Top) > 0 {
				var top []string
				for _, f := range m.Top {
					top = append(top, fmt.Sprintf("%s (%dx)", f.Fid, f.Count))
				}
				p["top"] = strings.Join(top, ", ")
			}
			if len(m.Samples) > 0 {
				p["sample"] = m.Samples[len(m.Samples)-1]
			}
		case EventMountRestarted:
			p["restarts"], p["result"] = m.Restarts-prev.Restarts, m.Result
		}
		cid := t.ClusterID
		s.event(ctx, events.System(), "node", t.NodeID.String(), &cid, a, p)
	}
}

// --- overzicht --------------------------------------------------------------------

// MountView is de stand van één weed mount.
type MountView struct {
	Unit        string        `json:"unit"`
	MeasuredAt  *time.Time    `json:"measured_at,omitempty"`
	Measure     *MountMeasure `json:"measure,omitempty"`
	Storm       bool          `json:"storm"`
	Error       string        `json:"error,omitempty"`
	LastUnclean *time.Time    `json:"last_unclean,omitempty"`
}

// NodeView is een node van een SeaweedFS-cluster.
type NodeView struct {
	NodeID   uuid.UUID  `json:"node_id"`
	Hostname string     `json:"hostname"`
	Online   bool       `json:"online"`
	Version  string     `json:"version"`
	Roles    []string   `json:"roles"`
	Leader   bool       `json:"leader"`
	Mount    *MountView `json:"mount,omitempty"`
}

// ClusterView is één SeaweedFS-cluster.
type ClusterView struct {
	ClusterID uuid.UUID  `json:"cluster_id"`
	Name      string     `json:"name"`
	FsckNode  string     `json:"fsck_node"`
	NextRun   time.Time  `json:"next_run"`
	Running   bool       `json:"running"`
	Last      *Run       `json:"last,omitempty"`
	Runs      []Run      `json:"runs"`
	Nodes     []NodeView `json:"nodes"`
	// Versions: verschillende versies van weed over de nodes (de mount komt
	// uit hetzelfde image als de rest van de node).
	Versions []string `json:"versions"`
	Notices  []Notice `json:"notices"`
}

// Notice is een aandachtspunt.
type Notice struct {
	Level string `json:"level"` // crit of warn
	Text  string `json:"text"`
}

// View is het overzicht van de plugin.
type View struct {
	Clusters       []ClusterView `json:"clusters"`
	Weekday        int           `json:"weekday"`
	Hour           int           `json:"hour"`
	StormLines     int           `json:"storm_lines"`
	StormWindowMin int           `json:"storm_window_min"`
}

func shortVersion(v string) string {
	f := strings.Fields(v)
	if len(f) == 0 {
		return ""
	}
	return f[len(f)-1]
}

// View geeft de stand van alle SeaweedFS-clusters.
func (s *Service) View(ctx context.Context) (View, error) {
	v := View{Clusters: []ClusterView{}, Weekday: int(FsckWeekday), Hour: FsckHour, StormLines: StormLines, StormWindowMin: StormWindowMin}
	ts, err := s.targets(ctx)
	if err != nil {
		return v, err
	}
	groups, order := byCluster(ts)
	now := s.Now()
	for _, id := range order {
		nodes := groups[id]
		c := ClusterView{ClusterID: id, Name: nodes[0].Cluster, Runs: []Run{}, Nodes: []NodeView{}, Versions: []string{}, Notices: []Notice{}}
		if t, _, _, ok := pickFsckNode(nodes); ok {
			c.FsckNode = t.Hostname
		}
		last, err := s.lastStarted(ctx, id)
		if err != nil {
			return v, err
		}
		c.NextRun = LastSlot(now, s.Loc).AddDate(0, 0, 7)
		if last.Before(LastSlot(now, s.Loc)) {
			c.NextRun = now
		}
		runs, err := s.runs(ctx, id, 8)
		if err != nil {
			return v, err
		}
		c.Runs = runs
		if fin, err := s.lastFinished(ctx, id); err == nil && fin != nil {
			c.Last = fin
		}
		s.mu.Lock()
		c.Running = s.running[id]
		for _, t := range nodes {
			n := NodeView{NodeID: t.NodeID, Hostname: t.Hostname, Online: t.Online, Version: shortVersion(t.Facts.Version), Roles: []string{}, Leader: isLeader(t)}
			for _, p := range t.Facts.Processes {
				if !slices.Contains(n.Roles, p.Role) {
					n.Roles = append(n.Roles, p.Role)
				}
			}
			if units := mountUnits(t.Facts); len(units) > 0 {
				mv := &MountView{Unit: units[0]}
				if st := s.mounts[t.NodeID]; st != nil {
					if st.m != nil {
						at := st.measuredAt
						mv.MeasuredAt, mv.Measure = &at, st.m
					}
					mv.Storm, mv.Error, mv.LastUnclean = st.storm, st.err, st.unclean
				}
				n.Mount = mv
				if mv.Storm {
					c.Notices = append(c.Notices, Notice{"crit", fmt.Sprintf("weed mount op %s: %d keer een chunk niet gevonden in %d min (404-storm)", t.Hostname, mv.Measure.Lines, StormWindowMin)})
				}
			}
			if n.Version != "" && !slices.Contains(c.Versions, n.Version) {
				c.Versions = append(c.Versions, n.Version)
			}
			c.Nodes = append(c.Nodes, n)
		}
		s.mu.Unlock()
		sort.Strings(c.Versions)
		if len(c.Versions) > 1 {
			c.Notices = append(c.Notices, Notice{"warn", "SeaweedFS draait niet overal dezelfde versie (" + strings.Join(c.Versions, ", ") + "); zet één vaste versie in het image van het cluster"})
		}
		if c.Last != nil && c.Last.Lost > 0 {
			c.Notices = append(c.Notices, Notice{"crit", fmt.Sprintf("%d bestanden in SeaweedFS missen chunks op alle kopieën (controle van %s)", c.Last.Lost, c.Last.StartedAt.In(s.Loc).Format("2/1 15:04"))})
		}
		if c.Last != nil && c.Last.Partial > 0 {
			c.Notices = append(c.Notices, Notice{"warn", fmt.Sprintf("%d bestanden in SeaweedFS missen chunks op een deel van de kopieën", c.Last.Partial)})
		}
		if len(runs) > 0 && runs[0].State == "failed" {
			c.Notices = append(c.Notices, Notice{"warn", "De laatste controle van SeaweedFS lukte niet: " + runs[0].Error})
		}
		v.Clusters = append(v.Clusters, c)
	}
	return v, nil
}

// runs geeft de laatste n runs van een cluster, zonder bestanden en uitvoer.
func (s *Service) runs(ctx context.Context, cluster uuid.UUID, n int) ([]Run, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, cluster_id, node_id, hostname, trigger, state, started_at, finished_at, lost, partial, '[]'::jsonb, error, ''
FROM seaweed_fsck_runs WHERE cluster_id = $1 ORDER BY started_at DESC LIMIT $2`, cluster, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetRun geeft één run met al zijn bestanden en de uitvoer.
func (s *Service) GetRun(ctx context.Context, id uuid.UUID) (Run, error) {
	r, err := scanRun(s.pool.QueryRow(ctx, `SELECT `+runCols+` FROM seaweed_fsck_runs WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return r, ErrNotFound
	}
	return r, err
}

// Notices geeft de aandachtspunten van alle clusters.
func (s *Service) Notices(ctx context.Context) []Notice {
	v, err := s.View(ctx)
	if err != nil {
		return nil
	}
	var out []Notice
	for _, c := range v.Clusters {
		for _, n := range c.Notices {
			out = append(out, Notice{n.Level, c.Name + ": " + n.Text})
		}
	}
	return out
}
