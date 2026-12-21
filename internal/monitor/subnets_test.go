package monitor

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// TestSubnetRules checks the rules, keeps scans as a proxy would answer
// them, adds the new addresses as hosts and disables the ones that stay
// away.
func TestSubnetRules(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}

	for _, bad := range []SubnetRuleInput{
		{Name: "", CIDR: "192.0.2.0/24"},
		{Name: "x", CIDR: "192.0.2.0/21"},
		{Name: "x", CIDR: "2001:db8::/120"},
		{Name: "x", CIDR: "192.0.2.0/24", Ports: []int{0}},
		{Name: "x", CIDR: "192.0.2.0/24", IntervalMinutes: 1},
		{Name: "x", CIDR: "192.0.2.0/24", Exclude: []string{"nope"}},
		{Name: "x", CIDR: "192.0.2.0/24", SNMP: &SubnetSNMP{Version: "3"}},
	} {
		if _, err := s.SaveSubnetRule(ctx, admin, nil, bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	r, err := s.SaveSubnetRule(ctx, admin, nil, SubnetRuleInput{Name: "lab", CIDR: "192.0.2.17/24", Ports: []int{443, 22, 22},
		Exclude: []string{"192.0.2.1", "192.0.2.240/28"}, SNMP: &SubnetSNMP{Version: "2c", Community: "s3cret"}, AddHosts: true,
		Tags: []Tag{{Tag: "site", Value: "lab"}}, DisableAfterDays: 3})
	if err != nil {
		t.Fatal(err)
	}
	if r.CIDR != "192.0.2.0/24" || !slices.Equal(r.Ports, []int{22, 443}) || r.IntervalMinutes != 60 || !r.Enabled || r.SNMP.Community != "s3cret" {
		t.Fatalf("rule: %+v", r)
	}
	if m := r.Masked(); m.SNMP.Community != SecretMask || r.SNMP.Community != "s3cret" {
		t.Fatalf("masked: %+v", m.SNMP)
	}
	// Saving the masked community keeps the stored one.
	in := SubnetRuleInput{Name: "lab", CIDR: r.CIDR, Ports: r.Ports, SNMP: &SubnetSNMP{Version: "2c", Community: SecretMask}, AddHosts: true,
		Tags: r.Tags, DisableAfterDays: 3, Exclude: r.Exclude}
	if r, err = s.SaveSubnetRule(ctx, admin, &r.ID, in); err != nil || r.SNMP.Community != "s3cret" {
		t.Fatalf("update: %+v %v", r.SNMP, err)
	}

	run := SubnetRun{}
	hits := []SubnetHit{
		{IP: "192.0.2.10", ICMP: true, Ports: []int{22}, DNS: "web.example"},
		{IP: "192.0.2.11", Ports: []int{443}, SNMPName: "switch-1", SNMPDescr: "Switch", SNMPOID: "1.3.6.1.4.1.9"},
		{IP: "198.51.100.1", ICMP: true}, // outside the subnet
	}
	if err := s.storeSubnetHits(ctx, r, hits, &run); err != nil {
		t.Fatal(err)
	}
	if run.Found != 2 || run.New != 2 || run.Added != 2 {
		t.Fatalf("first run: %+v", run)
	}
	devs, err := s.SubnetDevices(ctx, r.ID)
	if err != nil || len(devs) != 2 || devs[0].HostName != "web.example" || devs[1].HostName != "switch-1" {
		t.Fatalf("devices: %+v %v", devs, err)
	}
	sw, err := s.host(ctx, *devs[1].HostID)
	if err != nil {
		t.Fatal(err)
	}
	applied, _ := s.appliedTemplates(ctx)
	if !slices.Contains(applied[sw.ID], TemplateSNMP) || slices.Contains(applied[sw.ID], TemplatePing) ||
		!slices.Contains(sw.Tags, Tag{Tag: "discovered", Value: "lab"}) {
		t.Fatalf("switch host: %+v %v", sw, applied[sw.ID])
	}
	for _, m := range sw.Macros {
		if m.Macro == "{$SNMP_COMMUNITY}" && !m.Secret {
			t.Fatal("community not secret")
		}
	}

	// Second run: .11 is gone, .12 is new and has the name of an existing host.
	run = SubnetRun{}
	if err := s.storeSubnetHits(ctx, r, []SubnetHit{{IP: "192.0.2.10", ICMP: true}, {IP: "192.0.2.12", ICMP: true, DNS: "web.example"}}, &run); err != nil {
		t.Fatal(err)
	}
	if run.Found != 2 || run.New != 1 || run.Gone != 1 || run.Added != 1 {
		t.Fatalf("second run: %+v", run)
	}
	devs, _ = s.SubnetDevices(ctx, r.ID)
	if devs[1].Up || devs[2].HostName != "web.example-192-0-2-12" {
		t.Fatalf("after second run: %+v", devs)
	}
	// Away longer than disable_after_days: its host is disabled.
	if _, err := pool.Exec(ctx, `UPDATE mon_subnet_found SET last_seen = now() - interval '4 days' WHERE ip = '192.0.2.11'`); err != nil {
		t.Fatal(err)
	}
	if err := s.storeSubnetHits(ctx, r, []SubnetHit{{IP: "192.0.2.10", ICMP: true}}, &SubnetRun{}); err != nil {
		t.Fatal(err)
	}
	if sw, _ = s.host(ctx, sw.ID); sw.Enabled {
		t.Fatal("host of a device that stays away is still on")
	}
	// It comes back: on again.
	if err := s.storeSubnetHits(ctx, r, []SubnetHit{{IP: "192.0.2.11", SNMPOID: "1.3.6.1.4.1.9"}}, &SubnetRun{}); err != nil {
		t.Fatal(err)
	}
	if sw, _ = s.host(ctx, sw.ID); !sw.Enabled {
		t.Fatal("host that came back stays off")
	}

	// Without add_hosts, by hand.
	r2, err := s.SaveSubnetRule(ctx, admin, nil, SubnetRuleInput{Name: "guest", CIDR: "198.51.100.0/28", Ports: []int{80}})
	if err != nil {
		t.Fatal(err)
	}
	run = SubnetRun{}
	if err := s.storeSubnetHits(ctx, r2, []SubnetHit{{IP: "198.51.100.5", Ports: []int{80}}}, &run); err != nil || run.Added != 0 {
		t.Fatalf("no add: %+v %v", run, err)
	}
	devs, _ = s.SubnetDevices(ctx, r2.ID)
	d, err := s.AddSubnetDevice(ctx, admin, devs[0].ID)
	if err != nil || d.HostID == nil || d.HostName != "198.51.100.5" {
		t.Fatalf("add by hand: %+v %v", d, err)
	}
	if _, err := s.AddSubnetDevice(ctx, admin, devs[0].ID); err == nil {
		t.Fatal("added twice")
	}

	// Built-in counts.
	br := s.newBuiltinRun(ctx, time.Now())
	if v, err := br.value(&engHost{}, "cf.subnet.new[lab,1]"); err != nil || v != "3" {
		t.Fatalf("new: %q %v", v, err)
	}
	if v, err := br.value(&engHost{}, "cf.subnet.up"); err != nil || v != "2" {
		t.Fatalf("up: %q %v", v, err)
	}

	// Without a proxy a run records the error.
	res, err := s.RunSubnetRule(ctx, r.ID)
	if err != nil || res.Error == "" {
		t.Fatalf("run without proxy: %+v %v", res, err)
	}
	if err := s.DeleteSubnetRule(ctx, admin, r.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSubnetRule(ctx, admin, r.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice: %v", err)
	}
	if _, err := s.host(ctx, sw.ID); err != nil {
		t.Fatalf("host gone with the rule: %v", err)
	}
}
