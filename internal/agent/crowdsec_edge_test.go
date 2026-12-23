package agent

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func edgeDecisions(own, list []string) string {
	var b strings.Builder
	b.WriteString("[")
	id := 1
	add := func(origin, v string) {
		if id > 1 {
			b.WriteString(",")
		}
		scope := "Ip"
		if strings.Contains(v, "/") {
			scope = "Range"
		}
		b.WriteString(`{"id": 1, "source": {"scope": "` + scope + `", "value": "` + v + `"}, "decisions": [{"id": ` +
			strings.Repeat("1", id%9+1) + `, "origin": "` + origin + `", "type": "ban", "scope": "` + scope + `", "value": "` + v + `", "duration": "3h"}]}`)
		id++
	}
	for _, v := range own {
		add("crowdsec", v)
	}
	for _, v := range list {
		add("CAPI", v)
	}
	b.WriteString("]")
	return b.String()
}

func TestCrowdSecEdge(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "npm-data")
	custom := filepath.Join(data, "nginx", "custom")
	if err := os.MkdirAll(custom, 0o755); err != nil {
		t.Fatal(err)
	}
	// A line someone added by hand stays.
	if err := os.WriteFile(filepath.Join(custom, "http_top.conf"), []byte("map_hash_bucket_size 128;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 22, 20, 0, 0, 0, time.UTC)
	own := []string{"203.0.113.7", "10.1.2.3"}
	lists := []string{"198.51.100.0/24", "198.51.0.0/12", "192.0.2.55"}
	nginxFails := false
	var reloads int
	a := &Agent{Root: root, Log: slog.New(slog.DiscardHandler), Now: func() time.Time { return now }}
	a.EdgeNPM = func(context.Context) (string, string, error) { return "cf-npm", data, nil }
	cscliErr := false
	a.Exec = func(_ context.Context, name string, args ...string) ([]byte, error) {
		cmd := strings.Join(append([]string{name}, args...), " ")
		switch {
		case strings.HasPrefix(cmd, "cscli decisions list"):
			if cscliErr {
				return nil, errors.New("cscli: lapi down")
			}
			return []byte(edgeDecisions(own, lists)), nil
		case cmd == "docker exec cf-npm nginx -t":
			if nginxFails {
				return []byte("nginx: [emerg] bad\n"), errors.New("exit 1")
			}
			return nil, nil
		case cmd == "docker exec cf-npm nginx -s reload":
			reloads++
			return nil, nil
		}
		t.Errorf("unexpected command %q", cmd)
		return nil, nil
	}
	req := protocol.CrowdSecEdge{Never: []string{"10.0.0.0/8", "192.0.2.0/24"}, OwnEvery: 120, ListsEvery: 1800}
	geo := filepath.Join(custom, edgeGeo)
	read := func() string { b, _ := os.ReadFile(geo); return string(b) }

	r := a.crowdSecEdge(context.Background(), req)
	if r.State != "ok" || !r.Ready || r.Own != 1 || r.Lists != 1 || r.Dropped != 3 {
		t.Fatalf("first run: %+v", r)
	}
	top, _ := os.ReadFile(filepath.Join(custom, "http_top.conf"))
	if !strings.HasPrefix(string(top), "map_hash_bucket_size 128;\n") || !strings.Contains(string(top), "include /data/nginx/custom/cf-blocked*.geo;") {
		t.Errorf("http_top.conf:\n%s", top)
	}
	if g := read(); !strings.Contains(g, "203.0.113.7 1;") || !strings.Contains(g, "198.51.100.0/24 1;") ||
		strings.Contains(g, "10.1.2.3") || strings.Contains(g, "192.0.2.55") || strings.Contains(g, "198.48.0.0/12") {
		t.Errorf("geo file:\n%s", g)
	}

	// Nothing changed: no reload.
	before := reloads
	if r = a.crowdSecEdge(context.Background(), req); r.State != "ok" || reloads != before {
		t.Fatalf("unchanged: %+v, %d reloads", r, reloads-before)
	}

	// A new own detection waits for two minutes, then goes in; a change
	// of the lists alone waits for 30 minutes.
	own = append(own, "203.0.113.8")
	now = now.Add(time.Minute)
	if r = a.crowdSecEdge(context.Background(), req); r.State != "waiting" {
		t.Fatalf("own change within its interval: %+v", r)
	}
	now = now.Add(2 * time.Minute)
	lists = append(lists, "198.51.101.0/24")
	if r = a.crowdSecEdge(context.Background(), req); r.State != "ok" || !strings.Contains(read(), "203.0.113.8 1;") {
		t.Fatalf("own change after its interval: %+v\n%s", r, read())
	}
	if strings.Contains(read(), "198.51.101.0/24") {
		t.Errorf("a list change went in before its interval:\n%s", read())
	}
	now = now.Add(10 * time.Minute)
	if r = a.crowdSecEdge(context.Background(), req); r.State != "waiting" {
		t.Fatalf("list change within its interval: %+v", r)
	}
	now = now.Add(31 * time.Minute)
	if r = a.crowdSecEdge(context.Background(), req); r.State != "ok" || !strings.Contains(read(), "198.51.101.0/24 1;") {
		t.Fatalf("list change after its interval: %+v\n%s", r, read())
	}

	// nginx -t fails: the previous file comes back.
	good := read()
	own = append(own, "203.0.113.9")
	now = now.Add(5 * time.Minute)
	nginxFails = true
	if r = a.crowdSecEdge(context.Background(), req); r.State != "error" || read() != good {
		t.Fatalf("nginx -t fails: %+v\n%s", r, read())
	}
	nginxFails = false

	// cscli fails: nothing changes.
	cscliErr = true
	if r = a.crowdSecEdge(context.Background(), req); r.State != "error" || read() != good {
		t.Fatalf("cscli fails: %+v", r)
	}
	cscliErr = false

	// The emergency switch empties it at once.
	if r = a.crowdSecEdge(context.Background(), protocol.CrowdSecEdge{Off: true}); r.State != "ok" {
		t.Fatalf("off: %+v", r)
	}
	if _, err := os.Stat(geo); !os.IsNotExist(err) {
		t.Errorf("block file still there after off")
	}
	// And comes back when it is on again, without waiting.
	if r = a.crowdSecEdge(context.Background(), req); r.State != "ok" || !strings.Contains(read(), "203.0.113.9 1;") {
		t.Fatalf("on again: %+v", r)
	}
}

// A standby node (NPM does not run) is skipped.
func TestCrowdSecEdgeStandby(t *testing.T) {
	a := &Agent{Root: t.TempDir(), Log: slog.New(slog.DiscardHandler)}
	a.EdgeNPM = func(context.Context) (string, string, error) { return "", "", errors.New("no NPM") }
	if r := a.crowdSecEdge(context.Background(), protocol.CrowdSecEdge{}); r.State != "skip" {
		t.Fatalf("%+v", r)
	}
}

func TestEdgeLineCheck(t *testing.T) {
	for _, l := range []string{"203.0.113.7 1;", "2001:db8::/48 1;"} {
		if !edgeLine.MatchString(l) {
			t.Errorf("%q refused", l)
		}
	}
	for _, l := range []string{"203.0.113.7 1; }", "include /etc/passwd;", "default 1;", "203.0.113.7 0;"} {
		if edgeLine.MatchString(l) {
			t.Errorf("%q accepted", l)
		}
	}
}
