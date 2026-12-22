package databases

// Replica's van Patroni bewaken en zelf opnieuw opbouwen (incident 6/12,
// akkoord Jonas 7/12 00:12). clusterforge-01 stond op tijdlijn 2 met ~30 GB
// achterstand (de WAL was al weg) en clusterforge-03 op een afgesplitste
// tijdlijn: geen van beide repliceerde nog, dus de database had feitelijk
// geen HA meer, zonder dat iemand het zag.
//
//   - Een replica die niet streamt, niet draait of meer dan PGReplicaLagBytes
//     achterloopt, geeft na PGReplicaAlarmAfter een alarm (eens, tot ze weer
//     gezond is).
//   - Streamt ze PGReplicaReinitAfter lang niet (of zit ze op een oudere
//     tijdlijn dan de leader), dan bouwt ClusterForge haar opnieuw op vanaf
//     de leader: POST /reinitialize op de Patroni van die replica (stand
//     auto). Eén replica tegelijk per cluster, nooit de leader, alleen als er
//     een gezonde leader is, en per node hoogstens eens per
//     PGReplicaReinitCooldown.
//
// De gegevens komen uit db_servers (de status die de agents elke minuut
// sturen), dus er is geen nieuwere agent voor nodig.
//
// Aanvulling 7/12 (Jonas): authentik-extern-3 (6,4 GB achter, slot
// inactief) en jbogaerthomepage2 (2,3 GB) bleven "running" zonder ooit
// "streaming" te worden, terwijl de primary de WAL voor hun slot vasthield.
//   - Een replica die "running" zegt terwijl een andere replica van dezelfde
//     Patroni "streaming" zegt (of die zelf een replication_state heeft
//     anders dan streaming), streamt niet.
//   - Een replica die niet streaming zegt, meer dan PGReplicaLagBytes
//     achterloopt en na PGReplicaReinitAfter niet ingelopen is, wordt ook
//     opnieuw opgebouwd.
//   - Aanvulling 22/12: met maar één replica zegt geen andere "streaming",
//     en onder PGReplicaLagBytes viel een replica waarvan de WAL weg is
//     (lang uit geweest) niet op. De agent leest het nu uit PostgreSQL
//     (protocol.DBReplicationStopped).
//   - Met Reinit (de server zet het op components.AutoReinit) maakt
//     ClusterForge eerst een back-up van elke database op de primary, en
//     meldt het daarna hoe het afliep.

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

const (
	PGReplicaLagBytes       = int64(1 << 30)
	PGReplicaAlarmAfter     = 5 * time.Minute
	PGReplicaReinitAfter    = 10 * time.Minute
	PGReplicaReinitCooldown = 6 * time.Hour
	// PGReplicaBusy: zolang een heropbouw jonger is en die replica nog niet
	// gezond, begint ClusterForge in dat cluster geen tweede.
	PGReplicaBusy = 30 * time.Minute
	// pgReplicaFresh: oudere gegevens van een node tellen niet.
	pgReplicaFresh = 3 * time.Minute
)

type pgReplicaState struct {
	mu      sync.Mutex
	nodes   map[uuid.UUID]*pgReplicaTrack
	reinits map[string]pgReinit // per cluster (scope)
}

type pgReplicaTrack struct {
	badSince   time.Time
	alarmed    bool
	lastReinit time.Time
	// lagStart is de achterstand toen het probleem begon; loopt ze niet in,
	// dan helpt wachten niet.
	lagStart *int64
}

// reset begint de wachttijd opnieuw; een gegeven alarm blijft gegeven.
func (t *pgReplicaTrack) reset() {
	if t != nil {
		t.badSince, t.lagStart = time.Time{}, nil
	}
}

type pgReinit struct {
	node uuid.UUID
	at   time.Time
}

// pgMember is één node met Patroni uit db_servers.
type pgMember struct {
	NodeID    uuid.UUID
	Hostname  string
	ClusterID *uuid.UUID
	Cluster   string
	Mode      string
	Fresh     bool
	Patroni   protocol.DBPatroni
}

type pgReplicaAction struct {
	Kind   string // alarm, resolved, reinit
	Member pgMember
	Reason string
	key    string
}

// streams zegt of een replica volgens Patroni van de leader streamt.
func streams(p protocol.DBPatroni) bool {
	return p.State == "streaming" || p.Replication == "streaming"
}

