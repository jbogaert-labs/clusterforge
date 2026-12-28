// Package secupdates is de plugin beveiligingsupdates (13/12): per cluster
// een automatische rolling-ronde die alleen de pakketten met een open,
// oplosbare CVE bijwerkt. De ronde is een gewone clusterupdate
// (updates.Start): één node tegelijk, de VIP-houder als laatste na een
// failover, met een snapshot vooraf als het updatebeleid dat vraagt.
//
//   - Pakketten met een KEV-CVE (actief misbruikt) gaan meteen, hoogstens
//     elke KEVEvery per groep; de rest in het updatevenster van het cluster
//     (Updates → Automatisch), één keer per venster.
//   - Proxmox-hosts doen nooit mee: die blijven bij de beheerder en staan alleen
//     als voorstel op de pagina. OPNsense en TrueNAS ook niet.
//   - Een cluster met automatisch bijwerken op "uit" doet niet mee.
//   - Een agent zonder AptOnlySince zou alles bijwerken: de groep wacht.
//   - Op media-clusters (template media-platform) ook de Docker-images, in
//     het venster, met opruimen van de oude images.
package secupdates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/freeze"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/updates"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// MediaTemplate is de template waarvan de clusters ook hun Docker-images
// bijwerken.
const MediaTemplate = "media-platform"

// Service plant en start de rondes.
type Service struct {
	pool *pgxpool.Pool
	upd  *updates.Service
	ev   *events.Writer
	Now  func() time.Time
	// KEVEvery is hoe vaak een groep met KEV-pakketten buiten het venster
	// mag beginnen.
	KEVEvery time.Duration
	// Every is hoe vaak de lus kijkt.
	Every time.Duration
	// Freeze and FreezeKEV hold the rounds back during a change freeze
	// (plugin wijzigingsstop): the rounds in the window, and the rounds for
	// exploited vulnerabilities that go outside it. The zero value holds
	// nothing.
	Freeze    freeze.Gate
	FreezeKEV freeze.Gate
	mu        sync.Mutex
}

func NewService(pool *pgxpool.Pool, upd *updates.Service, ev *events.Writer) *Service {
	return &Service{pool: pool, upd: upd, ev: ev, Now: time.Now, KEVEvery: 6 * time.Hour, Every: time.Minute}
}

// Settings zijn de instellingen van de plugin.
type Settings struct {
	KEVNow      bool       `json:"kev_now"`
	DockerMedia bool       `json:"docker_media"`
	UpdatedAt   *time.Time `json:"updated_at,omitempty"`
}

// Run is de laatste ronde van een groep.
type Run struct {
	StartedAt time.Time  `json:"started_at"`
	JobID     *uuid.UUID `json:"job_id,omitempty"`
	KEV       bool       `json:"kev"`
	Packages  []string   `json:"packages"`
	Docker    bool       `json:"docker"`
	Note      string     `json:"note"`
}

// Group is een cluster, of een node zonder cluster.
type Group struct {
	Key       string     `json:"key"`
	ClusterID *uuid.UUID `json:"cluster_id,omitempty"`
	Name      string     `json:"name"`
	Env       string     `json:"env,omitempty"`
	Nodes     []string   `json:"nodes"`
	Packages  []string   `json:"packages"`
	// KEVPackages zijn de pakketten met een actief misbruikte CVE.
	KEVPackages []string `json:"kev_packages"`
	CVEs        int      `json:"cves"`
	Docker      bool     `json:"docker"`
	// State: "klaar" (begint in het venster), "nu" (begint bij de volgende
	// tik), "wacht" (eerst iets oplossen), "uit" of "voorstel".
	State     string     `json:"state"`
	Reason    string     `json:"reason,omitempty"`
	NextStart *time.Time `json:"next_start,omitempty"`
	Last      *Run       `json:"last,omitempty"`

	nodeIDs []uuid.UUID
	due     bool
	kevDue  bool
	snap    bool
}

// Overview is wat de pagina toont.
type Overview struct {
	Settings  Settings `json:"settings"`
	Groups    []Group  `json:"groups"`
	Proposals []Group  `json:"proposals"`
}

// FieldError is een fout in de invoer.
type FieldError struct{ Msg string }

func (e *FieldError) Error() string { return e.Msg }

// Settings leest de instellingen; zonder rij de standaard (alles aan).
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	st := Settings{KEVNow: true, DockerMedia: true}
	var at time.Time
	err := s.pool.QueryRow(ctx, `SELECT kev_now, docker_media, updated_at FROM security_update_settings`).Scan(&st.KEVNow, &st.DockerMedia, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	st.UpdatedAt = &at
	return st, nil
}

