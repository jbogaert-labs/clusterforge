package httpapi

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/certs"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Backlog 45: de toestand van ClusterForge zelf in het Prometheus-formaat,
// voor een scraper van buiten (VictoriaMetrics, Prometheus, Zabbix).
// Alleen met een API-token dat de scope 'metrics' expliciet heeft en voor
// alle clusters geldt: de getallen gaan over het hele park.

// promMetrics schrijft de metrics als text/plain; version=0.0.4.
func (s *Server) promMetrics(w http.ResponseWriter, r *http.Request) {
	t, _ := r.Context().Value(dashboardTokenKey{}).(store.ApiToken)
	if len(t.ClusterIds) > 0 {
		writeError(w, http.StatusForbidden, "forbidden", "metrics vragen een token voor alle clusters")
		return
	}
	ctx := r.Context()
	s.metricsRead.note(t.Name, time.Now())
	clusters, err := s.q.ListClusters(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	nodeRows, err := s.q.ListNodes(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	event := int64(-1)
	if s.attnTTL > 0 {
		if id, err := s.q.MaxEventID(ctx); err == nil {
			event = id
		}
	}
	base, err := s.attnCache.get(s.attnTTL, event, func() ([]gen.AttentionItem, error) {
		return s.attentionBase(ctx)
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	items := s.withoutOffPlugins(slices.Clone(base))
	if snoozed, err := s.snoozes(ctx); err == nil {
		items = withoutSnoozed(items, snoozed)
	}

	m := &promWriter{}
	m.help("clusterforge_build_info", "gauge", "Versie van de ClusterForge-server.")
	m.line("clusterforge_build_info", map[string]string{"version": s.version}, 1)
	s.promSelf(r.Context(), m)
	if s.routes != nil {
		s.routes.write(m)
	}
	s.promChain(r.Context(), m)
	s.promLimited(r.Context(), m)
	s.promRequests(r.Context(), m)
	s.promNotify(r.Context(), m)
	s.dataReads.write(m)
	s.promIncidents(r.Context(), m)
	s.promJobs(r.Context(), m)
	s.promTokenExpiry(r.Context(), m)
	s.promLogins(r.Context(), m)
	s.promAccounts(r.Context(), m)
	s.promOIDC(r.Context(), m)
	s.promCapacity(r.Context(), m)
	s.promDiskWear(r.Context(), m)
	s.promAgents(r.Context(), m)
	s.promBackups(r.Context(), m)
	s.promUpdateSnapshots(r.Context(), m)
	s.promRollouts(r.Context(), m)
	s.promRolloutDuration(r.Context(), m)
	s.promDBStuck(r.Context(), m)
	s.promSecurity(r.Context(), m)
	s.promUpdates(r.Context(), m)
	s.promHAProxy(m)
	s.promDatabases(r.Context(), m)
	s.promVIPChanges(r.Context(), m)
	s.promSyslog(r.Context(), m)
	s.promLoginBlocks(r.Context(), m)
	s.promBackupVerify(r.Context(), m)
	s.promZabbix(m)
	s.promDrift(r.Context(), m)
	s.promFailoverTests(r.Context(), m)
	s.promPublish(r.Context(), m)
	s.promCrowdSec(r.Context(), m)
	s.promKube(r.Context(), m)
	s.promOPNsense(r.Context(), m)
	s.promFlows(r.Context(), m)

	m.help("clusterforge_clusters", "gauge", "Aantal clusters per status.")
	cs := map[string]int{}
	for _, c := range clusters {
		cs[c.Cluster.Status]++
	}
	m.counts("clusters", "status", cs)

	// Backlog 54: per cluster, zodat een scraper per cluster kan alarmeren.
	m.help("clusterforge_cluster_status", "gauge", "1 voor de huidige status van elk cluster.")
	slug := map[uuid.UUID]string{}
	for _, c := range clusters {
		slug[c.Cluster.ID] = c.Cluster.Slug
		m.line("clusterforge_cluster_status", map[string]string{"cluster": c.Cluster.Slug, "env": string(c.Cluster.Environment), "status": c.Cluster.Status}, 1)
	}
	m.help("clusterforge_cluster_down", "gauge", "1 als het cluster plat ligt, anders 0.")
	for _, c := range clusters {
		down := 0.0
		if c.Cluster.Status == "down" {
			down = 1
		}
		m.line("clusterforge_cluster_down", map[string]string{"cluster": c.Cluster.Slug}, down)
	}
	if vips, err := s.q.ListVIPOwners(ctx); err == nil {
		m.help("clusterforge_vip_owned", "gauge", "1 als het VIP een eigenaar heeft (owner = de node), 0 zonder eigenaar.")
		for _, v := range vips {
			owner, val := "", 0.0
			if v.OwnerHostname != nil && *v.OwnerHostname != "" {
				owner, val = *v.OwnerHostname, 1
			}
			m.line("clusterforge_vip_owned", map[string]string{"cluster": slug[v.ClusterID], "address": v.Address.String(), "owner": owner}, val)
		}
	} else {
		s.log.WarnContext(ctx, "metrics: VIP's lezen", "err", err)
	}
	if src, err := certs.Read(ctx, s.q, s.publish); err == nil {
		m.help("clusterforge_certificate_expiry_seconds", "gauge", "Seconden tot het certificaat verloopt (negatief: verlopen).")
		now := time.Now()
		for _, it := range certs.Build(src, now).Items {
			if it.NotAfter == nil {
				continue
			}
			le := "false"
			if it.LetsEncrypt {
				le = "true"
			}
			m.line("clusterforge_certificate_expiry_seconds", map[string]string{"name": it.Name, "where": it.Where, "source": it.Source, "letsencrypt": le},
				math.Round(it.NotAfter.Sub(now).Seconds()))
		}
	} else {
		s.log.WarnContext(ctx, "metrics: certificaten lezen", "err", err)
	}

	m.help("clusterforge_nodes", "gauge", "Aantal nodes per status en levensfase.")
	ns := map[[2]string]int{}
	for _, row := range nodeRows {
		n := toAPINode(nodeRow(row))
		ns[[2]string{string(n.Status), string(n.Lifecycle)}]++
	}
	keys := make([][2]string, 0, len(ns))
	for k := range ns {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i][0]+"\x00"+keys[i][1] < keys[j][0]+"\x00"+keys[j][1] })
	for _, k := range keys {
		m.line("clusterforge_nodes", map[string]string{"status": k[0], "lifecycle": k[1]}, float64(ns[k]))
	}

	// Backlog 72: per node, zodat een scraper per node kan alarmeren. Een
	// node zonder bekende status (geen agent) en een uit dienst genomen node
	// tellen niet: daar is niets te meten.
	m.help("clusterforge_node_up", "gauge", "1 als de node werkt (gezond of verminderd), 0 als hij plat ligt.")
	for _, row := range nodeRows {
		n := toAPINode(nodeRow(row))
		if n.Status == gen.StatusUnknown || n.Lifecycle == gen.NodeLifecycleDecommissioned {
			continue
		}
		cluster := ""
		if row.ClusterSlug != nil {
			cluster = *row.ClusterSlug
		}
		m.line("clusterforge_node_up", map[string]string{"node": n.Hostname, "cluster": cluster, "lifecycle": string(n.Lifecycle), "status": string(n.Status)},
			boolGauge(n.Status != gen.StatusDown))
	}

	// Backlog 152: wanneer de agent zich laatst meldde; time() min deze
	// waarde is hoe lang hij al stil is. Uit dienst genomen nodes niet.
	m.help("clusterforge_agent_last_seen_timestamp_seconds", "gauge", "Wanneer de agent van de node zich laatst meldde (unix).")
	for _, row := range nodeRows {
		if row.AgentLastSeenAt == nil || string(row.Node.Lifecycle) == string(gen.NodeLifecycleDecommissioned) {
			continue
		}
		cluster := ""
		if row.ClusterSlug != nil && row.Node.ClusterID != nil {
			cluster = *row.ClusterSlug
		}
		m.line("clusterforge_agent_last_seen_timestamp_seconds", map[string]string{"node": row.Node.Hostname, "cluster": cluster}, float64(row.AgentLastSeenAt.Unix()))
	}

	m.help("clusterforge_attention_items", "gauge", "Lijnen in Wat moet ik doen per kleur (zonder wat weggezet is).")
	at := map[string]int{string(gen.AttentionItemToneRed): 0, string(gen.AttentionItemToneAmber): 0}
	for _, it := range items {
		at[string(it.Tone)]++
	}
	m.counts("attention_items", "tone", at)

	m.help("clusterforge_attention_item", "gauge", "Eén lijn uit Wat moet ik doen, met het aantal dingen erin.")
	sorted := slices.Clone(items)
	slices.SortFunc(sorted, func(a, b gen.AttentionItem) int { return strings.Compare(a.Id, b.Id) })
	for _, it := range sorted {
		m.line("clusterforge_attention_item", map[string]string{"id": it.Id, "tone": string(it.Tone)}, float64(it.Count))
	}

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(m.b.String()))
}

// processStart is wanneer deze server startte.
var processStart = time.Now()

// promSelf schrijft de gezondheid van de server zelf (backlog 63): de
// database, VictoriaMetrics en het proces. Elke controle heeft een eigen
// korte tijdslimiet, zodat een trage dienst de rest niet ophoudt.
func (s *Server) promSelf(ctx context.Context, m *promWriter) {
	m.help("clusterforge_process_start_time_seconds", "gauge", "Starttijd van deze server (Unix-tijd).")
	m.line("clusterforge_process_start_time_seconds", nil, float64(processStart.Unix()))
	m.help("clusterforge_goroutines", "gauge", "Aantal goroutines in de server.")
	m.line("clusterforge_goroutines", nil, float64(runtime.NumGoroutine()))

	dctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	start := time.Now()
	err := s.pool.Ping(dctx)
	took := time.Since(start)
	cancel()
	m.help("clusterforge_database_up", "gauge", "1 als PostgreSQL antwoordt.")
	m.line("clusterforge_database_up", nil, boolGauge(err == nil))
	m.help("clusterforge_database_ping_seconds", "gauge", "Hoe lang een ping naar PostgreSQL duurde.")
	m.line("clusterforge_database_ping_seconds", nil, took.Seconds())
	st := s.pool.Stat()
	m.help("clusterforge_database_connections", "gauge", "Verbindingen in de pool per toestand.")
	m.line("clusterforge_database_connections", map[string]string{"state": "acquired"}, float64(st.AcquiredConns()))
	m.line("clusterforge_database_connections", map[string]string{"state": "idle"}, float64(st.IdleConns()))
	m.line("clusterforge_database_connections", map[string]string{"state": "max"}, float64(st.MaxConns()))

	if s.metrics != nil && s.metrics.Enabled() {
		vctx, vcancel := context.WithTimeout(ctx, 3*time.Second)
		err := s.metrics.Ping(vctx)
		vcancel()
		m.help("clusterforge_victoriametrics_up", "gauge", "1 als VictoriaMetrics antwoordt.")
		m.line("clusterforge_victoriametrics_up", nil, boolGauge(err == nil))
	}
}

func boolGauge(ok bool) float64 {
	if ok {
		return 1
	}
	return 0
}

type promWriter struct{ b strings.Builder }

func (m *promWriter) help(name, typ, help string) {
	fmt.Fprintf(&m.b, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, typ)
}

// counts schrijft clusterforge_<name>{<label>="…"} per waarde, gesorteerd.
func (m *promWriter) counts(name, label string, c map[string]int) {
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		m.line("clusterforge_"+name, map[string]string{label: k}, float64(c[k]))
	}
}

