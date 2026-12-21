package templates

import (
	"strings"
	"testing"
)

// TestClusterForgeMonInputs: the monitoring inputs of the ClusterForge
// cluster can require SNMP communities and switch syslog off (security
// review CF-07). By default nothing changes for existing clusters.
func TestClusterForgeMonInputs(t *testing.T) {
	tpl, c := cfContext(t, map[string]any{"monitoring": true}, 1)
	files, _ := npmFiles(t, tpl, c)
	mon := files["/opt/cf-clusterforge/mon.yaml"]
	if strings.Contains(mon, "CF_MON_SNMPTRAP_COMMUNITIES") || strings.Contains(mon, "CF_MON_SYSLOG_ADDR") {
		t.Fatalf("standaard zonder communities en met syslog:\n%s", mon)
	}
	_, c2 := cfContext(t, map[string]any{"monitoring": true, "snmptrap_communities": "ups-traps,nas", "syslog": false}, 1)
	files2, _ := npmFiles(t, tpl, c2)
	mon2 := files2["/opt/cf-clusterforge/mon.yaml"]
	for _, w := range []string{`CF_MON_SNMPTRAP_COMMUNITIES: "ups-traps,nas"`, `CF_MON_SYSLOG_ADDR: "off"`} {
		if !strings.Contains(mon2, w) {
			t.Errorf("mon.yaml mist %q:\n%s", w, mon2)
		}
	}
	if _, err := tpl.Validate(map[string]any{"vip": "192.0.2.60", "db_vip": "192.0.2.61", "snmptrap_communities": "a b"}); err == nil {
		t.Error("community met spatie aangenomen")
	}
}
