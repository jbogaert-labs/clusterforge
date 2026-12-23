// Package precopy is de plugin "Veiligheidskopie vóór een update" (idee
// Jonas 7/12, groen licht 8/12). Vóór een update die een databasemigratie
// kan bevatten, neemt ClusterForge een terugvalpunt:
//
//   - een dump (pg_dump of mariadb-dump) van elke database van het cluster,
//     standaard bij kleine databases (onder DumpLimit);
//   - een snapshot in Proxmox van elke node die verandert, standaard altijd
//     bij een migratie; bij een grote database is dat het terugvalpunt,
//     want een volledige dump duurt dan te lang.
//
// Bij Bijwerken staan twee vinkjes, "Snapshot vooraf" en "Dump vooraf";
// bij een update met een databasemigratie staan ze standaard aan. De
// snapshot gebruikt de bestaande cfupd-snapshots (rollout.snapshotBefore):
// een CT met een FUSE-mount bevriest niet (de host-agent weigert hem),
// pct snapshot heeft een harde timeout van 60 s, en een template met
// no_snapshot krijgt er geen. De dump gebruikt de bestaande dumps van de
// databases (components.dumpAll) met trigger preupdate; ze ruimen op zoals
// de nachtelijke dumps (na de bewaardagen van de database). Snapshots van
// ClusterForge ouder dan SnapshotKeepDays ruimt de lus van deze plugin op.
//
// Een update heeft een mogelijke databasemigratie als de templateversie of
// een versieparameter (version, image, *_version, *_ref) verandert en het
// cluster een database heeft. Of de app echt migreert, weet ClusterForge
// niet; bij twijfel liever een kopie te veel.
package precopy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/gitops"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/templates"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Plugin is de sleutel in de catalogus van plugins.
const Plugin = "veiligheidskopie"

// DumpLimit: boven deze grootte staat "Dump vooraf" standaard uit en is de
// snapshot het terugvalpunt (Jonas 7/12: ~5 GB).
const DumpLimit int64 = 5 << 30

// SnapshotKeepDays is hoe lang een snapshot van ClusterForge (cfupd…)
// blijft staan voor de lus hem opruimt.
const SnapshotKeepDays = 7

// TriggerPreUpdate is de trigger van een dump vóór een update; gelijk aan
// components.TriggerPreUpdate.
const TriggerPreUpdate = "preupdate"

// IsVersionParam zegt of een parameter een versie van de app is; dezelfde
// regel als TestVersionParamsRebuild.
func IsVersionParam(name string) bool {
	return name == "version" || name == "image" || strings.HasSuffix(name, "_version") || strings.HasSuffix(name, "_ref")
}

// Change is wat een update verandert, voor Assess.
type Change struct {
	// FromVersion en ToVersion zijn de templateversies; From leeg bij een
	// nieuw cluster.
	FromVersion, ToVersion string
	// Params zijn de namen van de gewijzigde parameters.
	Params []string
	// NoSnapshot: de template zet een snapshot vooraf uit.
	NoSnapshot bool
}

// Database is een database van het cluster met haar laatst gemeten
// grootte.
type Database struct {
	ComponentID uuid.UUID
	Engine      string
	Name        string
	// Bytes is de SQL van de nieuwste goede dump; 0 als die er niet is.
	Bytes int64
	Big   bool
}

// Advice is wat het venster Bijwerken toont en wat de vinkjes standaard
// zijn.
type Advice struct {
	// Migration: de update kan een databasemigratie bevatten.
	Migration bool
	// Reason zegt waarom, in een zin; leeg zonder migratie.
	Reason    string
	Databases []Database
	// Snapshot en Dump zijn de standaardstanden van de vinkjes.
	Snapshot, Dump bool
	// Notes zijn waarschuwingen, zoals een grote database of geen snapshot.
	Notes []string
}

// Service rekent het advies uit en ruimt oude snapshots op.
type Service struct {
	pool *pgxpool.Pool
	q    *store.Queries
	log  *slog.Logger
	// DeleteSnapshot verwijdert een snapshot van ClusterForge
	// (pvehost.DeleteUpdateSnapshot); zonder ruimt de lus niets op.
	DeleteSnapshot func(ctx context.Context, actor events.Actor, user *uuid.UUID, id uuid.UUID) (store.Job, error)
	// Now is de klok; tests zetten hem.
	Now func() time.Time
}

func NewService(pool *pgxpool.Pool, log *slog.Logger) *Service {
	return &Service{pool: pool, q: store.New(pool), log: log, Now: time.Now}
}

