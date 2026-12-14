package httpapi

import (
	"net/http"
	"slices"
	"testing"
)

// TestComponentPatroniSingle (wens 14/12): PostgreSQL met Patroni op één
// node mag in lab en test, met een waarschuwing; in productie niet.
func TestComponentPatroniSingle(t *testing.T) {
	l := newPatroniHosts(t)
	base := "/api/v1/clusters/" + l.nc.ID + "/components"
	in := map[string]any{"engine": "postgresql", "nodes": []string{l.ids["nc1"]}, "vip_address": "10.0.20.190"}
	codes := func(p componentPlanView) []string {
		var out []string
		for _, f := range p.Findings {
			out = append(out, f.Level+":"+f.Code)
		}
		return out
	}

	if s := l.c.do("PATCH", "/api/v1/clusters/"+l.nc.ID, map[string]any{"environment": "prod"}, nil); s != http.StatusOK {
		t.Fatalf("prod: %d", s)
	}
	var p componentPlanView
	if s := l.c.do("POST", base+"/plan", in, &p); s != http.StatusOK || !p.Blocked || !slices.Contains(codes(p), "blocked:too_few") {
		t.Fatalf("prod met één node: %d %v", s, codes(p))
	}
	if s := l.c.do("PATCH", "/api/v1/clusters/"+l.nc.ID, map[string]any{"environment": "lab"}, nil); s != http.StatusOK {
		t.Fatalf("lab: %d", s)
	}
	if s := l.c.do("POST", base+"/plan", in, &p); s != http.StatusOK || p.Blocked || !slices.Contains(codes(p), "warning:single") {
		t.Fatalf("lab met één node: %d %v %+v", s, codes(p), p)
	}
	in["hash"] = p.Hash
	var j job
	if s := l.c.do("POST", base, in, &j); s != http.StatusAccepted {
		t.Fatalf("toevoegen: %d", s)
	}
	if j = waitJobLong(t, l.c, j.ID); j.Status != "succeeded" {
		t.Fatalf("uitrol: %s %s", j.Status, j.Error)
	}
	var comps list[componentView]
	eventually(t, "database klaar", func() bool {
		l.c.do("GET", base, nil, &comps)
		return len(comps.Items) == 1 && comps.Items[0].State == "ready"
	})
}
