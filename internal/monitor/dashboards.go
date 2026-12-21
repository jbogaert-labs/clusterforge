package monitor

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Dashboards: a named grid of panels. The server keeps and checks the
// layout; each panel reads its data in the web interface, the chart panels
// through DashboardQuery (dashquery.go), the others from the API that
// already exists (problems, latest data, hosts). Panels sit at a position
// on a grid of 12 columns and can be dragged and resized. Variables (host,
// cluster, tag or a list of values) let one dashboard serve many hosts;
// the web interface fills them in, also from the link, so a dashboard with
// its time range and variables can be shared as an address.

// Dashboard events.
const (
	EventDashboardSaved   = "monitor.dashboard_saved"
	EventDashboardDeleted = "monitor.dashboard_deleted"
)

// Widget types.
var WidgetTypes = []string{"problems", "graph", "value", "hosts", "clusters", "text",
	"timeseries", "stat", "gauge", "bargauge", "table", "pie"}

// queryWidgets read their data through DashboardQuery.
var queryWidgets = []string{"timeseries", "stat", "gauge", "bargauge", "table", "pie"}

// Choices of the dashboard and its panels.
var (
	DashTimeRanges = []string{"15m", "1h", "3h", "6h", "12h", "1d", "2d", "7d", "30d", "90d", "1y", "2y"}
	DashRefresh    = []string{"off", "30s", "1m", "5m", "15m", "1h"}
	VariableTypes  = []string{"host", "cluster", "tag", "custom"}
	drawStyles     = []string{"line", "area", "bars", "points"}
	reducers       = []string{"last", "avg", "min", "max", "sum"}
	legendModes    = []string{"list", "table", "off"}
)

const (
	maxWidgets    = 60
	gridColumns   = 12
	maxRowHeight  = 40
	maxGridRow    = 400
	maxVariables  = 10
	maxThresholds = 10
)

// Dashboard is a saved dashboard.
type Dashboard struct {
	ID          uuid.UUID  `json:"id"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Widgets     []Widget   `json:"widgets"`
	Variables   []Variable `json:"variables"`
	// TimeRange is the range the dashboard opens with, Refresh how often
	// its panels reload.
	TimeRange string    `json:"time_range"`
	Refresh   string    `json:"refresh"`
	IsDefault bool      `json:"is_default"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Widget is one panel; W is its width in columns of 12, H its height in
// rows of the grid, X and Y its place. Without a place the web interface
// puts it below the others (dashboards from before the free layout).
type Widget struct {
	ID    string       `json:"id"`
	Type  string       `json:"type"`
	Title string       `json:"title"`
	X     *int         `json:"x,omitempty"`
	Y     *int         `json:"y,omitempty"`
	W     int          `json:"w"`
	H     int          `json:"h"`
	Conf  WidgetConfig `json:"config"`
}

// Variable is a choice at the top of a dashboard that queries use.
type Variable struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	// Type host, cluster, tag (the values of one host tag, such as
	// hostgroup) or custom (Options).
	Type       string   `json:"type"`
	Tag        string   `json:"tag,omitempty"`
	Options    []string `json:"options,omitempty"`
	Multi      bool     `json:"multi"`
	IncludeAll bool     `json:"include_all"`
	Default    []string `json:"default,omitempty"`
}

// Threshold colours a value from Value upwards.
type Threshold struct {
	Value float64 `json:"value"`
	Color string  `json:"color"`
}

