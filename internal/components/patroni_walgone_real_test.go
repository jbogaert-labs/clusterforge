package components

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// TestRealPatroniReplicaWALGone: een replica staat zo lang uit dat de
// primary zijn WAL opruimde. Hij komt terug als "running", zonder ooit nog
// te streamen; met maar één replica zag ClusterForge dat niet. De agent
// moet het zeggen, en opnieuw opbouwen brengt hem terug.
func TestRealPatroniReplicaWALGone(t *testing.T) {
	r := newRealPatroni(t)
	pg1, pg2 := r.nodes[0], r.nodes[1]
	ctx := context.Background()
	for _, n := range r.nodes {
		r.startEtcd(n)
	}
	r.startPatroni(pg1)
	r.wait("pg1 primary", 2*time.Minute, func() bool { return r.primary() == pg1 })
	// De agent roept psql aan zoals op een node; hier naar de socket van pg2.
	state := func() *protocol.DBPatroni {
		a := r.agent(pg2)
		a.Exec = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			cmd := exec.CommandContext(ctx, name, args...)
			if !r.asPostgres {
				cmd = exec.CommandContext(ctx, args[3], append([]string{"-U", "postgres"}, args[4:]...)...)
			}
			cmd.Env = append(os.Environ(), "PGHOST="+filepath.Join(pg2.dir, "sock"), "PGPORT=5432")
			return cmd.CombinedOutput()
		}
		if s := a.PatroniStatus(ctx); s.Error == "" {
			return s
		}
		return nil
	}
	streams := func() bool {
		s := state()
		return s != nil && s.Role == "replica" && s.State == "running" && s.Replication == "streaming"
	}
	r.startPatroni(pg2)
	r.wait("pg2 streamt", 2*time.Minute, streams)
	sql := func(q string) string {
		t.Helper()
		out, err := r.psql(pg1, q)
		if err != nil {
			t.Fatalf("%s: %v %s", q, err, out)
		}
		return out
	}
	sql("CREATE TABLE proef (id int)")

	// pg2 valt uit; na de ttl haalt Patroni zijn slot weg.
	r.kill(pg2, true)
	r.wait("het slot van pg2 weg", time.Minute, func() bool { return sql("SELECT count(*) FROM pg_replication_slots") == "0" })
	// Meer WAL dan wal_keep_size, en dan opruimen.
	sql("ALTER SYSTEM SET wal_keep_size = 0")
	sql("SELECT pg_reload_conf()")
	for range 3 {
		for range 4 {
			sql("INSERT INTO proef VALUES (1)")
			sql("SELECT pg_switch_wal()")
		}
		sql("CHECKPOINT")
	}

	r.startEtcd(pg2)
	r.startPatroni(pg2)
	r.wait("pg2 draait, maar repliceert niet", time.Minute, func() bool {
		s := state()
		return s != nil && s.Role == "replica" && s.State == "running" && s.Replication == protocol.DBReplicationStopped
	})
	// Vanzelf komt het niet goed.
	for range 10 {
		if s := state(); s == nil || s.Replication != protocol.DBReplicationStopped {
			t.Fatalf("pg2 zonder zijn WAL: %+v", s)
		}
		time.Sleep(time.Second)
	}

	// De leader zelf bouwt Patroni nooit opnieuw op.
	if res := r.agent(pg1).PatroniOp(ctx, &protocol.DBPatroniRequest{Action: protocol.DBPatroniReinit}); res.Error == "" {
		t.Error("reinitialize op de primary mocht")
	}
	if res := r.agent(pg2).PatroniOp(ctx, &protocol.DBPatroniRequest{Action: protocol.DBPatroniReinit}); res.Error != "" {
		t.Fatalf("opnieuw opbouwen: %s", res.Error)
	}
	r.wait("pg2 streamt weer", 2*time.Minute, streams)
	if out, err := r.psql(pg2, "SELECT count(*) FROM proef"); err != nil || strings.TrimSpace(out) != "12" {
		t.Errorf("rijen op pg2: %v %q", err, out)
	}
	if r.primary() != pg1 {
		t.Error("pg1 is niet meer de primary")
	}
}
