package monitor

import (
	"slices"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/agent"
)

// TestOfficialZabbixTemplates imports every shipped Zabbix template and
// fails when an item, trigger, discovery rule or override is lost, or when
// an item would get no value from ClusterForge.
func TestOfficialZabbixTemplates(t *testing.T) {
	agentKeys := agent.NativeItemKeys()
	readable := func(typ, key string) bool {
		name, _ := ParseKey(key)
		switch {
		case isBuiltin(typ, key):
			return true
		case typ == "agent":
			return slices.Contains(agentKeys, name)
		case typ == "http" || typ == "script":
			_, ok := pveAPIKeys[name]
			return ok || typ == "http"
		}
		// Trap items (trapper and SNMP traps) are sent in.
		return proxyTypes[typ] || typ == "dependent" || typ == "calculated" || typ == "trap"
	}
	// Losses that are expected: ClusterForge draws its own graphs.
	allowed := func(e SkipEntry) bool {
		return strings.Contains(e.Reason, "grafiek- of hostprototypes")
	}
	for _, pk := range officialPacks {
		x, err := parseExport(pk.content())
		if err != nil {
			t.Fatalf("%s: %v", pk.Key, err)
		}
		plans := planImport(x)
		if len(plans) != 1 {
			t.Fatalf("%s: %d templates", pk.Key, len(plans))
		}
		p := plans[0]
		for _, e := range p.report.Skipped {
			if !allowed(e) {
				t.Errorf("%s: lost %s %s: %s", pk.Key, e.Kind, e.Name, e.Reason)
			}
		}
		if err := p.input.normalize(); err != nil {
			t.Errorf("%s: %v", pk.Key, err)
		}
		for _, it := range p.items {
			if !readable(it.Type, it.Key) {
				t.Errorf("%s: item %s (%s) gets no value", pk.Key, it.Key, it.Type)
			}
		}
		for _, r := range p.rules {
			if !readable(r.Type, r.Key) {
				t.Errorf("%s: discovery rule %s (%s) gets no value", pk.Key, r.Key, r.Type)
			}
			for _, it := range r.ItemPrototypes {
				if !readable(it.Type, it.Key) {
					t.Errorf("%s: item prototype %s (%s) gets no value", pk.Key, it.Key, it.Type)
				}
			}
			for _, tr := range r.TriggerPrototypes {
				if _, err := ParseExpression(tr.Expression); err != nil {
					t.Errorf("%s: trigger prototype %s: %v", pk.Key, tr.Name, err)
				}
			}
		}
		for _, tr := range p.triggers {
			if _, err := ParseExpression(tr.Expression); err != nil {
				t.Errorf("%s: trigger %s: %v", pk.Key, tr.Name, err)
			}
		}
	}
	// The Linux template keeps its override: no inode items on btrfs/zfs.
	x, _ := parseExport(officialPacks[0].content())
	var ov []LLDOverride
	for _, r := range planImport(x)[0].rules {
		ov = append(ov, r.Overrides...)
	}
	if len(ov) != 1 || len(ov[0].Operations) != 1 || ov[0].Operations[0].Discover == nil || *ov[0].Operations[0].Discover {
		t.Fatalf("override %+v", ov)
	}
}

func TestPacksListOfficialFirst(t *testing.T) {
	ps := Packs()
	if len(ps) < len(officialPacks) || !ps[0].Official || ps[0].Key != "zabbix-linux" {
		t.Fatalf("%+v", ps)
	}
}