// dbEngine zegt of een onderdeel een database is.
func dbEngine(engine string) bool {
	return engine == protocol.DBMariaDB || engine == protocol.DBPostgreSQL
}

// Assess rekent het advies uit voor een update van cluster clusterID.
func (s *Service) Assess(ctx context.Context, clusterID uuid.UUID, ch Change) (Advice, error) {
	var a Advice
	comps, err := s.q.ListClusterComponents(ctx, clusterID)
	if err != nil {
		return a, err
	}
	latest, err := s.q.ListLatestDBDumps(ctx)
	if err != nil {
		return a, err
	}
	for _, r := range comps {
		c := r.ClusterComponent
		if !dbEngine(c.Engine) || c.AppliedRevision == nil {
			continue
		}
		found := false
		for _, d := range latest {
			if d.ComponentID != c.ID || strings.Contains(d.Database, "_herstel_") {
				continue
			}
			found = true
			a.Databases = append(a.Databases, Database{ComponentID: c.ID, Engine: c.Engine, Name: d.Database, Bytes: d.RawBytes, Big: d.RawBytes > DumpLimit})
		}
		if !found {
			a.Databases = append(a.Databases, Database{ComponentID: c.ID, Engine: c.Engine})
		}
	}
	applySnapshot := true
	if err := s.pool.QueryRow(ctx, `SELECT apply_snapshot FROM clusters WHERE id = $1`, clusterID).Scan(&applySnapshot); err != nil {
		return a, err
	}
	slices.SortFunc(a.Databases, func(x, y Database) int { return strings.Compare(x.Engine+"/"+x.Name, y.Engine+"/"+y.Name) })

	var why []string
	if ch.FromVersion != "" && ch.FromVersion != ch.ToVersion {
		why = append(why, fmt.Sprintf("de versie van de template gaat van %s naar %s", ch.FromVersion, ch.ToVersion))
	}
	var vp []string
	for _, p := range ch.Params {
		if IsVersionParam(p) {
			vp = append(vp, p)
		}
	}
	if len(vp) > 0 {
		why = append(why, "de versie van de app verandert ("+strings.Join(vp, ", ")+")")
	}
	a.Migration = len(why) > 0 && len(a.Databases) > 0
	if a.Migration {
		a.Reason = strings.Join(why, " en ") + "; de app kan bij het opstarten haar database migreren"
	}

	big := false
	for _, d := range a.Databases {
		big = big || d.Big
	}
	a.Snapshot = applySnapshot || a.Migration
	a.Dump = a.Migration && !big
	if ch.NoSnapshot {
		a.Notes = append(a.Notes, "Deze template zet een snapshot vooraf uit (een FUSE-mount in de CT bevriest niet); Snapshot vooraf doet hier niets.")
	}
	if a.Migration && big {
		n := "Een database is groter dan 5 GB: Dump vooraf staat daarom uit en de snapshot is het terugvalpunt. Vink de dump aan als je hem toch wilt (dat duurt lang)."
		if ch.NoSnapshot {
			n = "Een database is groter dan 5 GB en deze template neemt geen snapshot: er is geen snel terugvalpunt. Vink Dump vooraf aan of zorg zelf voor een back-up (PBS)."
		}
		a.Notes = append(a.Notes, n)
	}
	return a, nil
}

// ChangeOf haalt uit een plan van gitops wat Assess nodig heeft.
func ChangeOf(plan gitops.Plan, tpl *templates.Template) Change {
	ch := Change{FromVersion: plan.Template.From, ToVersion: plan.Template.To, NoSnapshot: tpl != nil && tpl.NoSnapshot}
	for _, f := range plan.Params {
		if name, ok := strings.CutPrefix(f.Field, "params."); ok {
			ch.Params = append(ch.Params, name)
		}
	}
	return ch
}

// ForApply is gitops.Service.PreCopy: bij een mogelijke databasemigratie
// het advies (snapshot aan, dump bij kleine databases), anders zoals
// vroeger. on zegt of de plugin aan staat.
func (s *Service) ForApply(on func() bool) func(ctx context.Context, clusterID uuid.UUID, plan gitops.Plan, tpl *templates.Template) (*bool, bool) {
	return func(ctx context.Context, clusterID uuid.UUID, plan gitops.Plan, tpl *templates.Template) (*bool, bool) {
		if on != nil && !on() {
			return nil, false
		}
		a, err := s.Assess(ctx, clusterID, ChangeOf(plan, tpl))
		if err != nil {
			s.log.Warn("safety copy: advice failed; the update follows the cluster", "cluster", clusterID, "err", err)
			return nil, false
		}
		if !a.Migration {
			return nil, false
		}
		snap := a.Snapshot
		return &snap, a.Dump
	}
}