// WidgetConfig holds what a widget type needs; the rest stays empty.
type WidgetConfig struct {
	HostID      *uuid.UUID `json:"host_id,omitempty"`
	Key         string     `json:"key,omitempty"`
	Range       string     `json:"range,omitempty"`
	Units       string     `json:"units,omitempty"`
	MinSeverity int        `json:"min_severity,omitempty"`
	ClusterID   *uuid.UUID `json:"cluster_id,omitempty"`
	Tag         string     `json:"tag,omitempty"`
	Limit       int        `json:"limit,omitempty"`
	Text        string     `json:"text,omitempty"`

	// Panels that read series (queryWidgets).
	Queries     []PanelQuery `json:"queries,omitempty"`
	Draw        string       `json:"draw,omitempty"`
	Stack       bool         `json:"stack,omitempty"`
	Thresholds  []Threshold  `json:"thresholds,omitempty"`
	Min         *float64     `json:"min,omitempty"`
	Max         *float64     `json:"max,omitempty"`
	Decimals    *int         `json:"decimals,omitempty"`
	Reduce      string       `json:"reduce,omitempty"`
	Legend      string       `json:"legend,omitempty"`
	Annotations bool         `json:"annotations,omitempty"`
	// Repeat draws the panel once per chosen value of this variable.
	Repeat string `json:"repeat,omitempty"`
}

// DashboardInput is a dashboard as a user saves it.
type DashboardInput struct {
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Widgets     []Widget   `json:"widgets"`
	Variables   []Variable `json:"variables"`
	TimeRange   string     `json:"time_range"`
	Refresh     string     `json:"refresh"`
	IsDefault   bool       `json:"is_default"`
}

var (
	widgetID    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)
	varName     = regexp.MustCompile(`^[a-z][a-z0-9_]{0,30}$`)
	colorRe     = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	graphRanges = []string{"1h", "6h", "1d", "7d", "30d", "90d", "1y", "2y"}
)

func (in *DashboardInput) normalizeVariables() error {
	if len(in.Variables) > maxVariables {
		return invalid("hoogstens %d variabelen", maxVariables)
	}
	if in.Variables == nil {
		in.Variables = []Variable{}
	}
	seen := map[string]bool{}
	for i := range in.Variables {
		v := &in.Variables[i]
		if !varName.MatchString(v.Name) || seen[v.Name] {
			return invalid("variabele %d: naam in kleine letters, cijfers en _, en uniek", i+1)
		}
		seen[v.Name] = true
		v.Label = strings.TrimSpace(v.Label)
		if len(v.Label) > 64 {
			return invalid("variabele %s: label te lang", v.Name)
		}
		if err := oneOf("variabele type", v.Type, VariableTypes); err != nil {
			return err
		}
		if v.Type == "tag" && strings.TrimSpace(v.Tag) == "" {
			return invalid("variabele %s: kies de hosttag waarvan de waarden komen", v.Name)
		}
		if v.Type == "custom" && (len(v.Options) == 0 || len(v.Options) > 100) {
			return invalid("variabele %s: geef 1 tot 100 waarden", v.Name)
		}
		if len(v.Default) > 100 {
			return invalid("variabele %s: te veel standaardwaarden", v.Name)
		}
	}
	return nil
}