func (m *promWriter) line(name string, labels map[string]string, v float64) {
	m.b.WriteString(name)
	if len(labels) > 0 {
		keys := make([]string, 0, len(labels))
		for k := range labels {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		m.b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				m.b.WriteByte(',')
			}
			fmt.Fprintf(&m.b, `%s="%s"`, k, promEscape(labels[k]))
		}
		m.b.WriteByte('}')
	}
	fmt.Fprintf(&m.b, " %g\n", v)
}

// promEscape ontsnapt een labelwaarde zoals het tekstformaat het wil:
// alleen \\, \" en \n.
func promEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(strings.ToValidUTF8(s, "?"))
}

// promChain schrijft de stand van de hashketen over het logboek (backlog
// 81): de laatste controle en wat nog op een zegel wacht.
func (s *Server) promChain(ctx context.Context, m *promWriter) {
	if s.seal == nil {
		return
	}
	if res := s.seal.Last(); res != nil {
		m.help("clusterforge_audit_chain_ok", "gauge", "1 als de laatste controle van de logboekketen niets vond.")
		m.line("clusterforge_audit_chain_ok", nil, boolGauge(len(res.Problems) == 0))
		m.help("clusterforge_audit_chain_problems", "gauge", "Gewijzigde of verwijderde regels bij de laatste controle.")
		m.line("clusterforge_audit_chain_problems", nil, float64(len(res.Problems))+float64(res.More))
		m.help("clusterforge_audit_chain_checked_timestamp_seconds", "gauge", "Wanneer de keten voor het laatst nagekeken werd (Unix-tijd).")
		m.line("clusterforge_audit_chain_checked_timestamp_seconds", nil, float64(res.CheckedAt.Unix()))
	}
	if n, _, err := s.seal.Lag(ctx); err == nil {
		m.help("clusterforge_audit_unsealed", "gauge", "Regels van het logboek die al vijf minuten op een zegel wachten.")
		m.line("clusterforge_audit_unsealed", nil, float64(n))
	}
}

