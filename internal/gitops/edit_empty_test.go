package gitops

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/deploy"
	"github.com/Jonasz1996/clusterforge/internal/templates"
)

// Bug 7/12: POST /clusters/{id}/spec gaf 400 "camera_host mag niet leeg
// zijn" en daarna "lidarr_image mag niet leeg zijn" als de GUI of de API een
// lege string meestuurde voor een optioneel veld. Leeg = niet gezet, voor
// elke template.
func TestEditEmptyMeansUnset(t *testing.T) {
	reg := templates.BuiltinRegistry()
	tpl, ok := reg.Latest("media-platform")
	if !ok {
		t.Fatal("geen media-platform")
	}
	params, err := tpl.Validate(map[string]any{
		"vip": "192.168.10.145", "vrid": 50, "auth_pass": "geheim12", "db_vip": "192.168.10.144",
		"platform_ref": "main", "seaweedfs_image": "chrislusf/seaweedfs:3.97", "db_password": "Wachtwoord-123",
		"office_jwt_secret": "officegeheim1", "office_link_secret": "linkgeheim12", "media_worker_key": "mediasleutel1",
		"camera_opslag": "/srv/ssd", "gpu_naam": "3060 Ti", "lidarr_image": "lscr.io/linuxserver/lidarr:2.9",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range tpl.Secrets() {
		delete(params, s)
	}
	cl := &Cluster{ID: uuid.New(), Slug: "media", Name: "Media", Environment: "prod", Spec: &deploy.Spec{
		Template: deploy.SpecTemplate{Name: tpl.Name, Version: tpl.Version}, Params: params,
		Cluster: templates.ClusterInfo{Name: "Media", Slug: "media", Environment: "prod"},
		Nodes: []deploy.SpecNode{{NodeID: uuid.New(), Hostname: "m1", Role: "node", Index: 1}, {NodeID: uuid.New(), Hostname: "m2", Role: "node", Index: 2},
			{NodeID: uuid.New(), Hostname: "m3", Role: "node", Index: 3}},
	}}
	s := &Service{dep: &deploy.Service{Templates: reg}}
	ch, err := s.checkEdit(cl, Edit{Params: map[string]any{
		"camera_host": "", "lidarr_image": "", "qbit_image": "  ", "gpu_naam": "", "camera_opslag": "", "vip": "", "cpu": "",
		"trusted_proxies": "", "nas_dir": "",
	}})
	if err != nil {
		t.Fatalf("lege optionele velden geweigerd: %v", err)
	}
	for name, want := range map[string]any{
		"camera_host": "", "lidarr_image": "", "qbit_image": "", "nas_dir": "", "trusted_proxies": "",
		// "Leeg = uit": blijft leeg, niet de standaard 3060 Ti.
		"gpu_naam": "",
		// Leeg zonder "leeg mag": niet veranderen (nooit stil terug naar de standaard).
		"camera_opslag": "/srv/ssd",
		// Vast na de uitrol: blijft wat het was.
		"vip": "192.168.10.145", "cpu": params["cpu"],
	} {
		if got := ch.Params[name]; got != want {
			t.Errorf("%s: %#v, verwacht %#v", name, got, want)
		}
	}
	// Een lege Versie verandert niets (niet terug naar main).
	cl.Spec.Params["platform_ref"] = "lu4uv3"
	ch, err = s.checkEdit(cl, Edit{Params: map[string]any{"platform_ref": ""}})
	if err != nil || ch.Params["platform_ref"] != "lu4uv3" {
		t.Fatalf("lege Versie: %v %v", err, ch)
	}
	// Zonder huidige waarde en zonder standaard: mag niet leeg zijn.
	delete(cl.Spec.Params, "db_vip")
	if _, err := s.checkEdit(cl, Edit{Params: map[string]any{"db_vip": ""}}); err == nil {
		t.Fatal("leeg db_vip aanvaard")
	} else if ve, ok := err.(ValidationError); !ok || ve.Field != "params.db_vip" {
		t.Fatalf("fout: %#v", err)
	}
}

// In Git net zo: een leeg VIP (vast na de uitrol) blijft wat het was.
func TestCheckEmptyKeeps(t *testing.T) {
	src := strings.Replace(webYAML, "  vip: 10.0.20.100\n", "  vip: \"\"\n", 1)
	ch, errs, _ := check(t, src, web())
	if len(errs) > 0 || ch.Params["vip"] != "10.0.20.100" {
		t.Fatalf("leeg vip: %s %v", errText(errs), ch)
	}
	// Een nieuw cluster zonder VIP: verplicht.
	if _, errs, _ := check(t, src, nil); !strings.Contains(errText(errs), "params.vip: VIP mag niet leeg zijn") {
		t.Fatalf("nieuw cluster zonder vip: %s", errText(errs))
	}
}
