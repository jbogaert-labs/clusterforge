package components

// 'Database erbij' bij Cluster uitrollen: een nieuw cluster krijgt meteen
// een database op al zijn nodes, om er een app naartoe te verhuizen. De
// wens gaat mee in de transactie van de uitrol; lukt de uitrol, dan plant
// ClusterForge de database en voegt haar toe, zoals 'Database toevoegen'.
// Houdt het plan haar tegen, dan staat de reden in het logboek.
//
// De database volgt nog geen VIP: het VIP van een uitgerold cluster hoort
// bij zijn template.
//
// Een template met een eigen database (Template.Database: homepage,
// cssthema, media ...) krijgt haar niet na, maar tijdens de uitrol, vóór de
// controle (databaseBeforeCheck, bug 14/12).

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// WithDeploy geeft wat de uitrol in zijn transactie doet om na afloop een
// database met deze engine toe te voegen.
func (s *Service) WithDeploy(engine string, ownVIP bool) (func(ctx context.Context, q *store.Queries, c store.Cluster, revision int32, j store.Job) error, error) {
	// PostgreSQL heeft een eigen VIP nodig: dat geeft alleen een template
	// (Template.Database.VIP); anders voeg je het toe als het cluster er is.
	if engine != protocol.DBMariaDB && (engine != protocol.DBPostgreSQL || !ownVIP) {
		if engine == protocol.DBPostgreSQL {
			return nil, &InvalidError{"database.engine", "PostgreSQL heeft een eigen VIP nodig; voeg het toe met Database toevoegen als het cluster er is"}
		}
		return nil, &InvalidError{"database.engine", "kies mariadb"}
	}
	return func(ctx context.Context, q *store.Queries, c store.Cluster, _ int32, j store.Job) error {
		if c.Type == "kubernetes" {
			return &InvalidError{"database", "een Kubernetes-cluster draait zijn databases in Kubernetes zelf; Database erbij is er voor clusters met keepalived, Docker of een eigen template"}
		}
		return q.InsertDeployDatabase(ctx, store.InsertDeployDatabaseParams{ClusterID: c.ID, Engine: engine, JobID: &j.ID, RequestedBy: j.RequestedBy})
	}, nil
}

// deployFinished voegt de database toe als de uitrol van een cluster dat
// erom vroeg gelukt is. Een mislukte uitrol houdt de wens vast voor als
// hij opnieuw gaat.
func (s *Service) deployFinished(ctx context.Context, j store.Job) {
	if j.ClusterID == nil || j.Status != store.JobStatusSucceeded {
		return
	}
	w, err := s.q.TakeDeployDatabase(ctx, *j.ClusterID)
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if err != nil {
		s.log.Error("reading the database after the rollout failed", "cluster", *j.ClusterID, "err", err)
		return
	}
	actor := events.System()
	if w.RequestedBy != nil {
		actor = events.User(*w.RequestedBy)
	}
	// Een template met een eigen database (zoals Zabbix) zet haar alleen op
	// de nodes van één rol; de proxy ernaast krijgt er geen.
	only, roleOnly, err := s.dep.DatabaseNodes(j)
	if err != nil {
		s.log.Error("reading the rollout for the database failed", "cluster", *j.ClusterID, "err", err)
	}
	if !roleOnly {
		only = nil
	}
	vip, err := s.dep.DatabaseVIP(j)
	if err != nil {
		s.log.Error("reading the database VIP failed", "cluster", w.ClusterID, "err", err)
	}
	_, reason, hosts := s.addAfterDeploy(ctx, actor, w, only, s.dep.DatabaseSettings(j), vip, false)
	if reason == "" {
		return
	}
	c, err := s.q.GetCluster(ctx, w.ClusterID)
	if err == nil {
		err = s.ev.Write(ctx, s.q, events.Event{
			Actor: actor, SubjectType: "cluster", SubjectID: c.ID.String(), ClusterID: &c.ID, Action: "cluster.database_not_added",
			Payload: map[string]any{"name": c.Name, "engine": w.Engine, "nodes": hosts, "reason": reason},
		})
	}
	if err != nil {
		s.log.Error("writing an event failed", "action", "cluster.database_not_added", "err", err)
	}
}