// promLimited schrijft per token hoe vaak het sinds de start van de server
// geremd werd (backlog 93): API-tokens en importsleutels, met hun naam.
// Een token dat nooit geremd werd, staat er niet in.
func (s *Server) promLimited(ctx context.Context, m *promWriter) {
	if s.tokenLimited == nil {
		return
	}
	totals := s.tokenLimited.totals()
	if len(totals) == 0 {
		return
	}
	ids := make([]uuid.UUID, 0, len(totals))
	for id := range totals {
		ids = append(ids, id)
	}
	rows, err := s.pool.Query(ctx, `SELECT id, name, 'api' FROM api_tokens WHERE id = ANY($1)
		UNION ALL SELECT id, name, 'import' FROM security_import_tokens WHERE id = ANY($1)`, ids)
	if err != nil {
		return
	}
	type tok struct{ name, kind string }
	known := map[uuid.UUID]tok{}
	for rows.Next() {
		var id uuid.UUID
		var t tok
		if rows.Scan(&id, &t.name, &t.kind) == nil {
			known[id] = t
		}
	}
	if err := rows.Err(); err != nil {
		return
	}
	rows.Close()
	type line struct {
		t tok
		n int64
	}
	var lines []line
	for id, n := range totals {
		if t, ok := known[id]; ok {
			lines = append(lines, line{t, n})
		}
	}
	if len(lines) == 0 {
		return
	}
	sort.Slice(lines, func(i, j int) bool {
		if lines[i].t.kind != lines[j].t.kind {
			return lines[i].t.kind < lines[j].t.kind
		}
		return lines[i].t.name < lines[j].t.name
	})
	m.help("clusterforge_api_token_rate_limited_total", "counter", "Aanvragen die per token geremd werden (429) sinds de start van de server.")
	for _, l := range lines {
		m.line("clusterforge_api_token_rate_limited_total", map[string]string{"token": l.t.name, "kind": l.t.kind}, float64(l.n))
	}
}