// Copy is een veiligheidskopie van een cluster: een snapshot of een dump.
type Copy struct {
	Kind string // snapshot of dump
	ID   uuid.UUID
	// What is de node (snapshot) of de database (dump).
	What     string
	Name     string
	At       time.Time
	Status   string
	Bytes    int64
	Trigger  string
	JobID    *uuid.UUID
	Restore  string
	Href     string
	Expires  *time.Time
	Rollback bool
}

// Copies zijn de snapshots en dumps vóór updates van een cluster van de
// laatste dagen, nieuwste eerst, met hoe je terugzet.
func (s *Service) Copies(ctx context.Context, clusterID uuid.UUID) ([]Copy, error) {
	var out []Copy
	rows, err := s.pool.Query(ctx, `
		SELECT us.id, n.hostname, us.name, us.taken_at, us.rolled_back_at IS NOT NULL, us.job_id
		FROM update_snapshots us JOIN nodes n ON n.id = us.node_id
		WHERE n.cluster_id = $1 AND us.deleted_at IS NULL
		ORDER BY us.taken_at DESC LIMIT 50`, clusterID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var c Copy
		if err := rows.Scan(&c.ID, &c.What, &c.Name, &c.At, &c.Rollback, &c.JobID); err != nil {
			rows.Close()
			return nil, err
		}
		c.Kind, c.Status = "snapshot", "ok"
		exp := c.At.Add(SnapshotKeepDays * 24 * time.Hour)
		c.Expires = &exp
		c.Href = "/updates/snapshots"
		c.Restore = "Updates → Snapshots → Terugzetten: de gast gaat terug naar de toestand van vóór de update en start weer."
		out = append(out, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = s.pool.Query(ctx, `
		SELECT d.id, d.component_id, d.database, d.file, d.started_at, d.status::text, d.raw_bytes, d.trigger, d.job_id, cc.backup_keep_days
		FROM db_dumps d JOIN cluster_components cc ON cc.id = d.component_id
		WHERE d.cluster_id = $1 AND d.trigger = $2
		ORDER BY d.started_at DESC LIMIT 50`, clusterID, TriggerPreUpdate)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var c Copy
		var comp uuid.UUID
		var keep int32
		if err := rows.Scan(&c.ID, &comp, &c.What, &c.Name, &c.At, &c.Status, &c.Bytes, &c.Trigger, &c.JobID, &keep); err != nil {
			return nil, err
		}
		c.Kind = "dump"
		if keep > 0 {
			exp := c.At.Add(time.Duration(keep) * 24 * time.Hour)
			c.Expires = &exp
		}
		c.Href = fmt.Sprintf("/clusters/databases?id=%s&component=%s#dumps", clusterID, comp)
		c.Restore = "Databases → Dumps → Terugzetten: de dump komt in een nieuwe database naast de bestaande (" + c.What + "_herstel_<datum>), zodat je eerst kunt kijken."
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortStableFunc(out, func(x, y Copy) int { return y.At.Compare(x.At) })
	return out, nil
}

// Loop ruimt elk uur de snapshots van ClusterForge op die ouder zijn dan
// SnapshotKeepDays. Alleen als de plugin aan staat (main start hem via de
// catalogus).
func (s *Service) Loop(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		if n, err := s.Prune(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("cleaning up old snapshots failed", "err", err, "removed", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Prune zet het verwijderen van elke snapshot ouder dan SnapshotKeepDays in
// de wachtrij. Geeft hoeveel.
func (s *Service) Prune(ctx context.Context) (int, error) {
	if s.DeleteSnapshot == nil {
		return 0, nil
	}
	before := s.Now().Add(-SnapshotKeepDays * 24 * time.Hour)
	rows, err := s.pool.Query(ctx, `SELECT id FROM update_snapshots WHERE deleted_at IS NULL AND taken_at < $1 ORDER BY taken_at LIMIT 100`, before)
	if err != nil {
		return 0, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return 0, err
	}
	n := 0
	var errs []error
	for _, id := range ids {
		if _, err := s.DeleteSnapshot(ctx, events.System(), nil, id); err != nil {
			errs = append(errs, err)
			continue
		}
		n++
	}
	return n, errors.Join(errs...)
}