func (in *DashboardInput) normalizeQueries(i int, w *Widget) error {
	c := &w.Conf
	if len(c.Queries) == 0 || len(c.Queries) > maxPanelQueries {
		return invalid("widget %d: geef 1 tot %d queries", i+1, maxPanelQueries)
	}
	refs := map[string]bool{}
	for j := range c.Queries {
		if err := c.Queries[j].normalize(j); err != nil {
			return err
		}
		if refs[c.Queries[j].Ref] {
			return invalid("widget %d: query %s staat er twee keer", i+1, c.Queries[j].Ref)
		}
		refs[c.Queries[j].Ref] = true
		if hv := c.Queries[j].HostVar; hv != "" && !slices.ContainsFunc(in.Variables, func(v Variable) bool { return v.Name == hv }) {
			return invalid("widget %d: variabele %s bestaat niet", i+1, hv)
		}
	}
	if c.Draw == "" {
		c.Draw = "line"
	}
	if c.Reduce == "" {
		c.Reduce = "last"
	}
	if c.Legend == "" {
		c.Legend = "list"
	}
	if err := oneOf("tekenstijl", c.Draw, drawStyles); err != nil {
		return err
	}
	if err := oneOf("samenvatting", c.Reduce, reducers); err != nil {
		return err
	}
	if err := oneOf("legende", c.Legend, legendModes); err != nil {
		return err
	}
	if len(c.Thresholds) > maxThresholds {
		return invalid("widget %d: hoogstens %d drempels", i+1, maxThresholds)
	}
	for _, t := range c.Thresholds {
		if !colorRe.MatchString(t.Color) {
			return invalid("widget %d: kleur van een drempel als #rrggbb", i+1)
		}
	}
	sort.SliceStable(c.Thresholds, func(a, b int) bool { return c.Thresholds[a].Value < c.Thresholds[b].Value })
	if c.Min != nil && c.Max != nil && *c.Min >= *c.Max {
		return invalid("widget %d: minimum moet onder het maximum liggen", i+1)
	}
	if c.Decimals != nil && (*c.Decimals < 0 || *c.Decimals > 6) {
		return invalid("widget %d: 0 tot 6 decimalen", i+1)
	}
	if c.Repeat != "" && !slices.ContainsFunc(in.Variables, func(v Variable) bool { return v.Name == c.Repeat }) {
		return invalid("widget %d: variabele %s bestaat niet", i+1, c.Repeat)
	}
	return nil
}

func (in *DashboardInput) normalize() error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 128 {
		return invalid("geef het dashboard een naam (hoogstens 128 tekens)")
	}
	if len(in.Description) > 1000 {
		return invalid("beschrijving te lang (hoogstens 1000 tekens)")
	}
	if len(in.Widgets) > maxWidgets {
		return invalid("hoogstens %d widgets per dashboard", maxWidgets)
	}
	if in.Widgets == nil {
		in.Widgets = []Widget{}
	}
	if in.TimeRange == "" {
		in.TimeRange = "6h"
	}
	if in.Refresh == "" {
		in.Refresh = "1m"
	}
	if err := oneOf("tijdvak", in.TimeRange, DashTimeRanges); err != nil {
		return err
	}
	if err := oneOf("verversen", in.Refresh, DashRefresh); err != nil {
		return err
	}
	if err := in.normalizeVariables(); err != nil {
		return err
	}
	seen := map[string]bool{}
	for i := range in.Widgets {
		w := &in.Widgets[i]
		if !widgetID.MatchString(w.ID) || seen[w.ID] {
			return invalid("widget %d: ongeldige of dubbele id", i+1)
		}
		seen[w.ID] = true
		if err := oneOf("widget type", w.Type, WidgetTypes); err != nil {
			return err
		}
		w.Title = strings.TrimSpace(w.Title)
		if len(w.Title) > 128 {
			return invalid("widget %d: titel te lang", i+1)
		}
		if w.W < 1 || w.W > gridColumns {
			w.W = 4
		}
		if w.H < 1 || w.H > maxRowHeight {
			w.H = 6
		}
		if (w.X == nil) != (w.Y == nil) {
			w.X, w.Y = nil, nil
		}
		if w.X != nil {
			*w.X = min(max(*w.X, 0), gridColumns-w.W)
			*w.Y = min(max(*w.Y, 0), maxGridRow)
		}
		c := &w.Conf
		if slices.Contains(queryWidgets, w.Type) {
			if err := in.normalizeQueries(i, w); err != nil {
				return err
			}
			continue
		}
		switch w.Type {
		case "graph", "value":
			if c.HostID == nil || strings.TrimSpace(c.Key) == "" {
				return invalid("widget %d: kies een host en een item", i+1)
			}
			if err := validKey(c.Key); err != nil {
				return err
			}
			if w.Type == "graph" {
				if c.Range == "" {
					c.Range = "1d"
				}
				if err := oneOf("bereik", c.Range, graphRanges); err != nil {
					return err
				}
			}
		case "problems":
			if c.MinSeverity < 0 || c.MinSeverity > 5 {
				return invalid("widget %d: ernst moet tussen 0 en 5 liggen", i+1)
			}
			if c.Limit <= 0 || c.Limit > 100 {
				c.Limit = 20
			}
		case "text":
			if len(c.Text) > 4000 {
				return invalid("widget %d: tekst te lang (hoogstens 4000 tekens)", i+1)
			}
		}
	}
	return nil
}