// SetSettings bewaart de instellingen.
func (s *Service) SetSettings(ctx context.Context, actor events.Actor, userID *uuid.UUID, st Settings) (Settings, error) {
	if _, err := s.pool.Exec(ctx, `INSERT INTO security_update_settings (id, kev_now, docker_media, updated_by, updated_at) VALUES (true, $1, $2, $3, now())
ON CONFLICT (id) DO UPDATE SET kev_now = excluded.kev_now, docker_media = excluded.docker_media, updated_by = excluded.updated_by, updated_at = now()`,
		st.KEVNow, st.DockerMedia, userID); err != nil {
		return Settings{}, err
	}
	if s.ev != nil {
		_ = s.ev.Write(ctx, nil, events.Event{Actor: actor, SubjectType: "settings", SubjectID: "security_updates",
			Action: "updates.security_settings", Payload: map[string]any{"kev_now": st.KEVNow, "docker_media": st.DockerMedia}})
	}
	return s.Settings(ctx)
}

// nodeWork is wat er op één node bij te werken valt.
type nodeWork struct {
	pkgs []string
	kev  []string
	cves int
}

// work leest de open, oplosbare CVE-bevindingen per node.
func (s *Service) work(ctx context.Context) (map[uuid.UUID]*nodeWork, error) {
	rows, err := s.pool.Query(ctx, `SELECT node_id, detail FROM security_findings
WHERE kind = 'cve' AND status = 'open' AND node_id IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]*nodeWork{}
	for rows.Next() {
		var id uuid.UUID
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var d struct {
			Binaries []string `json:"binaries"`
			Fixable  int      `json:"fixable"`
			KEV      int      `json:"kev"`
		}
		if json.Unmarshal(raw, &d) != nil || d.Fixable == 0 || len(d.Binaries) == 0 {
			continue
		}
		w := out[id]
		if w == nil {
			w = &nodeWork{}
			out[id] = w
		}
		w.cves += d.Fixable
		for _, b := range d.Binaries {
			if !slices.Contains(w.pkgs, b) {
				w.pkgs = append(w.pkgs, b)
			}
			if d.KEV > 0 && !slices.Contains(w.kev, b) {
				w.kev = append(w.kev, b)
			}
		}
	}
	return out, rows.Err()
}

func (s *Service) lastRuns(ctx context.Context) (map[string]*Run, error) {
	rows, err := s.pool.Query(ctx, `SELECT group_key, started_at, job_id, kev, packages, docker, note FROM security_update_runs`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]*Run{}
	for rows.Next() {
		var key string
		r := &Run{}
		if err := rows.Scan(&key, &r.StartedAt, &r.JobID, &r.KEV, &r.Packages, &r.Docker, &r.Note); err != nil {
			return nil, err
		}
		out[key] = r
	}
	return out, rows.Err()
}

func (s *Service) mediaClusters(ctx context.Context) (map[uuid.UUID]bool, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM clusters WHERE template_name = $1`, MediaTemplate)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]bool{}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// Plan geeft per groep wat er bij te werken valt en wanneer.
func (s *Service) Plan(ctx context.Context) (Overview, error) {
	now := s.Now()
	set, err := s.Settings(ctx)
	if err != nil {
		return Overview{}, err
	}
	nodes, err := s.upd.Overview(ctx)
	if err != nil {
		return Overview{}, err
	}
	work, err := s.work(ctx)
	if err != nil {
		return Overview{}, err
	}
	last, err := s.lastRuns(ctx)
	if err != nil {
		return Overview{}, err
	}
	media, err := s.mediaClusters(ctx)
	if err != nil {
		return Overview{}, err
	}
	pol, err := s.upd.Policies(ctx)
	if err != nil {
		return Overview{}, err
	}
	policy := map[uuid.UUID]updates.ClusterPolicy{}
	for _, cp := range pol.Clusters {
		policy[cp.ClusterID] = cp
	}

	ov := Overview{Settings: set, Groups: []Group{}, Proposals: []Group{}}
	groups := map[string]*Group{}
	var order []string
	members := map[string][]updates.Node{}
	for _, n := range nodes {
		if n.PVEHost {
			// Proxmox-hosts: updates en herstarts blijven bij de beheerder.
			if w := work[n.NodeID]; w != nil {
				g := Group{Key: "node:" + n.NodeID.String(), Name: n.Hostname, Nodes: []string{n.Hostname}, Packages: sorted(w.pkgs),
					KEVPackages: sorted(w.kev), CVEs: w.cves, State: "voorstel",
					Reason: "Proxmox-host: bijwerken en herstarten doe je zelf (Proxmox → Host-updates)"}
				ov.Proposals = append(ov.Proposals, g)
			}
			continue
		}
		key, name := "node:"+n.NodeID.String(), n.Hostname
		if n.ClusterID != nil {
			key, name = "cluster:"+n.ClusterID.String(), n.ClusterName
		}
		g := groups[key]
		if g == nil {
			g = &Group{Key: key, ClusterID: n.ClusterID, Name: name, Env: n.ClusterEnv, Last: last[key]}
			groups[key] = g
			order = append(order, key)
		}
		g.Nodes = append(g.Nodes, n.Hostname)
		g.nodeIDs = append(g.nodeIDs, n.NodeID)
		members[key] = append(members[key], n)
		if w := work[n.NodeID]; w != nil {
			g.CVEs += w.cves
			for _, p := range w.pkgs {
				if !slices.Contains(g.Packages, p) {
					g.Packages = append(g.Packages, p)
				}
			}
			for _, p := range w.kev {
				if !slices.Contains(g.KEVPackages, p) {
					g.KEVPackages = append(g.KEVPackages, p)
				}
			}
		}
		if n.ClusterID != nil && media[*n.ClusterID] && set.DockerMedia && n.Docker != nil && len(n.Docker.Projects) > 0 {
			g.Docker = true
		}
	}
	for _, key := range order {
		g := groups[key]
		if len(g.Packages) == 0 && !g.Docker {
			continue
		}
		g.Packages, g.KEVPackages = sorted(g.Packages), sorted(g.KEVPackages)
		s.decide(ctx, now, g, members[key], policy, set)
		ov.Groups = append(ov.Groups, *g)
	}
	sort.SliceStable(ov.Groups, func(i, j int) bool {
		a, b := ov.Groups[i], ov.Groups[j]
		if (len(a.KEVPackages) > 0) != (len(b.KEVPackages) > 0) {
			return len(a.KEVPackages) > 0
		}
		return a.Name < b.Name
	})
	return ov, nil
}

