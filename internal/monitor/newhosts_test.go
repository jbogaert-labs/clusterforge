package monitor

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// An administrator chooses the mode of new hosts, also while Zabbix is
// still in use; hosts that exist keep theirs.
func TestNewHostMode(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, events.NewWriter(nil, nil), nil)
	s.ev = nil
	s.SetZabbixInUse(func() bool { return true })
	join := func(name string) string {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO nodes (hostname) VALUES ($1)`, name); err != nil {
			t.Fatal(err)
		}
		if err := s.SyncNodes(ctx); err != nil {
			t.Fatal(err)
		}
		var m string
		if err := pool.QueryRow(ctx, `SELECT mode FROM mon_hosts WHERE name = $1`, name).Scan(&m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	set := func(mode string) error {
		st, err := s.Settings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		st.NewHostMode = mode
		_, err = s.SaveSettings(ctx, events.System(), st)
		return err
	}
	if m := join("old"); m != "zabbix" {
		t.Fatalf("automatic next to Zabbix: %s", m)
	}
	for _, mode := range []string{"cf", "both", "zabbix"} {
		if err := set(mode); err != nil {
			t.Fatal(err)
		}
		if m := join("new-" + mode); m != mode {
			t.Fatalf("chosen %s: %s", mode, m)
		}
	}
	if err := set("nagios"); err == nil {
		t.Fatal("unknown mode accepted")
	}
	if err := set("cf"); err != nil {
		t.Fatal(err)
	}
	dev, err := s.CreateHost(ctx, events.Actor{Type: "user", ID: uuid.NewString()}, HostInput{Name: "switch", Address: "192.0.2.5"})
	if err != nil || dev.Mode != "cf" {
		t.Fatalf("device: %s %v", dev.Mode, err)
	}
	var old string
	if err := pool.QueryRow(ctx, `SELECT mode FROM mon_hosts WHERE name = 'old'`).Scan(&old); err != nil || old != "zabbix" {
		t.Fatalf("existing host: %s %v", old, err)
	}
}

// The dead man's switch goes to the chosen channels, and choosing others
// takes back what was scheduled.
func TestDeadmanChannels(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, nil, nil)
	var got [][]string
	cancels := 0
	s.SetHeartbeat(func(_ context.Context, channels []string, _ string, _ time.Duration, _, _ string) (int, error) {
		got = append(got, channels)
		return 1, nil
	}, func(context.Context, string) error { cancels++; return nil })
	at := time.Now()
	s.roundDone(ctx, at, at)
	st := DefaultSettings
	st.DeadmanChannels = []string{"public"}
	if _, err := s.SaveSettings(ctx, events.System(), st); err != nil {
		t.Fatal(err)
	}
	s.roundDone(ctx, at, at.Add(2*time.Minute))
	// The same channels: nothing is taken back.
	st.GroupThreshold = 4
	if _, err := s.SaveSettings(ctx, events.System(), st); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || len(got[0]) != 0 || !slices.Equal(got[1], []string{"public"}) || cancels != 1 {
		t.Fatalf("channels %v, cancels %d", got, cancels)
	}
}
