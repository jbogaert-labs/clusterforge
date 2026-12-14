package gitops

import (
	"encoding/json"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/drift"
	"github.com/Jonasz1996/clusterforge/internal/templates"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// TestWithDrift: een bestand uit de template dat op de node anders staat,
// komt mee in het plan van Toepassen, ook als de specificatie het niet
// verandert (een nieuwere template met een ander script). Genegeerde
// afwijkingen, pakketten en commando's blijven voor Drift herstellen.
func TestWithDrift(t *testing.T) {
	file := func(p string) templates.Step {
		return templates.Step{Step: protocol.Step{File: &protocol.FileStep{Path: p, Content: "x"}}, Title: "bestand " + p}
	}
	pkg := templates.Step{Step: protocol.Step{Package: &protocol.PackageStep{Names: []string{"curl"}}}}
	after := []templates.Step{pkg, file("/usr/local/lib/clusterforge/platform-ctl.sh"), file("/etc/keepalived/keepalived.conf"), file("/etc/x.conf")}
	raw, _ := json.Marshal([]drift.Finding{
		{Key: "file:/usr/local/lib/clusterforge/platform-ctl.sh:content", Step: "file:/usr/local/lib/clusterforge/platform-ctl.sh"},
		{Key: "file:/etc/keepalived/keepalived.conf:content", Step: "file:/etc/keepalived/keepalived.conf"},
		{Key: "file:/etc/x.conf:content", Step: "file:/etc/x.conf", Ignored: true},
		{Key: "package:curl:installed", Step: "package:curl"},
	})
	drifted := driftSteps(raw)
	// keepalived.conf staat al in het plan door een andere parameter.
	planned := []StepChange{{Step: "file:/etc/keepalived/keepalived.conf", IDs: []string{"file:/etc/keepalived/keepalived.conf"}, Change: "changed"}}
	got := withDrift(planned, after, drifted)
	if len(got) != 2 || got[1].Step != "file:/usr/local/lib/clusterforge/platform-ctl.sh" || got[1].Summary != driftSummary || got[1].Change != "changed" {
		t.Fatalf("plan: %+v", got)
	}
	// Bij het toepassen uit Git komt dezelfde stap terug uit het plan.
	p := Plan{Nodes: []PlanNode{{Hostname: "media-01", Steps: got}}}
	if again := withDrift(planned, after, planDrift(p, "media-01")); len(again) != 2 || again[1].Step != got[1].Step {
		t.Fatalf("opnieuw: %+v", again)
	}
	if none := withDrift(nil, after, driftSteps(nil)); len(none) != 0 {
		t.Fatalf("zonder drift: %+v", none)
	}
}

// TestWithRestart (backlog 275): verandert een bestand, dan loopt de stap
// "herstarten na een wijziging" mee; zonder gewijzigd bestand niet.
func TestWithRestart(t *testing.T) {
	cmd := func(run, unless string) templates.Step {
		return templates.Step{Step: protocol.Step{Command: &protocol.CommandStep{Run: run, Unless: unless}}, Title: "app herstarten na een wijziging"}
	}
	restart := cmd("/usr/local/lib/clusterforge/app-ctl.sh restart-if-changed", "/usr/local/lib/clusterforge/app-ctl.sh unchanged")
	build := cmd("/usr/local/lib/clusterforge/app-ctl.sh bouwen", "/usr/local/lib/clusterforge/app-ctl.sh gebouwd")
	after := []templates.Step{build, restart}
	fileChange := StepChange{Step: "file:/etc/app/base.env", IDs: []string{"file:/etc/app/base.env"}, Change: "changed"}
	got := withRestart([]StepChange{fileChange}, after)
	if len(got) != 2 || got[1].Summary != restartSummary || got[1].IDs[0] != drift.StepIDs(restart)[0] {
		t.Fatalf("met een bestand: %+v", got)
	}
	// Al in het plan: niet dubbel.
	if again := withRestart(got, after); len(again) != 2 {
		t.Fatalf("dubbel: %+v", again)
	}
	pkg := StepChange{Step: "package:curl", IDs: []string{"package:curl"}, Change: "added"}
	if none := withRestart([]StepChange{pkg}, after); len(none) != 1 {
		t.Fatalf("zonder bestand: %+v", none)
	}
	gone := StepChange{Step: "file:/etc/oud", IDs: []string{"file:/etc/oud"}, Change: "removed"}
	if none := withRestart([]StepChange{gone}, after); len(none) != 1 {
		t.Fatalf("weggehaald bestand: %+v", none)
	}
}
