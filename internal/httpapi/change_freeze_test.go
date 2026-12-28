package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/freeze"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

type freezeView struct {
	ID       string     `json:"id"`
	StartsAt time.Time  `json:"starts_at"`
	EndsAt   time.Time  `json:"ends_at"`
	Reason   string     `json:"reason"`
	Allow    []string   `json:"allow"`
	State    string     `json:"state"`
	EndedAt  *time.Time `json:"ended_at"`
	Held     []struct {
		What   string `json:"what"`
		Label  string `json:"label"`
		Target string `json:"target"`
	} `json:"held"`
}

func (f freezeView) held() string {
	var out []string
	for _, h := range f.Held {
		out = append(out, h.What+"="+h.Target)
	}
	return strings.Join(out, " ")
}

type freezeOverview struct {
	Active  *freezeView  `json:"active"`
	Planned []freezeView `json:"planned"`
	Past    []freezeView `json:"past"`
	Kinds   []struct {
		What    string `json:"what"`
		Label   string `json:"label"`
		Allowed bool   `json:"allowed"`
	} `json:"kinds"`
	MaxDays int `json:"max_days"`
}

// freezeOn turns the plugin on and starts a freeze of two days.
func freezeOn(t *testing.T, c *client, body map[string]any) freezeView {
	t.Helper()
	if s := c.do("PUT", "/api/v1/plugins/"+freeze.Plugin, map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("plugin on: %d", s)
	}
	if body == nil {
		body = map[string]any{}
	}
	if _, ok := body["ends_at"]; !ok {
		body["ends_at"] = time.Now().Add(48 * time.Hour)
	}
	var f freezeView
	if s := c.do("POST", "/api/v1/change-freeze", body, &f); s != http.StatusCreated || f.State != freeze.StateActive {
		t.Fatalf("start a freeze: %d %+v", s, f)
	}
	return f
}

func freezeNow(t *testing.T, c *client) freezeOverview {
	t.Helper()
	var ov freezeOverview
	if s := c.do("GET", "/api/v1/change-freeze", nil, &ov); s != http.StatusOK {
		t.Fatalf("overview: %d", s)
	}
	return ov
}