// decide zet State, Reason en NextStart, en of de groep nu aan de beurt is.
func (s *Service) decide(ctx context.Context, now time.Time, g *Group, nodes []updates.Node, policy map[uuid.UUID]updates.ClusterPolicy, set Settings) {
	g.snap = true
	if g.ClusterID != nil {
		if cp, ok := policy[*g.ClusterID]; ok {
			if cp.Mode == updates.ModeOff {
				g.State, g.Reason = "uit", "automatisch bijwerken staat uit voor dit cluster (Updates → Automatisch)"
				return
			}
			g.snap = cp.Effective.Snapshot
		}
	}
	var problems []string
	for _, n := range nodes {
		switch {
		case !n.Online:
			problems = append(problems, n.Hostname+" is niet verbonden")
		case n.Protocol < protocol.AptOnlySince:
			problems = append(problems, fmt.Sprintf("de agent op %s heeft protocol %d (nodig: %d; Nodes → Agents bijwerken)", n.Hostname, n.Protocol, protocol.AptOnlySince))
		}
	}
	if len(problems) > 0 {
		g.State, g.Reason = "wacht", strings.Join(problems, "; ")
		return
	}
	// A change freeze holds the round back, not the button: the state stays
	// "klaar", so an admin can still start it by hand.
	if len(g.KEVPackages) > 0 && set.KEVNow && (g.Last == nil || now.Sub(g.Last.StartedAt) >= s.KEVEvery) {
		if s.FreezeKEV.Hold(ctx, g.Name) == "" {
			g.State, g.Reason, g.due, g.kevDue = "nu", "KEV-pakketten (actief misbruikt) gaan meteen", true, true
			return
		}
		// Held back: the group goes with the round in the window, as
		// without "KEV meteen".
	}
	w := s.upd.WindowFor(ctx, g.ClusterID, g.Env)
	start, end := w.Next(now)
	if start.IsZero() {
		g.State, g.Reason = "wacht", "geen updatevenster"
		return
	}
	if !now.Before(start) && now.Before(end) && (g.Last == nil || g.Last.StartedAt.Before(start)) {
		if why := s.Freeze.Hold(ctx, g.Name); why != "" {
			g.State, g.Reason = "klaar", why
			return
		}
		g.NextStart = &start
		g.State, g.Reason, g.due = "nu", "in het updatevenster", true
		return
	}
	if why := s.Freeze.Reason(ctx); why != "" {
		// The next window may fall inside the freeze: no moment to show.
		g.State, g.Reason = "klaar", why
		return
	}
	g.NextStart = &start
	g.State, g.Reason = "klaar", "begint in het volgende updatevenster"
}

// Tick start de groepen die aan de beurt zijn.
func (s *Service) Tick(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ov, err := s.Plan(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, g := range ov.Groups {
		if !g.due {
			continue
		}
		if _, err := s.start(ctx, events.System(), g, g.kevDue); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", g.Name, err))
		}
	}
	return errors.Join(errs...)
}

