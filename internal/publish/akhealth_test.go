package publish

import (
	"strings"
	"testing"
	"time"
)

func TestAKHealthNotices(t *testing.T) {
	now := time.Date(2026, 11, 30, 20, 0, 0, 0, time.UTC)
	managed := "goauthentik.io/crypto/jwt-managed"
	exp := func(d time.Duration) *time.Time { t := now.Add(d); return &t }
	ak := AKRead{
		Outposts: []AKOutpost{
			{PK: "a", Name: "embedded", Providers: []int{1}},
			{PK: "b", Name: "lxc-outpost", Providers: []int{2}},
			{PK: "c", Name: "leeg"}, // zonder providers: telt niet
		},
		Health: &AKHealth{
			Outposts: map[string][]AKOutpostHealth{
				"a": {{LastSeen: now.Add(-time.Minute), Version: "2025.10.1"}},
				"b": {{LastSeen: now.Add(-time.Hour), Version: "2025.8.0", VersionShould: "2025.10.1", VersionOutdated: true}},
				"c": {},
			},
			Certs: []AKCert{
				{Name: "auth.bogaert.be", Expiry: exp(5 * 24 * time.Hour)},
				{Name: "oud", Expiry: exp(-time.Hour)},
				{Name: "jwt", Expiry: exp(-time.Hour), Managed: &managed},
				{Name: "ver", Expiry: exp(300 * 24 * time.Hour)},
				{Name: "sleutel"},
			},
		},
	}
	ns := akHealthNotices(ak, now)
	got := map[string]Notice{}
	for _, n := range ns {
		got[n.ID] = n
	}
	if d := got["publish-ak-outpost"]; !d.Red || d.Count != 1 || !strings.HasPrefix(d.Names[0], "lxc-outpost (laatst gezien") {
		t.Fatalf("dode outpost: %+v", d)
	}
	if e := got["publish-ak-cert-expired"]; !e.Red || len(e.Names) != 1 || !strings.HasPrefix(e.Names[0], "oud") {
		t.Fatalf("verlopen: %+v", e)
	}
	if s := got["publish-ak-cert-soon"]; s.Red || len(s.Names) != 1 || s.Names[0] != "auth.bogaert.be (nog 5 dagen)" {
		t.Fatalf("binnenkort: %+v", s)
	}
	if o := got["publish-ak-outpost-old"]; len(o.Names) != 1 {
		t.Fatalf("versie: %+v", o)
	}
	if len(ns) != 4 {
		t.Fatalf("meldingen: %+v", ns)
	}
	v := akHealthView(ak, now)
	if len(v.Outposts) != 2 || !v.Outposts[0].Alive || v.Outposts[1].Alive || len(v.Certs) != 4 || v.Certs[0].Name != "oud" && v.Certs[0].Name != "jwt" {
		t.Fatalf("view: %+v", v)
	}
	// Oude lezing zonder gezondheid: niets.
	if ns := akHealthNotices(AKRead{}, now); ns != nil {
		t.Fatalf("zonder gezondheid: %+v", ns)
	}
}

func TestDeadOutposts(t *testing.T) {
	now := time.Date(2026, 11, 30, 20, 0, 0, 0, time.UTC)
	ak := AKRead{
		Outposts: []AKOutpost{{PK: "a", Name: "embedded", Providers: []int{1}}, {PK: "b", Name: "nooit", Providers: []int{2}}},
		Health:   &AKHealth{Outposts: map[string][]AKOutpostHealth{"a": {{LastSeen: now.Add(-time.Minute)}}, "b": {}}},
	}
	d := deadOutposts(ak, now)
	if len(d) != 1 || d[0].PK != "b" || d[0].lastText() != "nooit gemeld" {
		t.Fatalf("%+v", d)
	}
}
