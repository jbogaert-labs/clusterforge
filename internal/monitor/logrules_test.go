package monitor

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func TestLogRules(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, nil, nil)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}

	rules, err := s.LogRules(ctx)
	if err != nil || len(rules) != 1 || rules[0].Kind != "journal" || len(rules[0].Levels) != 2 {
		t.Fatalf("default rule: %+v %v", rules, err)
	}
	for _, bad := range []LogRuleInput{
		{Name: "", Kind: "journal"},
		{Name: "x", Kind: "file", Source: "/etc/shadow"},
		{Name: "x", Kind: "journal", Levels: []string{"loud"}},
		{Name: "x", Kind: "pipe"},
	} {
		if _, err := s.SaveLogRule(ctx, admin, nil, bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if _, err := s.SaveLogRule(ctx, admin, nil, LogRuleInput{Name: rules[0].Name, Kind: "journal"}); err != ErrConflict {
		t.Fatalf("duplicate name: %v", err)
	}

	// Two nodes with an agent; web-01 is a web node, db-01 has an old agent.
	node := func(host, role string, proto int) uuid.UUID {
		var id uuid.UUID
		if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role) VALUES ($1, $2) RETURNING id`, host, role).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO agents (id, node_id, nkey_public, protocol_version) VALUES (gen_random_uuid(), $1, $2, $3)`, id, "U"+host, proto); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO node_status (node_id, heartbeat_at) VALUES ($1, now())`, id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	web, db := node("web-01", "nginx", 70), node("db-01", "postgres", 20)
	nginx, err := s.SaveLogRule(ctx, admin, nil, LogRuleInput{Name: "Nginx errors", Kind: "file", Source: "/var/log/nginx/error.log", Role: "nginx"})
	if err != nil || nginx.Nodes != 1 {
		t.Fatalf("nginx rule: %+v %v", nginx, err)
	}

	// The agents: every read returns two lines, one old.
	now := time.Now().UTC()
	var reads sync.Map
	s.SetLogReader(func(_ context.Context, n uuid.UUID, src protocol.LogSource, f protocol.LogFilter) ([]protocol.LogEntry, error) {
		reads.Store(n.String()+src.Name, f)
		return []protocol.LogEntry{
			{TS: f.Since.Add(-time.Second), Msg: "old"},
			{TS: now.Add(-time.Minute), Level: "error", Proc: "nginx", Msg: "upstream down " + src.Name},
			{Msg: "no time"},
		}, nil
	})
	// No proxy yet: nothing is stored and the cursor does not move.
	res, err := s.CollectLogs(ctx, now)
	if err != nil || res.Errors != 2 || res.Lines != 0 {
		t.Fatalf("without proxy: %+v %v", res, err)
	}
	if _, ok := reads.Load(db.String()); ok {
		t.Fatal("read from a node with an old agent")
	}

	ns, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: -1, NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	go ns.Start()
	defer ns.Shutdown()
	if !ns.ReadyForConnections(5 * time.Second) {
		t.Fatal("nats")
	}
	nc, err := nats.Connect(ns.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	s.SetConn(nc)
	var mu sync.Mutex
	var stored []map[string]string
	ingest := func(m *nats.Msg) {
		var in LogIngest
		_ = json.Unmarshal(m.Data, &in)
		mu.Lock()
		stored = append(stored, in.Entries...)
		mu.Unlock()
		data, _ := json.Marshal(LogIngestResult{Written: len(in.Entries), Proxy: "p1"})
		_ = m.Respond(data)
	}
	// The server picks an alive proxy and uses its own subject; the queue
	// is only for proxies on the shared token.
	if _, err := nc.Subscribe(SubjectProxyIngest("p1"), ingest); err != nil {
		t.Fatal(err)
	}
	if _, err := nc.QueueSubscribe(SubjectLogsIngest, QueueGroup, ingest); err != nil {
		t.Fatal(err)
	}
	var lastQuery string
	if _, err := nc.Subscribe(SubjectLogs("p1"), func(m *nats.Msg) {
		var q LogQuery
		_ = json.Unmarshal(m.Data, &q)
		mu.Lock()
		lastQuery = q.Query
		rows := []map[string]string{}
		for _, e := range stored {
			if strings.Contains(q.Query, "stats count()") {
				rows = []map[string]string{{"hits": "2"}}
				break
			}
			rows = append(rows, e)
		}
		mu.Unlock()
		data, _ := json.Marshal(LogResult{Proxy: "p1", Rows: rows})
		_ = m.Respond(data)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.hello(ctx, Hello{Name: "p1"}); err != nil {
		t.Fatal(err)
	}
	res, err = s.CollectLogs(ctx, now)
	if err != nil || res.Errors != 0 || res.Lines != 2 || res.Nodes != 2 {
		t.Fatalf("collect: %+v %v", res, err)
	}
	mu.Lock()
	var nginxLine map[string]string
	for _, e := range stored {
		if e["rule"] == "Nginx errors" {
			nginxLine = e
		}
	}
	mu.Unlock()
	if nginxLine == nil || nginxLine["host"] != "web-01" || nginxLine["node_id"] != web.String() || nginxLine["role"] != "nginx" ||
		nginxLine["level"] != "error" || nginxLine["kind"] != "node" || nginxLine["app"] != "nginx" {
		t.Fatalf("line: %v", nginxLine)
	}
	// The cursor moved: the next read starts at the newest line.
	if _, err := s.CollectLogs(ctx, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	f, _ := reads.Load(web.String() + "/var/log/nginx/error.log")
	if since := f.(protocol.LogFilter).Since; !since.Equal(now.Add(-time.Minute).Truncate(time.Microsecond)) {
		t.Errorf("cursor: since %v", since)
	}
	rules, _ = s.LogRules(ctx)
	for _, r := range rules {
		if r.Name == "Nginx errors" && (r.Lines != 1 || r.Last == nil) {
			t.Errorf("rule state: %+v", r)
		}
	}

	// Search and the logs around a problem.
	out, err := s.SearchLogs(ctx, LogSearch{Query: `"upstream down"`, NodeID: &web, Level: "error"})
	if err != nil || len(out.Lines) == 0 || !strings.Contains(out.Query, `node_id:="`+web.String()+`"`) || !strings.Contains(lastQuery, `("upstream down")`) {
		t.Fatalf("search: %+v %v (%s)", out, err, lastQuery)
	}
	if _, err := s.SearchLogs(ctx, LogSearch{Query: "* | delete"}); err == nil {
		t.Error("pipe accepted")
	}
	var hostID, probID uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO mon_hosts (kind, node_id, name) VALUES ('node', $1, 'web-01') RETURNING id`, web).Scan(&hostID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO mon_problems (host_id, name, severity) VALUES ($1, 'x', 3) RETURNING id`, hostID).Scan(&probID); err != nil {
		t.Fatal(err)
	}
	pl, err := s.ProblemLogs(ctx, probID)
	if err != nil || pl.To.Sub(pl.From) != 15*time.Minute || !strings.Contains(pl.Query, web.String()) {
		t.Fatalf("problem logs: %+v %v", pl, err)
	}
	if _, err := s.ProblemLogs(ctx, uuid.New()); err != ErrNotFound {
		t.Fatalf("unknown problem: %v", err)
	}

	// The log items.
	r := s.newBuiltinRun(ctx, now)
	if v, err := logCount(r, &engHost{nodeID: &web}, []string{"level:=error"}); err != nil || v != "2" {
		t.Errorf("log.count = %q %v", v, err)
	}
	if !strings.Contains(lastQuery, "(level:=error)") {
		t.Errorf("item query: %s", lastQuery)
	}
	if v, err := logLast(r, &engHost{nodeID: &web}, []string{"", "600"}); err != nil || !strings.HasPrefix(v, "web-01: ") {
		t.Errorf("log.last = %q %v", v, err)
	}
	if _, err := logCount(r, &engHost{name: "switch"}, nil); err == nil {
		t.Error("device without node accepted")
	}
	if _, err := logCount(r, &engHost{nodeID: &web}, []string{"* | stats count()"}); err == nil {
		t.Error("pipe in item accepted")
	}

	if err := s.DeleteLogRule(ctx, admin, nginx.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteLogRule(ctx, admin, nginx.ID); err != ErrNotFound {
		t.Fatalf("delete twice: %v", err)
	}
}