// RunNow start een groep meteen, buiten het venster (beheerder).
func (s *Service) RunNow(ctx context.Context, actor events.Actor, key string) (*uuid.UUID, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ov, err := s.Plan(ctx)
	if err != nil {
		return nil, err
	}
	for _, g := range ov.Groups {
		if g.Key != key {
			continue
		}
		switch g.State {
		case "uit", "wacht":
			return nil, &updates.ConflictError{Msg: g.Reason}
		}
		return s.start(ctx, actor, g, false)
	}
	return nil, &FieldError{"geen groep met beveiligingsupdates: " + key}
}

// start begint de ronde van een groep. Ook bij een KEV-ronde gaan alle
// oplosbare pakketten mee, zodat de nodes in één keer bij zijn; Docker
// alleen in het venster (of op vraag).
func (s *Service) start(ctx context.Context, actor events.Actor, g Group, kevOnly bool) (*uuid.UUID, error) {
	req := updates.Request{Snapshot: g.snap, Auto: true}
	if g.ClusterID != nil {
		req.ClusterID = g.ClusterID
	} else {
		req.NodeIDs = g.nodeIDs
	}
	if len(g.Packages) > 0 {
		req.Apt = &updates.Apt{Only: g.Packages}
	}
	if g.Docker && !kevOnly {
		req.Docker = &updates.Docker{Prune: true}
	}
	if req.Apt == nil && req.Docker == nil {
		return nil, nil
	}
	record := func(job *uuid.UUID, note string) error {
		_, err := s.pool.Exec(ctx, `INSERT INTO security_update_runs (group_key, started_at, job_id, kev, packages, docker, note)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (group_key) DO UPDATE SET started_at = excluded.started_at, job_id = excluded.job_id, kev = excluded.kev,
  packages = excluded.packages, docker = excluded.docker, note = excluded.note`,
			g.Key, s.Now(), job, len(g.KEVPackages) > 0, g.Packages, req.Docker != nil, note)
		return err
	}
	ordered, err := s.upd.Select(ctx, req)
	if err == nil {
		var started []startedJob
		started, err = s.startJobs(ctx, actor, req, ordered)
		if err == nil && len(started) > 0 {
			id := started[0]
			if s.ev != nil {
				ev := events.Event{Actor: actor, SubjectType: "cluster", Action: "updates.security_started",
					Payload: map[string]any{"name": g.Name, "packages": g.Packages, "kev": g.KEVPackages, "docker": req.Docker != nil, "job_id": id.String()}}
				if g.ClusterID != nil {
					ev.SubjectID, ev.ClusterID = g.ClusterID.String(), g.ClusterID
				} else {
					ev.SubjectType, ev.SubjectID = "node", g.nodeIDs[0].String()
				}
				_ = s.ev.Write(ctx, nil, ev)
			}
			slog.Default().Info("beveiligingsupdates gestart", "group", g.Name, "packages", len(g.Packages), "kev", len(g.KEVPackages), "job", id)
			return &id, record(&id, "")
		}
		if err == nil {
			return nil, nil
		}
	}
	var ce *updates.ConflictError
	var busy jobs.BusyError
	switch {
	case errors.As(err, &busy):
		// Er loopt al een taak op het cluster; de volgende tik opnieuw.
		return nil, nil
	case errors.As(err, &ce):
		return nil, record(nil, "overgeslagen: "+ce.Msg)
	}
	return nil, err
}

type startedJob = uuid.UUID

func (s *Service) startJobs(ctx context.Context, actor events.Actor, req updates.Request, nodes []updates.Node) ([]startedJob, error) {
	started, skipped, err := s.upd.Start(ctx, actor, req, nodes)
	if err != nil {
		return nil, err
	}
	if len(started) == 0 && len(skipped) > 0 {
		// Er loopt al een taak op het cluster: de volgende tik opnieuw.
		slog.Default().Info("beveiligingsupdates wachten", "reason", strings.Join(skipped, "; "))
	}
	out := make([]startedJob, 0, len(started))
	for _, j := range started {
		out = append(out, j.ID)
	}
	return out, nil
}

// Loop kijkt elke Every of er een groep aan de beurt is.
func (s *Service) Loop(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(2 * time.Minute):
	}
	t := time.NewTicker(s.Every)
	defer t.Stop()
	for {
		if err := s.Tick(ctx); err != nil && ctx.Err() == nil {
			slog.Default().Warn("beveiligingsupdates", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func sorted(in []string) []string {
	out := slices.Clone(in)
	slices.Sort(out)
	if out == nil {
		out = []string{}
	}
	return out
}
