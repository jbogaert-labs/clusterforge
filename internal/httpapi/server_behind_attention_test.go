package httpapi

import (
	"context"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/selfhost"
)

func TestServerBehindAttention(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	self := selfhost.NewService(e.pool, nil, nil, nil, nil, nil, nil, nil)
	self.Version = "v0.21.0"
	old := e.api.selfHost
	e.api.selfHost = self
	defer func() { e.api.selfHost = old }()
	check := func(want int) {
		t.Helper()
		if _, err := self.CheckSchema(ctx); err != nil {
			t.Fatal(err)
		}
		if items := e.api.serverBehindAttention(ctx); len(items) != want {
			t.Fatalf("%+v, want %d", items, want)
		}
	}
	check(0)
	if _, err := e.pool.Exec(ctx, `INSERT INTO goose_db_version (version_id, is_applied) VALUES (999999, true)`); err != nil {
		t.Fatal(err)
	}
	check(1)
}
