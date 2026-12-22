package httpapi

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/Jonasz1996/clusterforge/internal/templates"
)

// TestRolloutChecksBetweenNodes (storing 22/12): na een nieuwe sleutel bleef
// één node met de oude draaien. Alle services stonden op active en de taak
// eindigde groen. Nu loopt na de laatste node een controle op elke node, en
// loopt de controle van de configuratie bij elk toepassen mee.
func TestRolloutChecksBetweenNodes(t *testing.T) {
	e, c := adminClient(t)
	base, ok := e.deploy.Templates.Latest("keepalived-nginx")
	if !ok {
		t.Fatal("geen template keepalived-nginx")
	}
	reg, err := templates.Load(fstest.MapFS{})
	if err != nil {
		t.Fatal(err)
	}
	tpl := *base
	tpl.Roles = slices.Clone(base.Roles)
	tpl.Roles[0].Steps = append(slices.Clone(base.Roles[0].Steps),
		map[string]any{"command": map[string]any{"title": "configuratie", "run": "cf-test actueel", "unless": "cf-test actueel --check"}, "verifies": []any{"nginx"}},
		map[string]any{"command": map[string]any{"title": "rondgang", "run": "cf-test rondgang", "unless": "cf-test rondgang --snel"}, "after_all": true})
	reg.Add(&tpl)
	e.deploy.Templates = reg

	fl, clusterID, _ := deployWeb(t, e, c)
	web01, web02 := fl.host("web-01"), fl.host("web-02")
	var broken atomic.Bool
	for _, h := range []string{"web-01", "web-02"} {
		fl.host(h).Shell = func(script string) (bool, []byte, error) {
			if h == "web-01" && broken.Load() && strings.HasPrefix(script, "cf-test rondgang") {
				return true, []byte("lezen op web-02 mislukt: status 401 wrong jwt\n"), errors.New("exit status 1")
			}
			return false, nil, nil
		}
	}
	if _, err := e.pool.Exec(context.Background(), "UPDATE users SET totp_enabled_at = now() WHERE username = 'admin'"); err != nil {
		t.Fatal(err)
	}
	_, export, commit := gitLinked(t, e, c, clusterID)
	apply := func(name string) job {
		t.Helper()
		id := commit(strings.Replace(export, "name: Web\n", "name: "+name+"\n", 1))
		var dec gitDecision
		if s := c.do("POST", "/api/v1/gitops/changes/"+id+"/approve", map[string]any{"confirm": "web"}, &dec); s != 202 || dec.Job == nil {
			t.Fatalf("goedkeuren: %d %+v", s, dec)
		}
		return waitJob(t, c, dec.Job.ID)
	}
	n01, n02 := len(web01.Calls()), len(web02.Calls())
	j := apply("Website")
	if j.Status != "succeeded" || len(j.Steps) != 3 || j.Steps[2].Name != "Controle tussen de nodes" {
		t.Fatalf("taak: %+v", j)
	}
	for host, calls := range map[string][]string{"web-01": web01.Calls()[n01:], "web-02": web02.Calls()[n02:]} {
		check, tour := slices.Index(calls, "sh -c cf-test actueel --check"), slices.Index(calls, "sh -c cf-test rondgang --snel")
		if check < 0 || tour < check {
			t.Errorf("%s voerde uit: %v", host, calls)
		}
	}

	broken.Store(true)
	j = apply("Kapot")
	if j.Status != "failed" || !strings.Contains(j.Error, "web-01") || !strings.Contains(j.Error, "rondgang") {
		t.Fatalf("de taak eindigt groen terwijl de nodes elkaar weigeren: %+v", j)
	}
	var applied int
	if err := e.pool.QueryRow(context.Background(), "SELECT applied_revision FROM clusters WHERE id = $1", clusterID).Scan(&applied); err != nil || applied != 2 {
		t.Fatalf("toegepaste revisie na een mislukte controle: %d %v", applied, err)
	}
}