const dashboardSelect = `SELECT id, name, description, widgets, variables, time_range, refresh, is_default, created_at, updated_at FROM mon_dashboards`

func scanDashboard(row pgx.Row) (Dashboard, error) {
	var d Dashboard
	var w, v []byte
	if err := row.Scan(&d.ID, &d.Name, &d.Description, &w, &v, &d.TimeRange, &d.Refresh, &d.IsDefault, &d.CreatedAt, &d.UpdatedAt); err != nil {
		return d, err
	}
	unjs(w, &d.Widgets)
	unjs(v, &d.Variables)
	if d.Widgets == nil {
		d.Widgets = []Widget{}
	}
	if d.Variables == nil {
		d.Variables = []Variable{}
	}
	return d, nil
}

// Dashboards lists the dashboards, the default first.
func (s *Service) Dashboards(ctx context.Context) ([]Dashboard, error) {
	rows, err := s.pool.Query(ctx, dashboardSelect+` ORDER BY is_default DESC, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Dashboard{}
	for rows.Next() {
		d, err := scanDashboard(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Dashboard gives one dashboard.
func (s *Service) Dashboard(ctx context.Context, id uuid.UUID) (Dashboard, error) {
	d, err := scanDashboard(s.pool.QueryRow(ctx, dashboardSelect+` WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return d, ErrNotFound
	}
	return d, err
}

// SaveDashboard adds a dashboard, or changes the one with id. Making one
// the default takes that from the others.
func (s *Service) SaveDashboard(ctx context.Context, actor events.Actor, id *uuid.UUID, in DashboardInput) (Dashboard, error) {
	if err := in.normalize(); err != nil {
		return Dashboard{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Dashboard{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if in.IsDefault {
		if _, err := tx.Exec(ctx, `UPDATE mon_dashboards SET is_default = false WHERE is_default AND id IS DISTINCT FROM $1`, id); err != nil {
			return Dashboard{}, err
		}
	}
	var did uuid.UUID
	if id == nil {
		err = tx.QueryRow(ctx, `INSERT INTO mon_dashboards (name, description, widgets, is_default, variables, time_range, refresh)
			VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`,
			in.Name, in.Description, js(in.Widgets), in.IsDefault, js(in.Variables), in.TimeRange, in.Refresh).Scan(&did)
	} else {
		did = *id
		ct, e := tx.Exec(ctx, `UPDATE mon_dashboards SET name = $2, description = $3, widgets = $4, is_default = $5,
			variables = $6, time_range = $7, refresh = $8, updated_at = now() WHERE id = $1`,
			did, in.Name, in.Description, js(in.Widgets), in.IsDefault, js(in.Variables), in.TimeRange, in.Refresh)
		err = e
		if e == nil && ct.RowsAffected() == 0 {
			return Dashboard{}, ErrNotFound
		}
	}
	if err != nil {
		return Dashboard{}, dbErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Dashboard{}, err
	}
	s.audit(ctx, actor, "mon_dashboard", did, EventDashboardSaved, map[string]any{"name": in.Name, "widgets": len(in.Widgets)})
	return s.Dashboard(ctx, did)
}

// DeleteDashboard removes a dashboard.
func (s *Service) DeleteDashboard(ctx context.Context, actor events.Actor, id uuid.UUID) error {
	old, err := s.Dashboard(ctx, id)
	if err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM mon_dashboards WHERE id = $1`, id); err != nil {
		return err
	}
	s.audit(ctx, actor, "mon_dashboard", id, EventDashboardDeleted, map[string]any{"name": old.Name})
	return nil
}
