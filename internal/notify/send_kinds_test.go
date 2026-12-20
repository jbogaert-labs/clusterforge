package notify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSendMoreKinds(t *testing.T) {
	type got struct {
		path, key string
		body      map[string]any
	}
	var last got
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		last = got{path: r.URL.Path, key: r.Header.Get("X-Gotify-Key")}
		_ = json.NewDecoder(r.Body).Decode(&last.body)
	}))
	defer srv.Close()
	ctx := context.Background()
	m := Message{Title: "Disk full", Body: "db-1: 95 %", Level: "critical", Link: "https://cf.example/monitor/problems", Key: "mon:1", Seq: "cf-abc"}

	if err := Check("gotify", Secret{URL: srv.URL}); err == nil {
		t.Fatal("gotify without token accepted")
	}
	if err := Send(ctx, srv.Client(), "gotify", Secret{URL: srv.URL + "/", Token: "app"}, m); err != nil {
		t.Fatal(err)
	}
	if last.path != "/message" || last.key != "app" || last.body["priority"] != float64(10) || last.body["title"] != "Disk full" {
		t.Fatalf("gotify: %+v", last)
	}

	if err := Send(ctx, srv.Client(), "mattermost", Secret{URL: srv.URL + "/hooks/x"}, m); err != nil {
		t.Fatal(err)
	}
	if txt, _ := last.body["text"].(string); last.path != "/hooks/x" || txt == "" {
		t.Fatalf("mattermost: %+v", last)
	}

	if err := Send(ctx, srv.Client(), "teams", Secret{URL: srv.URL + "/wf"}, m); err != nil {
		t.Fatal(err)
	}
	att, _ := last.body["attachments"].([]any)
	if last.body["type"] != "message" || len(att) != 1 {
		t.Fatalf("teams: %+v", last.body)
	}

	r := m
	r.Resolve = true
	if err := Send(ctx, srv.Client(), "webhook", Secret{URL: srv.URL + "/hook"}, r); err != nil {
		t.Fatal(err)
	}
	if last.body["key"] != "mon:1" || last.body["resolved"] != true || last.body["problem_id"] != "cf-abc" || last.body["priority"] != float64(5) {
		t.Fatalf("webhook: %+v", last.body)
	}
	if Target("teams", srv.URL+"/secret/path") != srv.Listener.Addr().String() {
		t.Fatalf("teams target shows the path: %s", Target("teams", srv.URL+"/secret/path"))
	}
}
