package templates

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// A cluster template names its monitoring templates as a list of names, and
// a name that cannot be the name of a template is refused when the template
// is read, not when a cluster waits for its checks.
func TestParseMonitoring(t *testing.T) {
	base := `name: test
version: 1.0.0
title: Test
cluster_type: generic
roles:
  - name: app
    count: "1"
    vm: { cpu: "1", memory: 1G, disk: 8G }
    steps:
      - package: { names: [x] }
`
	parse := func(extra string) (*Template, error) {
		return Parse(fstest.MapFS{"template.yaml": {Data: []byte(base + extra)}})
	}
	tpl, err := parse("")
	if err != nil || len(tpl.Monitoring) != 0 {
		t.Fatalf("without the field: %v, %v", tpl, err)
	}
	tpl, err = parse("monitoring:\n  - App\n  - The database (HA)\n")
	if err != nil || !slices.Equal(tpl.Monitoring, []string{"App", "The database (HA)"}) {
		t.Fatalf("two names: %v, %v", tpl, err)
	}
	for name, extra := range map[string]string{
		"an empty name":      "monitoring: [App, \"\"]\n",
		"a name with a rim":  "monitoring: [\" App\"]\n",
		"a name with a tail": "monitoring: [\"App \"]\n",
		"the same twice":     "monitoring: [App, Database, App]\n",
	} {
		if _, err := parse(extra); err == nil || !strings.Contains(err.Error(), "monitoring: ongeldige of dubbele naam") {
			t.Errorf("%s: %v", name, err)
		}
	}
	// One name instead of a list is a mistake in the file, not one template.
	if _, err := parse("monitoring: App\n"); err == nil {
		t.Error("a name instead of a list was accepted")
	}
}

// A cluster gets what the version of its own cluster template names, and
// what the newest version names when that version is gone.
func TestMonitoringOf(t *testing.T) {
	file := func(version, monitoring string) *fstest.MapFile {
		return &fstest.MapFile{Data: []byte("name: app\nversion: " + version + `
title: App
cluster_type: generic
` + monitoring + `roles:
  - name: app
    count: "1"
    vm: { cpu: "1", memory: 1G, disk: 8G }
    steps:
      - package: { names: [x] }
`)}
	}
	reg, err := Load(fstest.MapFS{
		"app/1.0.0/template.yaml": file("1.0.0", "monitoring: [Old]\n"),
		"app/1.1.0/template.yaml": file("1.1.0", "monitoring: [New, Database]\n"),
		"app/1.2.0/template.yaml": file("1.2.0", "monitoring: [Newest]\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, version string
		want          []string
	}{
		{"app", "1.0.0", []string{"Old"}},
		{"app", "1.1.0", []string{"New", "Database"}},
		{"app", "0.9.0", []string{"Newest"}},
		{"other", "1.0.0", nil},
	} {
		if got := reg.MonitoringOf(c.name, c.version); !slices.Equal(got, c.want) {
			t.Errorf("%s %s: %q, want %q", c.name, c.version, got, c.want)
		}
	}
	// The shipped templates: an application names its own template, a
	// cluster for anything names none.
	if got := BuiltinRegistry().MonitoringOf("homepage", "1.0.0"); !slices.Equal(got, []string{"ClusterForge homepage"}) {
		t.Errorf("homepage: %q", got)
	}
	if got := BuiltinRegistry().MonitoringOf("docker", "1.0.0"); len(got) != 0 {
		t.Errorf("docker: %q", got)
	}
}
