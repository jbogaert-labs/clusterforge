package monitor

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func seenScript(x Script) ScriptApproval {
	return ScriptApproval{SHA256: x.SHA256, Interpreter: x.Interpreter, Privileged: &x.Privileged}
}

// TestScripts: a script runs only once approved, a change takes the
// approval away, and the agent gets the approved content with its hash.
func TestScripts(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}

	for _, bad := range []ScriptInput{
		{Name: "bad name", Interpreter: "sh", Content: "echo"},
		{Name: "x", Interpreter: "perl", Content: "print 1"},
		{Name: "x", Interpreter: "sh", Content: "  "},
		{Name: "x", Interpreter: "sh", Content: "echo", Timeout: 61},
	} {
		if _, err := s.SaveScript(ctx, admin, nil, bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	sc, err := s.SaveScript(ctx, admin, nil, ScriptInput{Name: "disk", Interpreter: "sh", Content: "df -P \"$1\"\r\n"})
	if err != nil {
		t.Fatal(err)
	}
	if sc.Approved || sc.Timeout != 10 || sc.Content != "df -P \"$1\"\n" || sc.SHA256 != scriptHash(sc.Content) {
		t.Fatalf("new script: %+v", sc)
	}
	if _, err := s.scriptQuery(ctx, `cf.script[disk,/]`); err == nil || !strings.Contains(err.Error(), "niet goedgekeurd") {
		t.Fatalf("unapproved: %v", err)
	}
	if _, err := s.ApproveScript(ctx, admin, sc.ID, ScriptApproval{SHA256: sc.SHA256}); err == nil {
		t.Fatal("approved without interpreter and privilege")
	}
	yes := true
	for what, seen := range map[string]ScriptApproval{
		"hash":        {SHA256: "0000", Interpreter: "sh", Privileged: &sc.Privileged},
		"interpreter": {SHA256: sc.SHA256, Interpreter: "bash", Privileged: &sc.Privileged},
		"privilege":   {SHA256: sc.SHA256, Interpreter: "sh", Privileged: &yes},
	} {
		x, err := s.ApproveScript(ctx, admin, sc.ID, seen)
		if !errors.As(err, new(*StaleError)) || x.Approved {
			t.Fatalf("approved with another %s: %v", what, err)
		}
	}
	if x, _ := s.script(ctx, sc.ID); x.Approved {
		t.Fatal("approved after all")
	}
	if sc, err = s.ApproveScript(ctx, admin, sc.ID, seenScript(sc)); err != nil || !sc.Approved || sc.ApprovedBy != admin.ID {
		t.Fatalf("approve: %+v %v", sc, err)
	}
	q, err := s.scriptQuery(ctx, `cf.script[disk,"/var lib",x]`)
	if err != nil || q.Script == nil || q.Script.SHA256 != sc.SHA256 || len(q.Script.Args) != 2 || q.Script.Args[0] != "/var lib" {
		t.Fatalf("query: %+v %v", q.Script, err)
	}
	if _, err := s.scriptQuery(ctx, `cf.script[nope]`); err == nil || !strings.Contains(err.Error(), "bestaat niet") {
		t.Fatalf("unknown: %v", err)
	}
	// Only the description changes: still approved.
	in := ScriptInput{Name: "disk", Description: "Disk use", Interpreter: "sh", Content: sc.Content}
	if sc, err = s.SaveScript(ctx, admin, &sc.ID, in); err != nil || !sc.Approved {
		t.Fatalf("description change: %+v %v", sc, err)
	}
	in.Privileged = true
	if sc, err = s.SaveScript(ctx, admin, &sc.ID, in); err != nil || sc.Approved {
		t.Fatalf("privilege change kept approval: %+v %v", sc, err)
	}
	if _, err := s.SaveScript(ctx, admin, nil, ScriptInput{Name: "disk", Interpreter: "sh", Content: "x"}); err == nil {
		t.Fatal("duplicate name")
	}

	// The engine sends the script to the agent, one request per script.
	sc, _ = s.ApproveScript(ctx, admin, sc.ID, seenScript(sc))
	var got []protocol.ItemsRequest
	s.SetAgentItems(func(_ context.Context, _ uuid.UUID, req protocol.ItemsRequest) (protocol.ItemsResponse, error) {
		got = append(got, req)
		return protocol.ItemsResponse{Results: []protocol.ItemValue{{Key: req.Items[0].Key, Value: "42"}}}, nil
	})
	var node uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role) VALUES ('n1', 'web') RETURNING id`).Scan(&node); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncNodes(ctx); err != nil {
		t.Fatal(err)
	}
	var hostID uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM mon_hosts WHERE node_id = $1`, node).Scan(&hostID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE mon_hosts SET mode = 'cf' WHERE id = $1`, hostID); err != nil {
		t.Fatal(err)
	}
	tpl, err := s.CreateTemplate(ctx, admin, TemplateInput{Name: "Scripts"})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"cf.script[disk,/]", "cf.script[nope]"} {
		if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: k, Type: "agent", ValueType: "text"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &hostID}); err != nil {
		t.Fatal(err)
	}
	cfg, err := s.loadConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s.collectAgent(ctx, cfg, s.eng.started)
	if len(got) != 1 || len(got[0].Items) != 1 || got[0].Items[0].Script == nil || got[0].Items[0].Script.Name != "disk" {
		t.Fatalf("requests: %+v", got)
	}
	vals, err := s.LatestValues(ctx, hostID)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]ItemValue{}
	for _, v := range vals {
		found[v.Key] = v
	}
	if found["cf.script[disk,/]"].Value != "42" || !strings.Contains(found["cf.script[nope]"].Error, "bestaat niet") {
		t.Fatalf("values: %+v", found)
	}

	if run, err := s.TestScript(ctx, sc.ID, hostID, []string{"a b"}); err != nil || run.Value != "42" || got[len(got)-1].Items[0].Key != `cf.script[disk,"a b"]` {
		t.Fatalf("test run: %+v %v %+v", run, err, got[len(got)-1])
	}
	if err := s.DeleteScript(ctx, admin, sc.ID); err != nil {
		t.Fatal(err)
	}
	if scriptAgentError("item wordt niet ondersteund") == "item wordt niet ondersteund" {
		t.Error("old agent not explained")
	}
}
