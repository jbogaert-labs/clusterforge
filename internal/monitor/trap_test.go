package monitor

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

func TestIngestTrap(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, events.NewWriter(nil, nil), nil)
	s.ev = nil
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	tpl, err := s.CreateTemplate(ctx, admin, TemplateInput{Name: "Backups"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: "backup.status", Type: "trap", ValueType: "unsigned"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: "backup.secure", Type: "trap", ValueType: "unsigned",
		Params: map[string]any{"allowed_hosts": "192.0.2.0/24, 198.51.100.7"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: "icmpping", Type: "simple", ValueType: "unsigned"}); err != nil {
		t.Fatal(err)
	}
	h, err := s.CreateHost(ctx, admin, HostInput{Name: "nas-1", Address: "192.0.2.20", Mode: "cf"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &h.ID}); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour).Unix()
	res, err := s.IngestTrap(ctx, TrapBatch{Source: "203.0.113.5", Authenticated: true, Values: []TrapValue{
		{Host: "NAS-1", Key: "backup.status", Value: "1", Clock: past},
		{Host: "nas-1", Key: "backup.secure", Value: "1"},
		{Host: "nas-1", Key: "icmpping", Value: "1"},
		{Host: "nas-9", Key: "backup.status", Value: "1"},
		{Host: "nas-1", Key: "backup.status", Value: "1", Clock: time.Now().Add(time.Hour).Unix()},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Processed != 1 || res.Failed != 4 || res.Total != 5 || len(res.Errors) != 4 {
		t.Fatalf("result %+v", res)
	}
	// The proxy gets host, key and reason of each.
	want := []TrapRefusal{{"nas-1", "backup.secure", RefusedSender, 1}, {"nas-1", "icmpping", RefusedKey, 1},
		{"nas-9", "backup.status", RefusedHost, 1}, {"nas-1", "backup.status", RefusedFuture, 1}}
	if !slices.Equal(res.Refused, want) {
		t.Fatalf("refused %+v", res.Refused)
	}
	v, ok := s.historyOf(h.ID)("backup.status")
	if !ok || v[0].Value != "1" || v[0].At.Unix() != past {
		t.Fatalf("history %+v", v)
	}
	res, err = s.IngestTrap(ctx, TrapBatch{Source: "198.51.100.7", Values: []TrapValue{{Host: "nas-1", Key: "backup.secure", Value: "0"}}})
	if err != nil || res.Processed != 1 {
		t.Fatalf("allowed sender: %+v %v", res, err)
	}
	if !strings.HasPrefix(res.Info(), "processed: 1; failed: 0; total: 1; seconds spent: ") {
		t.Fatalf("info %q", res.Info())
	}
	// Security review CF-07: without a token (the sender protocol of a
	// proxy) an empty allowed_hosts means the host's own address only;
	// 0.0.0.0/0 opens it to anyone on purpose.
	res, err = s.IngestTrap(ctx, TrapBatch{Source: "203.0.113.5", Values: []TrapValue{{Host: "nas-1", Key: "backup.status", Value: "0"}}})
	if err != nil || res.Processed != 0 || res.Failed != 1 {
		t.Fatalf("foreign sender without token: %+v %v", res, err)
	}
	res, err = s.IngestTrap(ctx, TrapBatch{Source: "192.0.2.20", Values: []TrapValue{{Host: "nas-1", Key: "backup.status", Value: "0"}}})
	if err != nil || res.Processed != 1 {
		t.Fatalf("host itself without token: %+v %v", res, err)
	}
	if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: "backup.open", Type: "trap", ValueType: "unsigned",
		Params: map[string]any{"allowed_hosts": "0.0.0.0/0, ::/0"}}); err != nil {
		t.Fatal(err)
	}
	s.eng.mu.Lock()
	s.eng.trapCfg = nil
	s.eng.mu.Unlock()
	res, err = s.IngestTrap(ctx, TrapBatch{Source: "203.0.113.5", Values: []TrapValue{{Host: "nas-1", Key: "backup.open", Value: "0"}}})
	if err != nil || res.Processed != 1 {
		t.Fatalf("explicit 0.0.0.0/0: %+v %v", res, err)
	}
	if _, err := s.IngestTrap(ctx, TrapBatch{Values: make([]TrapValue, MaxTrapValues+1)}); err == nil {
		t.Fatal("too many values accepted")
	}
}

func TestSNMPTraps(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, events.NewWriter(nil, nil), nil)
	s.ev = nil
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	tpl, err := s.CreateTemplate(ctx, admin, TemplateInput{Name: "UPS traps"})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{`snmptrap["upsTrapOnBattery|1\.3\.6\.1\.4\.1\.318\.0\.5"]`, "snmptrap.fallback"} {
		if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: k, Type: "trap", ValueType: "log"}); err != nil {
			t.Fatal(err)
		}
	}
	h, err := s.CreateHost(ctx, admin, HostInput{Name: "ups-1", Address: "192.0.2.30", Mode: "cf"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &h.ID}); err != nil {
		t.Fatal(err)
	}
	onBattery := "2026-12-21T01:00:00Z ZBXTRAP 192.0.2.30\nVARBINDS:\n  1.3.6.1.6.3.1.1.4.1.0 type=6 value=1.3.6.1.4.1.318.0.5\n"
	other := "2026-12-21T01:00:00Z ZBXTRAP 192.0.2.30\nVARBINDS:\n  1.3.6.1.6.3.1.1.4.1.0 type=6 value=1.3.6.1.4.1.318.0.9\n"
	res, err := s.IngestTrap(ctx, TrapBatch{Source: "192.0.2.30", SNMP: []string{onBattery, other}})
	if err != nil || res.Processed != 2 {
		t.Fatalf("traps: %+v %v", res, err)
	}
	if v, ok := s.historyOf(h.ID)(`snmptrap["upsTrapOnBattery|1\.3\.6\.1\.4\.1\.318\.0\.5"]`); !ok || v[0].Value != onBattery {
		t.Fatalf("matched item: %+v", v)
	}
	if v, ok := s.historyOf(h.ID)("snmptrap.fallback"); !ok || v[0].Value != other {
		t.Fatalf("fallback: %+v", v)
	}
	res, err = s.IngestTrap(ctx, TrapBatch{Source: "192.0.2.99", SNMP: []string{other}})
	if err != nil || res.Failed != 1 {
		t.Fatalf("unknown sender: %+v %v", res, err)
	}
}