// replicaProblem zegt wat er mis is met een replica, "" als niets; stuck is
// true als ze niet meer repliceert (en niet alleen achterloopt).
//
// knowsStreaming: deze Patroni zegt "streaming" bij een replica die
// streamt (een andere replica van hetzelfde cluster doet het), dus
// "running" zonder streaming betekent dat ze niet repliceert.
func replicaProblem(m, leader pgMember, knowsStreaming bool) (reason string, stuck bool) {
	p := m.Patroni
	switch {
	case p.State != "running" && p.State != "streaming":
		return fmt.Sprintf("Patroni zegt %q in plaats van running", orDash(p.State)), true
	case p.Replication == protocol.DBReplicationStopped:
		return fmt.Sprintf("draait, maar krijgt geen WAL van %s; stond ze lang uit, dan is de WAL die ze mist daar al opgeruimd", leader.Hostname), true
	case p.Replication != "" && p.Replication != "streaming":
		return fmt.Sprintf("repliceert niet (%s)", p.Replication), true
	case knowsStreaming && !streams(p):
		return fmt.Sprintf("Patroni zegt %q en niet streaming: de replica haalt geen WAL van %s", p.State, leader.Hostname), true
	case leader.Patroni.Timeline > 0 && p.Timeline > 0 && p.Timeline < leader.Patroni.Timeline:
		return fmt.Sprintf("staat op tijdlijn %d, de leader %s op %d", p.Timeline, leader.Hostname, leader.Patroni.Timeline), true
	case p.LagBytes != nil && *p.LagBytes > PGReplicaLagBytes:
		return fmt.Sprintf("loopt %d MB achter op %s", *p.LagBytes>>20, leader.Hostname), false
	}
	return "", false
}

// pgReplicaStep beslist per cluster (één scope) wat er moet gebeuren.
func (st *pgReplicaState) step(key string, members []pgMember, now time.Time) []pgReplicaAction {
	if st.nodes == nil {
		st.nodes = map[uuid.UUID]*pgReplicaTrack{}
	}
	if st.reinits == nil {
		st.reinits = map[string]pgReinit{}
	}
	var leaders []pgMember
	for _, m := range members {
		if m.Fresh && m.Patroni.Role == "primary" && m.Patroni.State == "running" {
			leaders = append(leaders, m)
		}
	}
	// Zonder precies één gezonde leader zegt een replica niets; dat is een
	// ander alarm (database_down).
	if len(leaders) != 1 {
		// De tijd zonder leader telt niet mee: na een uitval van alles krijgt
		// een replica eerst de kans om weer aan te sluiten.
		for _, m := range members {
			st.nodes[m.NodeID].reset()
		}
		return nil
	}
	leader := leaders[0]
	knowsStreaming := false
	for _, m := range members {
		if m.NodeID != leader.NodeID && m.Fresh && streams(m.Patroni) {
			knowsStreaming = true
		}
	}
	var acts []pgReplicaAction
	busy := false
	if r, ok := st.reinits[key]; ok && now.Sub(r.at) < PGReplicaBusy {
		busy = true
	}
	for _, m := range members {
		if m.NodeID == leader.NodeID || !m.Fresh || m.Patroni.Role == "primary" {
			// Ook de tijd dat de node zelf uit stond, telt niet mee.
			st.nodes[m.NodeID].reset()
			continue
		}
		t := st.nodes[m.NodeID]
		if t == nil {
			t = &pgReplicaTrack{}
			st.nodes[m.NodeID] = t
		}
		reason, stuck := replicaProblem(m, leader, knowsStreaming)
		if reason == "" {
			if t.alarmed {
				acts = append(acts, pgReplicaAction{Kind: "resolved", Member: m, Reason: "repliceert weer van " + leader.Hostname})
			}
			if r, ok := st.reinits[key]; ok && r.node == m.NodeID {
				delete(st.reinits, key)
				busy = false
			}
			t.badSince, t.alarmed, t.lagStart = time.Time{}, false, nil
			continue
		}
		if t.badSince.IsZero() {
			t.badSince = now
			t.lagStart = m.Patroni.LagBytes
		}
		bad := now.Sub(t.badSince)
		// Alleen achterlopen, zonder dat Patroni streaming zegt: na
		// PGReplicaReinitAfter zonder in te lopen telt het als vast (de WAL
		// is er misschien al niet meer). Een replica die streamt, haalt nog
		// WAL en blijft staan.
		if !stuck && !streams(m.Patroni) && bad >= PGReplicaReinitAfter && m.Patroni.LagBytes != nil && t.lagStart != nil && *m.Patroni.LagBytes >= *t.lagStart {
			stuck = true
			reason += fmt.Sprintf(" en liep in %s niet in", bad.Truncate(time.Minute))
		}
		if bad >= PGReplicaAlarmAfter && !t.alarmed {
			t.alarmed = true
			acts = append(acts, pgReplicaAction{Kind: "alarm", Member: m, Reason: reason})
		}
		if stuck && m.Mode == SelfHealAuto && bad >= PGReplicaReinitAfter && !busy && now.Sub(t.lastReinit) >= PGReplicaReinitCooldown {
			t.lastReinit = now
			st.reinits[key] = pgReinit{node: m.NodeID, at: now}
			busy = true
			acts = append(acts, pgReplicaAction{Kind: "reinit", Member: m, key: key,
				Reason: reason + fmt.Sprintf("; al %s, opnieuw opbouwen vanaf %s", bad.Truncate(time.Minute), leader.Hostname)})
		}
	}
	return acts
}

