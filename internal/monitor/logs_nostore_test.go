package monitor

import (
	"context"
	"log/slog"
	"os"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// Without a proxy with log storage the log pages get an empty list that
// says so, not an error.
func TestLogsWithoutStore(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	l, err := s.SearchLogs(ctx, LogSearch{})
	if err != nil || !l.NoStore || len(l.Lines) != 0 {
		t.Fatalf("logs: %+v %v", l, err)
	}
	f, err := s.FirewallLogs(ctx, FirewallQuery{})
	if err != nil || !f.NoStore || len(f.Lines) != 0 {
		t.Fatalf("firewall: %+v %v", f, err)
	}
}