func TestChangeFreezeAPI(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()

	// Off by default: the API is not there, and nothing is held.
	var off aiErr
	if s := c.do("GET", "/api/v1/change-freeze", nil, &off); s != http.StatusNotFound || off.Error != "plugin_off" {
		t.Fatalf("plugin off: %d %+v", s, off)
	}
	if s := c.do("POST", "/api/v1/change-freeze", map[string]any{"ends_at": time.Now().Add(time.Hour)}, &off); s != http.StatusNotFound || off.Error != "plugin_off" {
		t.Fatalf("plan with the plugin off: %d %+v", s, off)
	}
	if s := c.do("PUT", "/api/v1/plugins/"+freeze.Plugin, map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("plugin on: %d", s)
	}

	ov := freezeNow(t, c)
	if ov.Active != nil || len(ov.Planned) != 0 || len(ov.Past) != 0 || ov.MaxDays != freeze.MaxDays || len(ov.Kinds) != len(freeze.Kinds) {
		t.Fatalf("empty overview: %+v", ov)
	}
	var allowed []string
	for _, k := range ov.Kinds {
		if k.Label == "" {
			t.Fatalf("kind without a label: %+v", k)
		}
		if k.Allowed {
			allowed = append(allowed, k.What)
		}
	}
	if !slices.Equal(allowed, []string{freeze.KEVUpdates}) {
		t.Fatalf("allowed by default: %v", allowed)
	}

	// A viewer sees the freeze but does not plan or end one.
	e.createUser("piet", "een-lang-wachtwoord", store.UserRoleViewer)
	piet := e.client()
	if s, _, _ := piet.login("piet", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("piet login: %d", s)
	}
	if s := piet.do("GET", "/api/v1/change-freeze", nil, nil); s != http.StatusOK {
		t.Fatalf("viewer reads: %d", s)
	}
	if s := piet.do("POST", "/api/v1/change-freeze", map[string]any{"ends_at": time.Now().Add(time.Hour)}, nil); s != http.StatusForbidden {
		t.Fatalf("viewer plans: %d", s)
	}

	// What the form refuses.
	all := make([]string, 0, len(freeze.Kinds))
	for _, k := range freeze.Kinds {
		all = append(all, k.What)
	}
	for what, body := range map[string]map[string]any{
		"no end":           {},
		"end in the past":  {"ends_at": time.Now().Add(-time.Hour)},
		"end before start": {"starts_at": time.Now().Add(48 * time.Hour), "ends_at": time.Now().Add(24 * time.Hour)},
		"too long":         {"ends_at": time.Now().Add((freeze.MaxDays + 1) * 24 * time.Hour)},
		"long reason":      {"ends_at": time.Now().Add(time.Hour), "reason": strings.Repeat("x", freeze.MaxReason+1)},
		"unknown kind":     {"ends_at": time.Now().Add(time.Hour), "allow": []string{"alles"}},
		"everything goes":  {"ends_at": time.Now().Add(time.Hour), "allow": all},
	} {
		var er apiErr
		if s := c.do("POST", "/api/v1/change-freeze", body, &er); s != http.StatusBadRequest || er.Code != "invalid" || er.Message == "" {
			t.Fatalf("%s: %d %+v", what, s, er)
		}
	}
	if ov := freezeNow(t, c); ov.Active != nil || len(ov.Planned) != 0 {
		t.Fatalf("a refused freeze was saved: %+v", ov)
	}

	// One that starts now and one for later.
	var now, later freezeView
	if s := c.do("POST", "/api/v1/change-freeze", map[string]any{"ends_at": time.Now().Add(48 * time.Hour), "reason": "  op vakantie "}, &now); s != http.StatusCreated ||
		now.State != freeze.StateActive || now.Reason != "op vakantie" || !slices.Equal(now.Allow, []string{freeze.KEVUpdates}) || len(now.Held) != 0 {
		t.Fatalf("start now: %d %+v", s, now)
	}
	if s := c.do("POST", "/api/v1/change-freeze", map[string]any{
		"starts_at": time.Now().Add(72 * time.Hour), "ends_at": time.Now().Add(96 * time.Hour), "allow": []string{},
	}, &later); s != http.StatusCreated || later.State != freeze.StatePlanned || later.Allow == nil || len(later.Allow) != 0 {
		t.Fatalf("plan for later: %d %+v", s, later)
	}
	ov = freezeNow(t, c)
	if ov.Active == nil || ov.Active.ID != now.ID || len(ov.Planned) != 1 || ov.Planned[0].ID != later.ID || len(ov.Past) != 0 {
		t.Fatalf("with two: %+v", ov)
	}

	// Ending is for an admin, works once, and a planned one is withdrawn.
	if s := piet.do("POST", "/api/v1/change-freeze/"+now.ID+"/end", nil, nil); s != http.StatusForbidden {
		t.Fatalf("viewer ends: %d", s)
	}
	var er apiErr
	if s := c.do("POST", "/api/v1/change-freeze/00000000-0000-4000-8000-000000000000/end", nil, &er); s != http.StatusNotFound || er.Code != "not_found" {
		t.Fatalf("unknown freeze: %d %+v", s, er)
	}
	var ended freezeView
	if s := c.do("POST", "/api/v1/change-freeze/"+now.ID+"/end", nil, &ended); s != http.StatusOK || ended.State != freeze.StateEnded || ended.EndedAt == nil {
		t.Fatalf("end: %d %+v", s, ended)
	}
	if s := c.do("POST", "/api/v1/change-freeze/"+now.ID+"/end", nil, &er); s != http.StatusConflict || er.Code != "conflict" {
		t.Fatalf("end twice: %d %+v", s, er)
	}
	if s := c.do("POST", "/api/v1/change-freeze/"+later.ID+"/end", nil, &ended); s != http.StatusOK || ended.State != freeze.StateWithdrawn {
		t.Fatalf("withdraw: %d %+v", s, ended)
	}
	ov = freezeNow(t, c)
	if ov.Active != nil || len(ov.Planned) != 0 || len(ov.Past) != 2 {
		t.Fatalf("after ending both: %+v", ov)
	}

	// Every step is in the log, by the admin.
	rows, err := e.pool.Query(ctx, `SELECT action, actor_type::text FROM events WHERE action LIKE 'change_freeze.%' ORDER BY action`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var action, actor string
		if err := rows.Scan(&action, &actor); err != nil {
			t.Fatal(err)
		}
		got = append(got, action+" by "+actor)
	}
	want := []string{"change_freeze.ended by user", "change_freeze.planned by user", "change_freeze.planned by user", "change_freeze.withdrawn by user"}
	if !slices.Equal(got, want) {
		t.Fatalf("log: %v", got)
	}

	// Each line of the log has a sentence, in Dutch and in English.
	for lang, word := range map[string]string{"nl": "ijzigingsstop", "en": "hange freeze"} {
		var audit struct {
			Items []struct {
				Action  string `json:"action"`
				Summary string `json:"summary"`
			} `json:"items"`
		}
		if s := c.do("GET", "/api/v1/audit?limit=50&lang="+lang, nil, &audit); s != http.StatusOK {
			t.Fatalf("audit: %d", s)
		}
		var sentences int
		for _, it := range audit.Items {
			if strings.HasPrefix(it.Action, "change_freeze.") {
				sentences++
				if !strings.Contains(it.Summary, word) {
					t.Fatalf("sentence of %s in %s: %q", it.Action, lang, it.Summary)
				}
			}
		}
		if sentences != len(want) {
			t.Fatalf("sentences in the log (%s): %d of %d", lang, sentences, len(want))
		}
	}

	// The kinds read in English for an English screen.
	var en freezeOverview
	if s := c.do("GET", "/api/v1/change-freeze?lang=en", nil, &en); s != http.StatusOK || len(en.Kinds) != len(ov.Kinds) {
		t.Fatalf("English overview: %d %+v", s, en)
	}
	for i, k := range en.Kinds {
		if k.Label == freeze.Kinds[i].Label {
			t.Fatalf("kind %s has no English label: %q", k.What, k.Label)
		}
	}
}

