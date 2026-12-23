package agentconf

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// Security review CF-03: a new installation gives agents the HTTPS
// listener with its pinned key as the default; an installation that keeps
// plain HTTP (migrated from before) does not change.
func TestHTTPSDefault(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil)
	s.Advertise, s.TLSPort, s.Pin = "192.0.2.10", 8443, "abc="
	e, err := s.Endpoints(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if e.ServerURL != "https://192.0.2.10:8443" || e.PinFor(e.ServerURL) != "abc=" || e.Insecure() {
		t.Fatalf("new installation: %+v", e)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO agent_endpoint_settings (https_default) VALUES (false)
		ON CONFLICT ((true)) DO UPDATE SET https_default = false`); err != nil {
		t.Fatal(err)
	}
	if e, err = s.Endpoints(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if e.ServerURL != "http://192.0.2.10:8080" {
		t.Fatalf("existing installation: %+v", e)
	}
	// Without the HTTPS listener the default stays plain HTTP.
	s.TLSPort = 0
	if _, err := pool.Exec(ctx, `UPDATE agent_endpoint_settings SET https_default = true`); err != nil {
		t.Fatal(err)
	}
	if e, _ = s.Endpoints(ctx, ""); e.ServerURL != "http://192.0.2.10:8080" {
		t.Fatalf("no listener: %+v", e)
	}
}
