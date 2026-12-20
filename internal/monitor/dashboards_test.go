package monitor

import (
	"context"
	"log/slog"
	"os"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

func TestDashboards(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	host := uuid.New()

	bad := []DashboardInput{
		{Name: ""},
		{Name: "x", Widgets: []Widget{{ID: "a", Type: "chart"}}},
		{Name: "x", Widgets: []Widget{{ID: "a", Type: "graph"}}},
		{Name: "x", Widgets: []Widget{{ID: "a", Type: "text"}, {ID: "a", Type: "text"}}},
		{Name: "x", Widgets: []Widget{{ID: "a", Type: "graph", Conf: WidgetConfig{HostID: &host, Key: "cpu", Range: "3d"}}}},
	}
	for i, in := range bad {
		if _, err := s.SaveDashboard(ctx, admin, nil, in); err == nil {
			t.Fatalf("bad %d accepted", i)
		}
	}
	a, err := s.SaveDashboard(ctx, admin, nil, DashboardInput{Name: "Overview", IsDefault: true, Widgets: []Widget{
		{ID: "p", Type: "problems", W: 6},
		{ID: "g", Type: "graph", W: 99, Conf: WidgetConfig{HostID: &host, Key: "system.cpu.util"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !a.IsDefault || a.Widgets[0].Conf.Limit != 20 || a.Widgets[1].W != 4 || a.Widgets[1].Conf.Range != "1d" {
		t.Fatalf("defaults: %+v", a)
	}
	b, err := s.SaveDashboard(ctx, admin, nil, DashboardInput{Name: "Network", IsDefault: true})
	if err != nil {
		t.Fatal(err)
	}
	list, err := s.Dashboards(ctx)
	if err != nil || len(list) != 2 || list[0].ID != b.ID || list[1].IsDefault {
		t.Fatalf("one default: %+v %v", list, err)
	}
	if _, err := s.SaveDashboard(ctx, admin, nil, DashboardInput{Name: "Network"}); err == nil {
		t.Fatal("duplicate name accepted")
	}
	if err := s.DeleteDashboard(ctx, admin, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Dashboard(ctx, a.ID); err != ErrNotFound {
		t.Fatalf("deleted: %v", err)
	}
}