// addAfterDeploy plant de database op alle nodes van het cluster, of alleen
// op only als die niet leeg is, met settings als instellingen, en voegt haar
// toe; de reden als dat niet kan. inDeploy: zie add.
func (s *Service) addAfterDeploy(ctx context.Context, actor events.Actor, w store.DeployDatabase, only []uuid.UUID, settings map[string]any, vip string,
	inDeploy bool) (store.Job, string, []string) {
	cands, err := s.q.ListComponentCandidates(ctx, &w.ClusterID)
	if err != nil {
		return store.Job{}, err.Error(), nil
	}
	// Een samengesteld cluster (fase 9) kiest de instellingen zelf, zoals
	// buffer_pool; wat ontbreekt, krijgt de standaard.
	req := Request{Engine: w.Engine, Settings: settings, VIPAddress: vip}
	var hosts []string
	for _, r := range cands {
		if len(only) > 0 && !slices.Contains(only, r.ID) {
			continue
		}
		req.Nodes = append(req.Nodes, r.ID)
		hosts = append(hosts, r.Hostname)
	}
	p, err := s.Plan(ctx, w.ClusterID, req)
	var ie *InvalidError
	switch {
	case errors.As(err, &ie):
		return store.Job{}, ie.Msg, hosts
	case err != nil:
		return store.Job{}, err.Error(), hosts
	case p.Blocked:
		var msgs []string
		for _, f := range p.Findings {
			if f.Level == Blocked {
				msgs = append(msgs, f.Message)
			}
		}
		return store.Job{}, strings.Join(msgs, "; "), hosts
	}
	j, err := s.add(ctx, actor, w.ClusterID, req, p.Hash, inDeploy)
	if err != nil {
		var ce *ConflictError
		if errors.As(err, &ce) {
			return store.Job{}, ce.Msg, hosts
		}
		return store.Job{}, err.Error(), hosts
	}
	return j, "", hosts
}

// DeployDatabaseRetry is hoe lang de uitrol de gebruikers van de template
// blijft proberen te maken na de database: Patroni kiest net na het
// toevoegen soms nog zijn primary.
var DeployDatabaseRetry = 2 * time.Minute

