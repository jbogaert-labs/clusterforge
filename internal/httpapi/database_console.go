package httpapi

import (
	"encoding/json"
	"net/http"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/components"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/locale"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Databasebeheer (plugin databasebeheer, Jonas 19/12): een eigen query in
// de database van een cluster, met de agents van de datanodes erbij (zie
// internal/components/dbquery.go). Alles behalve de lijst met databases is
// alleen voor admins: een query leest de gegevens van een app.

// ListDatabaseConsoleTargets geeft de databases die Databasebeheer kan
// openen.
func (s *Server) ListDatabaseConsoleTargets(w http.ResponseWriter, r *http.Request) {
	ts, err := s.components.QueryTargets(r.Context())
	if err != nil {
		s.componentError(w, r, err)
		return
	}
	out := make([]gen.DatabaseConsoleTarget, 0, len(ts))
	for _, t := range ts {
		x := gen.DatabaseConsoleTarget{ClusterId: t.ClusterID, ClusterName: t.ClusterName, ClusterSlug: t.ClusterSlug, Environment: t.Environment,
			ComponentId: t.ComponentID, Component: t.Component,
			Engine: gen.DatabaseConsoleTargetEngine(t.Engine), Nodes: []gen.DatabaseConsoleNodeRef{}}
		for _, n := range t.Nodes {
			x.Nodes = append(x.Nodes, gen.DatabaseConsoleNodeRef{NodeId: n.NodeID, Hostname: n.Hostname})
		}
		out = append(out, x)
	}
	writeJSON(w, http.StatusOK, out)
}

// GetDatabaseConsoleSchema geeft de tabellen en kolommen van een database.
func (s *Server) GetDatabaseConsoleSchema(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	var in gen.DatabaseConsoleSchemaInput
	if !decode(w, r, &in) {
		return
	}
	tables, truncated, err := s.components.Schema(r.Context(), in.ClusterId, in.ComponentId, in.Database)
	if err != nil {
		s.componentError(w, r, err)
		return
	}
	out := gen.DatabaseConsoleSchema{Truncated: truncated, Tables: make([]gen.DatabaseConsoleTable, 0, len(tables))}
	for _, t := range tables {
		x := gen.DatabaseConsoleTable{Schema: t.Schema, Name: t.Name, View: t.View, Rows: t.Rows, Columns: make([]gen.DatabaseConsoleColumn, 0, len(t.Columns))}
		for _, c := range t.Columns {
			x.Columns = append(x.Columns, gen.DatabaseConsoleColumn{Name: c.Name, Type: c.Type, Nullable: c.Nullable, Key: c.Key})
		}
		out.Tables = append(out.Tables, x)
	}
	writeData(w, http.StatusOK, out)
}

// StartDatabaseConsoleRun start een eigen query.
func (s *Server) StartDatabaseConsoleRun(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in gen.DatabaseConsoleRunInput
	if !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	c, err := s.q.GetCluster(ctx, in.ClusterId)
	if err != nil {
		s.componentError(w, r, err)
		return
	}
	write := deref(in.Write)
	if write && !s.confirmProd(w, r, p, c.Environment == store.EnvironmentProd, c.Slug, in.Confirm, "een schrijfquery uitvoeren") {
		return
	}
	run, err := s.components.StartQuery(ctx, events.User(p.User.ID), components.QueryInput{
		ClusterID: in.ClusterId, ComponentID: in.ComponentId, Database: deref(in.Database), SQL: in.Sql, Write: write,
		Target: deref(in.Target), MaxRows: deref(in.MaxRows),
	})
	if err != nil {
		s.componentError(w, r, err)
		return
	}
	writeData(w, http.StatusAccepted, consoleRun(run, requestLang(r)))
}

// GetDatabaseConsoleRun geeft een run met de live log en de resultaten.
func (s *Server) GetDatabaseConsoleRun(w http.ResponseWriter, r *http.Request, runID uuid.UUID) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	run, ok := s.components.QueryRun(runID)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", components.ErrQueryRunNotFound.Error())
		return
	}
	writeData(w, http.StatusOK, consoleRun(run, requestLang(r)))
}

// consoleRunView is gen.DatabaseConsoleRun met de rijen als *string: nil
// is NULL.
type consoleRunView struct {
	gen.DatabaseConsoleRun
	Results []consoleResultView `json:"results"`
}

type consoleResultView struct {
	NodeID     uuid.UUID   `json:"node_id"`
	Hostname   string      `json:"hostname"`
	Columns    []string    `json:"columns"`
	Rows       [][]*string `json:"rows"`
	Truncated  bool        `json:"truncated"`
	Affected   int64       `json:"affected"`
	Tag        string      `json:"tag"`
	DurationMS int64       `json:"duration_ms"`
	Error      string      `json:"error"`
}

// consoleRun zet een run om; de teksten van de server (Detail, fouten)
// vertaalt het hier, want het antwoord gaat onvertaald door (de rijen
// zijn gegevens van een app).
func consoleRun(run components.QueryRun, lang string) consoleRunView {
	tr := func(s string) string { return locale.Translate(lang, s) }
	line := func(l components.QueryLogLine) gen.DatabaseConsoleLogLine {
		params := l.Params
		if params == nil {
			params = map[string]string{}
		}
		return gen.DatabaseConsoleLogLine{At: l.At, Node: l.Node, Level: l.Level, Code: l.Code, Params: params, Detail: tr(l.Detail)}
	}
	out := consoleRunView{DatabaseConsoleRun: gen.DatabaseConsoleRun{
		Id: run.ID, ClusterId: run.ClusterID, ComponentId: run.ComponentID, ClusterName: run.ClusterName, Engine: gen.DatabaseConsoleRunEngine(run.Engine),
		Database: run.Database, Sql: run.SQL, Write: run.Write, Target: run.Target, State: run.State, StartedAt: run.StartedAt, FinishedAt: run.FinishedAt,
		Nodes: make([]gen.DatabaseConsoleRunNode, 0, len(run.Nodes)), Log: make([]gen.DatabaseConsoleLogLine, 0, len(run.Log)),
	}, Results: make([]consoleResultView, 0, len(run.Results))}
	if run.Error != nil {
		e := line(*run.Error)
		out.Error = &e
	}
	for _, n := range run.Nodes {
		out.Nodes = append(out.Nodes, gen.DatabaseConsoleRunNode{NodeId: n.NodeID, Hostname: n.Hostname, Role: n.Role, State: n.State, Executor: n.Executor, Position: n.Position})
	}
	for _, l := range run.Log {
		out.Log = append(out.Log, line(l))
	}
	for _, res := range run.Results {
		out.Results = append(out.Results, consoleResultView{NodeID: res.NodeID, Hostname: res.Hostname, Columns: res.Columns, Rows: res.Rows,
			Truncated: res.Truncated, Affected: res.Affected, Tag: res.Tag, DurationMS: res.DurationMS, Error: tr(res.Error)})
	}
	return out
}

// requestLang is de taal van de webinterface; leeg is Nederlands.
func requestLang(r *http.Request) string {
	if l := r.Header.Get(localeHeader); l != "" {
		return l
	}
	return r.URL.Query().Get("lang")
}

// writeData schrijft JSON met gegevens van een app (rijen, tabelnamen)
// buiten de vertaling van localize om: die zou een waarde die toevallig
// een Nederlandse zin is, vertalen.
func writeData(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = http.NewResponseController(w).Flush()
	_ = json.NewEncoder(w).Encode(v)
}
