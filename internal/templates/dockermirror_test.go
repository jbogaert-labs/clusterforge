package templates

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// TestDockerMirrorRoles (8/12): elke ingebouwde rol met Docker vraagt
// mirror.gcr.io op de firewall; een rol zonder Docker niet.
func TestDockerMirrorRoles(t *testing.T) {
	var with []string
	for _, tp := range Builtin() {
		for _, role := range tp.Roles {
			n := BuiltinRegistry().NetworkFor(tp.Name, tp.Version, role.Name)
			has := n != nil && slices.Contains(n.EgressFQDN, DockerMirrorHost)
			if has != roleUsesDocker(role) {
				t.Errorf("%s %s rol %s: mirror %v, docker %v", tp.Name, tp.Version, role.Name, has, roleUsesDocker(role))
			}
			if has {
				with = append(with, tp.Name+"/"+role.Name)
			}
		}
	}
	for _, want := range []string{"media-platform/camera", "media-platform/node", "docker/docker", "generic/app"} {
		if !slices.Contains(with, want) {
			t.Errorf("%s zonder mirror (wel: %v)", want, with)
		}
	}
	t.Logf("rollen met Docker: %v", with)
}

func TestWithDockerMirror(t *testing.T) {
	cmd := func(run string) Step { return Step{Step: protocol.Step{Command: &protocol.CommandStep{Run: run}}} }
	file := func(p, c string) Step {
		return Step{Step: protocol.Step{File: &protocol.FileStep{Path: p, Content: c}}}
	}
	isMirror := func(s Step) bool { return s.Command != nil && s.Command.Run == DockerMirrorScript }

	// Na de installatie, vóór de build (de camera van 8/12).
	steps := withDockerMirror([]Step{
		file("/usr/local/lib/clusterforge/camera-ctl.sh", "docker compose up # zet json-file in /etc/docker/daemon.json"),
		cmd("DEBIAN_FRONTEND=noninteractive apt-get install -y docker.io docker-compose && systemctl enable --now docker"),
		cmd("/usr/local/lib/clusterforge/camera-ctl.sh up"),
	})
	if len(steps) != 4 || !isMirror(steps[2]) || steps[2].Title != DockerMirrorTitle {
		t.Fatalf("camera: %+v", steps)
	}
	// Idempotent.
	if again := withDockerMirror(steps); len(again) != 4 {
		t.Fatal("tweede keer een extra stap")
	}
	// Na de stap die daemon.json schrijft; de inhoud krijgt de mirror en
	// behoudt de rest.
	steps = withDockerMirror([]Step{
		{Step: protocol.Step{Package: &protocol.PackageStep{Names: []string{"docker.io", "keepalived"}}}},
		file(DockerDaemonJSON, `{"live-restore": true, "registry-mirrors": ["https://eigen.example"]}`),
		{Step: protocol.Step{Service: &protocol.ServiceStep{Name: "docker"}}},
	})
	if len(steps) != 4 || !isMirror(steps[2]) {
		t.Fatalf("generic: %+v", steps)
	}
	var doc struct {
		LiveRestore bool     `json:"live-restore"`
		Mirrors     []string `json:"registry-mirrors"`
	}
	if err := json.Unmarshal([]byte(steps[1].File.Content), &doc); err != nil || !doc.LiveRestore ||
		!slices.Equal(doc.Mirrors, []string{"https://eigen.example", DockerMirror}) {
		t.Fatalf("daemon.json: %v %s", err, steps[1].File.Content)
	}
	// Bestaande Docker zonder installatiestap: vóór het eerste gebruik.
	steps = withDockerMirror([]Step{file("/etc/x", "a"), cmd("docker compose -p x up -d")})
	if len(steps) != 3 || !isMirror(steps[1]) {
		t.Fatalf("bestaand: %+v", steps)
	}
	// Geen Docker: niets.
	if steps = withDockerMirror([]Step{cmd("systemctl restart nginx"), file("/etc/dockerhost.conf", "docker")}); len(steps) != 2 {
		t.Fatalf("zonder docker: %+v", steps)
	}
}

func TestDockerMirrorTemplatesRendered(t *testing.T) {
	for _, name := range []string{"docker", "generic"} {
		raw, err := builtinFS.ReadFile("builtin/" + name + "/1.0.0/files/daemon.json.tmpl")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"registry-mirrors": ["`+DockerMirror+`"]`) {
			t.Errorf("%s: daemon.json.tmpl zonder mirror", name)
		}
	}
}