// TestChangeFreezeHoldsUpdates: the automatic update round of a cluster waits
// during a freeze and starts when the freeze ends inside the window. The
// button still works in between.
func TestChangeFreezeHoldsUpdates(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	var lab cluster
	c.do("POST", "/api/v1/clusters", map[string]any{"slug": "web", "name": "Web", "type": "keepalived", "environment": "lab"}, &lab)
	var web01 node
	c.do("POST", "/api/v1/nodes", map[string]any{"hostname": "web01", "cluster_id": lab.ID}, &web01)
	n := startRunNode(t, e, c, web01.ID, strings.Repeat("3", 32), "192.0.2.51")

	now := time.Now()
	window := fmt.Sprintf("dagelijks %s-%s", now.Add(-time.Hour).Format("15:04"), now.Add(time.Hour).Format("15:04"))
	pol := map[string]any{"enabled": true, "apt": true, "apt_full": true, "docker": false, "apt_autoremove": false, "docker_prune": false, "reboot": false, "window": window}
	if s := c.do("PUT", "/api/v1/updates/policies/environments/lab", pol, nil); s != http.StatusOK {
		t.Fatalf("policy: %d", s)
	}
	eventually(t, "web01 connected", func() bool {
		var ov struct {
			Nodes []struct {
				Smart  bool `json:"smart"`
				Online bool `json:"online"`
			} `json:"nodes"`
		}
		c.do("GET", "/api/v1/updates", nil, &ov)
		return len(ov.Nodes) == 1 && ov.Nodes[0].Smart && ov.Nodes[0].Online
	})
	lastJob := func() *string {
		t.Helper()
		var pv struct {
			Clusters []struct {
				Name      string  `json:"name"`
				LastJobID *string `json:"last_job_id"`
				LastNote  string  `json:"last_note"`
			} `json:"clusters"`
		}
		c.do("GET", "/api/v1/updates/policies", nil, &pv)
		for _, cl := range pv.Clusters {
			if cl.Name == "Web" {
				if cl.LastNote != "" {
					t.Fatalf("the round wrote a note: %q", cl.LastNote)
				}
				return cl.LastJobID
			}
		}
		t.Fatal("cluster Web is not in the policies")
		return nil
	}

	f := freezeOn(t, c, map[string]any{"reason": "vakantie"})
	for range 2 {
		if err := e.upd.AutoTick(ctx, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if id := lastJob(); id != nil || n.got("apt-get full-upgrade") != 0 {
		t.Fatalf("the round started during a freeze: %v, calls %v", id, n.calls)
	}
	// One line for the cluster, however often the round looked.
	if ov := freezeNow(t, c); ov.Active == nil || ov.Active.held() != freeze.Updates+"=Web" || ov.Active.Held[0].Label == "" {
		t.Fatalf("held: %+v", ov.Active)
	}

	// By hand it still goes.
	var started struct {
		Jobs []job `json:"jobs"`
	}
	if s := c.do("POST", "/api/v1/updates", map[string]any{"cluster_id": lab.ID, "apt": map[string]any{"full": true}}, &started); s != http.StatusAccepted || len(started.Jobs) != 1 {
		t.Fatalf("by hand during a freeze: %d %+v", s, started)
	}
	if j := waitJob(t, c, started.Jobs[0].ID); j.Status != "succeeded" || n.got("apt-get full-upgrade") != 1 {
		t.Fatalf("by hand: %+v, calls %v", j, n.calls)
	}

	// The freeze ends inside the window: the round starts after all.
	var ended freezeView
	if s := c.do("POST", "/api/v1/change-freeze/"+f.ID+"/end", nil, &ended); s != http.StatusOK || ended.held() != freeze.Updates+"=Web" {
		t.Fatalf("end: %d %+v", s, ended)
	}
	if err := e.upd.AutoTick(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	id := lastJob()
	if id == nil {
		t.Fatal("no round after the freeze")
	}
	if j := waitJob(t, c, *id); j.Status != "succeeded" || !strings.HasPrefix(j.Title, "Automatisch: ") || n.got("apt-get full-upgrade") != 2 {
		t.Fatalf("round after the freeze: %+v, calls %v", j, n.calls)
	}
	var count int
	if err := e.pool.QueryRow(ctx, `SELECT (payload->>'held')::int FROM events WHERE action = 'change_freeze.ended'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("held in the log: %d %v", count, err)
	}
}

// TestChangeFreezeHoldsAgentUpgrades: agents do not update themselves during
// a freeze; the button does.
func TestChangeFreezeHoldsAgentUpgrades(t *testing.T) {
	e, c := adminClient(t)
	offerAgent(t, e, "nieuwe agent")
	var lab cluster
	c.do("POST", "/api/v1/clusters", map[string]any{"slug": "web", "name": "Web", "type": "keepalived", "environment": "lab"}, &lab)
	var web01, web02 node
	c.do("POST", "/api/v1/nodes", map[string]any{"hostname": "web01", "cluster_id": lab.ID}, &web01)
	c.do("POST", "/api/v1/nodes", map[string]any{"hostname": "web02", "cluster_id": lab.ID}, &web02)
	startUpgradeNode(t, e, c, web01.ID, strings.Repeat("1", 32))
	startUpgradeNode(t, e, c, web02.ID, strings.Repeat("2", 32))
	var v upgradeView
	eventually(t, "two outdated agents", func() bool {
		c.do("GET", "/api/v1/agent-upgrades", nil, &v)
		return v.states() == "web01=outdated* web02=outdated*"
	})
	jobCount := func() int {
		t.Helper()
		var jobs struct {
			Items []job `json:"items"`
		}
		c.do("GET", "/api/v1/jobs?limit=20", nil, &jobs)
		return len(jobs.Items)
	}

	f := freezeOn(t, c, nil)
	if err := e.upg.AutoRun(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := jobCount(); n != 0 {
		t.Fatalf("agents updated themselves during a freeze: %d tasks", n)
	}
	if ov := freezeNow(t, c); ov.Active == nil || ov.Active.held() != freeze.Agents+"=" {
		t.Fatalf("held: %+v", ov.Active)
	}
	var started struct {
		Jobs []job `json:"jobs"`
	}
	if s := c.do("POST", "/api/v1/agent-upgrades", map[string]any{"node_ids": []string{web01.ID}}, &started); s != http.StatusAccepted {
		t.Fatalf("by hand during a freeze: %d", s)
	}
	if j := waitJob(t, c, started.Jobs[0].ID); j.Status != "succeeded" {
		t.Fatalf("by hand: %+v", j)
	}
	eventually(t, "web01 current", func() bool {
		c.do("GET", "/api/v1/agent-upgrades", nil, &v)
		return v.states() == "web01=current web02=outdated*"
	})

	if s := c.do("POST", "/api/v1/change-freeze/"+f.ID+"/end", nil, nil); s != http.StatusOK {
		t.Fatalf("end: %d", s)
	}
	if err := e.upg.AutoRun(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := jobCount(); n != 2 {
		t.Fatalf("after the freeze: %d tasks", n)
	}
}

// TestChangeFreezeSkipsFailoverTest: a planned failover test that comes up
// during a freeze is skipped with the freeze as its reason, and moves to its
// next window.
func TestChangeFreezeSkipsFailoverTest(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	var cl cluster
	if s := c.do("POST", "/api/v1/clusters", map[string]any{"slug": "lb", "name": "LB", "type": "keepalived", "environment": "lab"}, &cl); s != http.StatusCreated {
		t.Fatalf("cluster: %d", s)
	}
	var vip struct {
		ID string `json:"id"`
	}
	c.do("POST", "/api/v1/clusters/"+cl.ID+"/vips", map[string]any{"address": failoverVIP}, &vip)
	var ft plannedTest
	if s := c.do("POST", "/api/v1/clusters/"+cl.ID+"/failover-tests", map[string]any{
		"name": "keepalived", "vip_id": vip.ID, "scenario": "keepalived_stop", "max_takeover_seconds": 2,
		"expect_failback": true, "probe": map[string]any{"http": map[string]any{"path": "/", "expect": 200}}, "scheduled": true,
	}, &ft); s != http.StatusCreated || ft.NextRunAt == nil {
		t.Fatalf("planned test: %d %+v", s, ft)
	}
	// A freeze that covers the window of the test.
	first := *ft.NextRunAt
	freezeOn(t, c, map[string]any{"ends_at": first.Add(24 * time.Hour)})
	e.frz.Now = func() time.Time { return first }
	t.Cleanup(func() { e.frz.Now = time.Now })
	if err := e.fo.RunScheduled(ctx, first); err != nil {
		t.Fatal(err)
	}
	var list struct {
		Items []plannedRun `json:"items"`
	}
	if s := c.do("GET", "/api/v1/test-runs?cluster_id="+cl.ID+"&kind=failover.test", nil, &list); s != http.StatusOK || len(list.Items) != 1 {
		t.Fatalf("runs: %d %+v", s, list.Items)
	}
	run := list.Items[0]
	if run.Result == nil || *run.Result != "skipped" || run.JobID != nil || !strings.HasPrefix(run.Summary, "Overgeslagen: wijzigingsstop tot ") {
		t.Fatalf("skipped run: %+v", run)
	}
	var after plannedTest
	c.do("GET", "/api/v1/failover-tests/"+ft.ID, nil, &after)
	if !after.Scheduled || after.NextRunAt == nil || !after.NextRunAt.After(first) {
		t.Fatalf("next window: %+v (was %s)", after, first)
	}
	if ov := freezeNow(t, c); ov.Active == nil || ov.Active.held() != freeze.FailoverTest+"=keepalived" {
		t.Fatalf("held: %+v", ov.Active)
	}
}