// CheckPGReplicas bekijkt de replica's van elk Patroni-cluster.
func (s *Service) CheckPGReplicas(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT n.id, n.hostname, n.cluster_id, coalesce(c.name, ''), coalesce(h.mode, 'auto'),
			d.error_kind = '' AND d.ok_at IS NOT NULL AND d.ok_at > $1, d.status -> 'patroni'
		FROM db_servers d
		JOIN nodes n ON n.id = d.node_id
		LEFT JOIN clusters c ON c.id = n.cluster_id
		LEFT JOIN db_selfheal h ON h.cluster_id = n.cluster_id
		WHERE d.engine = 'postgresql' AND d.status ? 'patroni' AND n.cluster_id IS NOT NULL
		ORDER BY lower(n.hostname)`, s.Now().Add(-pgReplicaFresh))
	if err != nil {
		return err
	}
	members, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (pgMember, error) {
		var m pgMember
		var raw []byte
		if err := r.Scan(&m.NodeID, &m.Hostname, &m.ClusterID, &m.Cluster, &m.Mode, &m.Fresh, &raw); err != nil {
			return m, err
		}
		_ = json.Unmarshal(raw, &m.Patroni)
		return m, nil
	})
	if err != nil {
		return err
	}
	groups := map[string][]pgMember{}
	for _, m := range members {
		if m.Mode == SelfHealOff || m.Patroni.Error != "" || m.Patroni.Scope == "" {
			continue
		}
		key := m.ClusterID.String() + "/" + m.Patroni.Scope
		groups[key] = append(groups[key], m)
	}
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	now := s.Now()
	for _, k := range keys {
		s.pgr.mu.Lock()
		acts := s.pgr.step(k, groups[k], now)
		s.pgr.mu.Unlock()
		for _, a := range acts {
			s.pgReplicaDo(ctx, a)
		}
	}
	return nil
}

func (s *Service) pgReplicaDo(ctx context.Context, a pgReplicaAction) {
	m := a.Member
	p := map[string]any{"hostname": m.Hostname, "name": m.Cluster, "reason": a.Reason, "mode": m.Mode}
	if m.Patroni.LagBytes != nil {
		p["lag_bytes"] = *m.Patroni.LagBytes
	}
	switch a.Kind {
	case "alarm":
		s.writeNodeEvent(ctx, m.NodeID, m.ClusterID, "cluster.database_replica_alarm", p)
	case "resolved":
		s.writeNodeEvent(ctx, m.NodeID, m.ClusterID, "cluster.database_replica_resolved", p)
	case "reinit":
		if s.Reinit != nil && m.ClusterID != nil {
			id, err := s.Reinit(ctx, *m.ClusterID, m.NodeID, a.Reason)
			if err != nil {
				// Er loopt al iets op het cluster (of geen onderdeel):
				// volgende ronde opnieuw, zonder wachttijd te verbruiken.
				s.log.Info("replica nog niet opnieuw opgebouwd", "node", m.Hostname, "reason", err)
				s.pgr.mu.Lock()
				s.pgr.retry(a.key, m.NodeID)
				s.pgr.mu.Unlock()
				return
			}
			p["job_id"] = id
			p["backup"] = true
			s.writeNodeEvent(ctx, m.NodeID, m.ClusterID, "cluster.database_replica_reinit", p)
			return
		}
		timeout := protocol.DBPatroniTimeout + s.Timeout
		cctx, cancel := context.WithTimeout(ctx, timeout)
		res, err := s.bus.DB(cctx, m.NodeID, protocol.DBRequest{ID: uuid.NewString(), Op: protocol.DBPatroniOp, Engine: protocol.DBPostgreSQL,
			Deadline: time.Now().Add(timeout), Patroni: &protocol.DBPatroniRequest{Action: protocol.DBPatroniReinit}})
		cancel()
		switch {
		case err != nil:
			p["error"] = err.Error()
		case res.Error != "":
			p["error"] = res.Error
		}
		s.writeNodeEvent(ctx, m.NodeID, m.ClusterID, "cluster.database_replica_reinit", p)
	}
}

// retry maakt een heropbouw die niet kon beginnen ongedaan, zodat de
// volgende ronde het opnieuw probeert.
func (st *pgReplicaState) retry(key string, node uuid.UUID) {
	if r, ok := st.reinits[key]; ok && r.node == node {
		delete(st.reinits, key)
	}
	if t := st.nodes[node]; t != nil {
		t.lastReinit = time.Time{}
	}
}
