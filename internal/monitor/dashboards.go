package monitor

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Dashboards: a named grid of widgets, like the dashboards of Zabbix. The
// server keeps and checks the layout; each widget reads its data in the web
// interface from the API that already exists (problems, graphs, latest
// data, hosts).

// Dashboard events.
const (
	EventDashboardSaved   = "monitor.dashboard_saved"
	EventDashboardDeleted = "monitor.dashboard_deleted"
)

// Widget types.
var WidgetTypes = []string{"problems", "graph", "value", "hosts", "clusters", "text"}

const (
	maxWidgets   = 40
	gridColumns  = 12
	maxRowHeight = 8
)

// Dashboard is a saved dashboard.
type Dashboard struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Widgets     []Widget  `json:"widgets"`
	IsDefault   bool      `json:"is_default"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Widget is one tile; W is its width in columns of 12, H its height in
// rows. The widgets flow left to right in their order.
type Widget struct {
	ID    string       `json:"id"`
	Type  string       `json:"type"`
	Title string       `json:"title"`
	W     int          `json:"w"`
	H     int          `json:"h"`
	Conf  WidgetConfig `json:"config"`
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
}

// DashboardInput is a dashboard as a user saves it.
type DashboardInput struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Widgets     []Widget `json:"widgets"`
	IsDefault   bool     `json:"is_default"`
}

var (
	widgetID    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)
	graphRanges = []string{"1h", "6h", "1d", "7d", "30d", "90d", "1y", "2y"}
)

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
			w.H = 2
		}
		c := &w.Conf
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

const dashboardSelect = `SELECT id, name, description, widgets, is_default, created_at, updated_at FROM mon_dashboards`

func scanDashboard(row pgx.Row) (Dashboard, error) {
	var d Dashboard
	var w []byte
	if err := row.Scan(&d.ID, &d.Name, &d.Description, &w, &d.IsDefault, &d.CreatedAt, &d.UpdatedAt); err != nil {
		return d, err
	}
	unjs(w, &d.Widgets)
	if d.Widgets == nil {
		d.Widgets = []Widget{}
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
		err = tx.QueryRow(ctx, `INSERT INTO mon_dashboards (name, description, widgets, is_default) VALUES ($1, $2, $3, $4) RETURNING id`,
			in.Name, in.Description, js(in.Widgets), in.IsDefault).Scan(&did)
	} else {
		did = *id
		ct, e := tx.Exec(ctx, `UPDATE mon_dashboards SET name = $2, description = $3, widgets = $4, is_default = $5, updated_at = now() WHERE id = $1`,
			did, in.Name, in.Description, js(in.Widgets), in.IsDefault)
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
