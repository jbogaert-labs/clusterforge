package publish

import "testing"

// 7/12: nginx.jbogaert.be → npm.jbogaert.be gaf HTTP 400 omdat mode
// ontbrak.
func TestAKRenameBody(t *testing.T) {
	prov := AKProxyProvider{PK: 7, Name: "ClusterForge: nginx.jbogaert.be", ExternalHost: "https://nginx.jbogaert.be", Mode: "forward_single"}
	b := akRenameBody(prov, "npm.jbogaert.be")
	if b["mode"] != "forward_single" || b["external_host"] != "https://npm.jbogaert.be" || b["name"] != "ClusterForge: npm.jbogaert.be" {
		t.Fatalf("body %v", b)
	}
	if _, ok := b["internal_host"]; ok {
		t.Fatalf("internal_host bij forward auth: %v", b)
	}
	prov.Mode, prov.InternalHost, prov.Name = "proxy", "http://10.0.0.5:81", "eigen naam"
	b = akRenameBody(prov, "npm.jbogaert.be")
	if b["internal_host"] != "http://10.0.0.5:81" || b["name"] != nil {
		t.Fatalf("body proxy %v", b)
	}
	app := AKApplication{Slug: "nginx", Name: "Nginx", MetaLaunchURL: "https://nginx.jbogaert.be"}
	patch, slug := akAppRenameBody(app, "nginx.jbogaert.be", "npm.jbogaert.be", "jbogaert.be")
	if slug != "npm" || patch["slug"] != "npm" || patch["name"] != "Npm" || patch["meta_launch_url"] != "https://npm.jbogaert.be" {
		t.Fatalf("applicatie %v %q", patch, slug)
	}
	// Een eigen slug, naam en launch-URL blijven.
	app = AKApplication{Slug: "proxy-beheer", Name: "Proxybeheer", MetaLaunchURL: "https://elders.example/"}
	if patch, _ := akAppRenameBody(app, "nginx.jbogaert.be", "npm.jbogaert.be", "jbogaert.be"); len(patch) != 0 {
		t.Fatalf("eigen applicatie aangepast: %v", patch)
	}
}
