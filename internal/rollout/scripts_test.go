package rollout

import (
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/drift"
)

// TestScriptChoices: alleen afwijkende beheerde scripts, niet genegeerd,
// en alleen op nodes met drift (test 19/12, zabbix-db.sh van 17/11).
func TestScriptChoices(t *testing.T) {
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	rep := drift.Report{Nodes: []drift.NodeReport{
		{NodeID: a, Status: drift.Drift, Findings: []drift.Finding{
			{Step: "file:/usr/local/lib/clusterforge/zabbix-db.sh", Fingerprint: "f2"},
			{Step: "file:/usr/local/lib/clusterforge/zabbix-db.sh", Fingerprint: "f1"},
			{Step: "file:/etc/zabbix/zabbix_server.conf", Fingerprint: "x"},
			{Step: "file:/usr/local/lib/clusterforge/zabbix-restart.sh", Fingerprint: "g", Ignored: true},
		}},
		{NodeID: b, Status: drift.Drift, Findings: []drift.Finding{{Step: "service:nginx", Fingerprint: "y"}}},
		{NodeID: c, Status: drift.InSync},
	}}
	chs := ScriptChoices(rep)
	if len(chs) != 1 || chs[0].NodeID != a || len(chs[0].Steps) != 1 ||
		chs[0].Steps[0].Step != "file:/usr/local/lib/clusterforge/zabbix-db.sh" || len(chs[0].Steps[0].Fingerprints) != 2 ||
		chs[0].Steps[0].Fingerprints[0] != "f1" {
		t.Fatalf("keuze: %+v", chs)
	}
	// Dezelfde afwijking heeft dezelfde naam; een nieuwe vingerafdruk niet.
	if signature(chs) != signature(ScriptChoices(rep)) {
		t.Fatal("naam niet vast")
	}
	rep.Nodes[0].Findings[0].Fingerprint = "f3"
	if signature(chs) == signature(ScriptChoices(rep)) {
		t.Fatal("andere afwijking, zelfde naam")
	}
}