// databaseBeforeCheck zet de database die de template van uitrol j
// meebrengt (Template.Database) vóór de controle (bug 14/12): keepalived
// zet het VIP van zo'n app pas als de database antwoordt, en de app start
// pas met haar gebruiker. De database komt erbij zoals 'Database toevoegen'
// (een eigen taak, die de uitrol afwacht), daarna lopen de instructies van
// de template (db_user ...). Een opnieuw gestarte uitrol neemt een database
// die er al is gewoon mee. Een template zonder eigen database: niets.
func (s *Service) databaseBeforeCheck(ctx context.Context, j store.Job, logf func(string, ...any), flush func()) error {
	if j.ClusterID == nil {
		return nil
	}
	clusterID := *j.ClusterID
	only, roleOnly, err := s.dep.DatabaseNodes(j)
	if err != nil || !roleOnly {
		return err
	}
	rows, err := s.q.ListClusterComponents(ctx, clusterID)
	if err != nil {
		return err
	}
	var comp *store.ClusterComponent
	for _, r := range rows {
		c := r.ClusterComponent
		if c.Engine == protocol.DBPostgreSQL || c.Engine == protocol.DBMariaDB {
			comp = &c
		}
	}
	var jobID *uuid.UUID
	switch {
	case comp != nil && comp.AppliedRevision != nil:
		logf("de database staat er al (%s)", comp.Engine)
		// Een wens van de uitrol hoort er dan niet meer bij.
		_, _ = s.q.TakeDeployDatabase(ctx, clusterID)
	case comp != nil:
		jobID = comp.JobID
	default:
		w, err := s.q.TakeDeployDatabase(ctx, clusterID)
		if errors.Is(err, pgx.ErrNoRows) {
			// Zonder wens (bv. een uitrol uit GitOps): de template brengt haar
			// database altijd mee.
			d, derr := s.dep.Desired(ctx, clusterID)
			if derr != nil {
				return derr
			}
			w, err = store.DeployDatabase{ClusterID: clusterID, Engine: d.Template.Database.Engine, JobID: &j.ID, RequestedBy: j.RequestedBy}, nil
		}
		if err != nil {
			return err
		}
		actor := events.System()
		if w.RequestedBy != nil {
			actor = events.User(*w.RequestedBy)
		}
		vip, err := s.dep.DatabaseVIP(j)
		if err != nil {
			return err
		}
		logf("database toevoegen: %s op %d nodes, VIP %s", w.Engine, len(only), vip)
		flush()
		dj, reason, hosts := s.addAfterDeploy(ctx, actor, w, only, s.dep.DatabaseSettings(j), vip, true)
		if reason != "" {
			// De wens blijft voor als de uitrol opnieuw gaat.
			if err := s.q.InsertDeployDatabase(ctx, store.InsertDeployDatabaseParams{ClusterID: w.ClusterID, Engine: w.Engine, JobID: w.JobID, RequestedBy: w.RequestedBy}); err != nil {
				s.log.Error("restoring the database desired state failed", "cluster", clusterID, "err", err)
			}
			return fmt.Errorf("de database kan er niet bij (%s): %s", strings.Join(hosts, ", "), reason)
		}
		jobID = &dj.ID
	}
	if jobID != nil {
		logf("wachten op de taak die de database toevoegt (%s)", jobID)
		flush()
		if err := s.waitJob(ctx, *jobID); err != nil {
			return err
		}
		logf("de database draait")
	}
	rows, err = s.q.ListClusterComponents(ctx, clusterID)
	if err != nil {
		return err
	}
	compID := uuid.Nil
	for _, r := range rows {
		if r.ClusterComponent.AppliedRevision != nil && (r.ClusterComponent.Engine == protocol.DBPostgreSQL || r.ClusterComponent.Engine == protocol.DBMariaDB) {
			compID = r.ClusterComponent.ID
		}
	}
	if compID == uuid.Nil {
		return errors.New("de database is niet toegepast; kijk de taak Database toevoegen na")
	}
	_, steps, err := s.recipeSteps(ctx, clusterID)
	if err != nil || len(steps) == 0 {
		return err
	}
	flush()
	deadline := time.Now().Add(DeployDatabaseRetry)
	for {
		res, err := s.RunRecipeDatabase(ctx, clusterID, compID, steps)
		for _, r := range res {
			logf("%s: %s", r.Node, r.Message)
		}
		var ce *ConflictError
		if err == nil || !errors.As(err, &ce) || time.Now().After(deadline) {
			ev := events.Event{Actor: events.System(), SubjectType: "cluster", SubjectID: clusterID.String(), ClusterID: &clusterID,
				Action: "cluster.recipe_database", Payload: map[string]any{"steps": len(res)}}
			if err != nil {
				ev.Action = "cluster.recipe_database_failed"
				ev.Payload = map[string]any{"steps": len(res), "error": err.Error()}
			}
			if werr := s.ev.Write(ctx, s.q, ev); werr != nil {
				s.log.Error("writing an event failed", "action", ev.Action, "err", werr)
			}
			if err != nil {
				return fmt.Errorf("gebruikers van de database maken: %w", err)
			}
			return nil
		}
		logf("nog niet: %s", ce.Msg)
		flush()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(s.Poll):
		}
	}
}

// waitJob wacht tot taak id klaar is; een fout als ze niet lukte.
func (s *Service) waitJob(ctx context.Context, id uuid.UUID) error {
	for {
		s.jobs.RunChild(id)
		r, err := s.q.GetJob(ctx, id)
		if err != nil {
			return err
		}
		switch r.Job.Status {
		case store.JobStatusSucceeded:
			return nil
		case store.JobStatusFailed, store.JobStatusCanceled:
			return fmt.Errorf("de taak %s mislukte: %s", r.Job.Title, r.Job.Error)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(s.Poll):
		}
	}
}
