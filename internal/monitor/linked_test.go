package monitor

import (
	"testing"

	"github.com/google/uuid"
)

func TestAddLinked(t *testing.T) {
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	cfg := &engConfig{templates: map[uuid.UUID]*engTemplate{
		a: {id: a, name: "CF Linux", linked: []string{"Linux by Zabbix agent", "missing"}},
		b: {id: b, name: "Linux by Zabbix agent", linked: []string{"Base"}},
		c: {id: c, name: "Base", linked: []string{"CF Linux"}}, // a cycle
	}}
	h := &engHost{templates: []uuid.UUID{a}}
	cfg.hosts = []*engHost{h}
	cfg.addLinked()
	if len(h.templates) != 3 || h.templates[0] != a || h.templates[1] != b || h.templates[2] != c {
		t.Fatalf("%v", h.templates)
	}
	if !applies(h, &c, nil) {
		t.Fatal("linked template does not apply")
	}
	in := TemplateInput{Name: "x", Linked: []string{" y ", "y", ""}}
	if err := in.normalize(); err != nil || len(in.Linked) != 1 || in.Linked[0] != "y" {
		t.Fatalf("%v %v", in.Linked, err)
	}
	if err := (&TemplateInput{Name: "x", Linked: []string{"x"}}).normalize(); err == nil {
		t.Fatal("self link accepted")
	}
}