// promRequests schrijft per API-token de aanvragen sinds de start van de
// server (backlog 103).
func (s *Server) promRequests(ctx context.Context, m *promWriter) {
	if s.tokenUsage == nil {
		return
	}
	totals := s.tokenUsage.totals()
	if len(totals) == 0 {
		return
	}
	ids := make([]uuid.UUID, 0, len(totals))
	for id := range totals {
		ids = append(ids, id)
	}
	rows, err := s.pool.Query(ctx, `SELECT id, name FROM api_tokens WHERE id = ANY($1)`, ids)
	if err != nil {
		return
	}
	type line struct {
		name string
		n    int64
	}
	var lines []line
	for rows.Next() {
		var id uuid.UUID
		var name string
		if rows.Scan(&id, &name) == nil {
			lines = append(lines, line{name, totals[id]})
		}
	}
	if err := rows.Err(); err != nil {
		return
	}
	rows.Close()
	if len(lines) == 0 {
		return
	}
	sort.Slice(lines, func(i, j int) bool { return lines[i].name < lines[j].name })
	m.help("clusterforge_api_token_requests_total", "counter", "Aanvragen per API-token sinds de start van de server.")
	for _, l := range lines {
		m.line("clusterforge_api_token_requests_total", map[string]string{"token": l.name}, float64(l.n))
	}
}
