package dockernet

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// TestRealDocker draait de scripts tegen een echte Docker (alleen met
// CF_DOCKERNET_IT=1: het maakt netwerken en een container).
func TestRealDocker(t *testing.T) {
	if os.Getenv("CF_DOCKERNET_IT") != "1" {
		t.Skip("CF_DOCKERNET_IT=1 voor de test met echte Docker")
	}
	sh := func(s string) []string {
		out, err := exec.Command("sh", "-c", s).CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s\n%s", err, s, out)
		}
		return strings.Split(string(out), "\n")
	}
	m, ok := Parse(sh(StatusScript))
	if !ok || !m.Docker || !m.Active {
		t.Fatalf("%+v", m)
	}
	var app, unused, stopped Network
	for _, n := range m.Networks {
		switch n.Name {
		case "cf-test_default":
			app = n
		case "unused1":
			unused = n
		case "stopnet":
			stopped = n
		}
	}
	if !app.Conflict() || app.Running != 1 || app.All != 1 || app.Project != "cf-test" || !unused.Conflict() || unused.All != 0 || unused.Project != "" {
		t.Fatalf("%+v %+v", app, unused)
	}
	// Een nooit gestarte container telt mee: niet ongebruikt.
	if stopped.All != 1 || stopped.Running != 0 {
		t.Fatalf("%+v", stopped)
	}
	sh(RemoveScript(stopped))
	if out := sh("docker network ls -q --filter name=^stopnet$"); strings.TrimSpace(strings.Join(out, "")) == "" {
		t.Fatal("netwerk met een gestopte container verwijderd")
	}
	sh(RemoveScript(unused))
	in, ctrs, err := ParseInspect(sh(InspectScript(app)), app.Name)
	if err != nil || len(ctrs) != 1 || !slices.Contains(ctrs[0].Aliases, "web") {
		t.Fatalf("%+v %+v %v", in, ctrs, err)
	}
	var used []string
	for _, n := range m.Networks {
		used = append(used, n.Subnets...)
	}
	sub, _ := FreeSubnet(used)
	t.Log(strings.Join(sh(ReplaceScript(in, ctrs, sub)), "\n"))
	m2, _ := Parse(sh(StatusScript))
	for _, n := range m2.Networks {
		if n.Name == "unused1" {
			t.Fatal("ongebruikt netwerk staat er nog")
		}
		if n.Name == "cf-test_default" && (n.Conflict() || n.Running != 1 || n.Project != "cf-test" || n.Subnets[0] != sub.String()) {
			t.Fatalf("na vervangen: %+v", n)
		}
	}
	out := sh(`docker inspect -f '{{json .NetworkSettings.Networks}}' c1`)
	if !strings.Contains(strings.Join(out, ""), `"web"`) {
		t.Fatalf("alias weg: %s", out)
	}
}
