package agent

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func TestItemEtcd(t *testing.T) {
	health, status := `{"health":"true","reason":""}`, http.StatusOK
	peer3 := "2" // the connections with member 3; member 4 never connected
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			w.WriteHeader(status)
			_, _ = io.WriteString(w, health)
		case "/metrics":
			_, _ = io.WriteString(w, `# HELP etcd_server_leader_changes_seen_total The number of leader changes seen.
# TYPE etcd_server_leader_changes_seen_total counter
etcd_server_leader_changes_seen_total 4
etcd_server_has_leader 1
etcd_mvcc_db_total_size_in_bytes 5.36870912e+08
etcd_mvcc_db_total_size_in_use_in_bytes 1.2e+07
etcd_server_quota_backend_bytes 2.147483648e+09
etcd_disk_wal_fsync_duration_seconds_bucket{le="0.001"} 12
etcd_network_active_peers{Local="2",Remote="3"} `+peer3+`
`)
		case "/v3/cluster/member/list":
			if r.Method != http.MethodPost {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			_, _ = io.WriteString(w, `{"header":{"cluster_id":"1","member_id":"2","raft_term":"7"},"members":[
				{"ID":"2","name":"db-01","peerURLs":["http://192.0.2.11:2380"],"clientURLs":["http://192.0.2.11:2379"]},
				{"ID":"3","name":"db-02","peerURLs":["http://192.0.2.12:2380"],"clientURLs":["http://192.0.2.12:2379"]},
				{"ID":"4","peerURLs":["http://192.0.2.13:2380"]}]}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	u, _ := url.Parse(srv.URL)
	loaded := "LoadState=not-found\n"
	r := &itemReader{now: time.Now, exec: func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name != "systemctl" || len(args) != 3 || args[2] != "etcd.service" {
			t.Errorf("unexpected command %s %v", name, args)
		}
		return []byte(loaded), nil
	}}
	key := func(what string) string { return "cf.etcd[" + what + "," + u.Port() + "]" }
	want := func(what, value string) {
		t.Helper()
		if v := readItem(r, key(what)); v.Value != value || v.Error != "" {
			t.Errorf("%s: %+v, want %q", what, v, value)
		}
	}
	want("health", "1")
	want("reason", "")
	want("members", "3")
	want("peers.down", "1")
	peer3 = "0"
	want("peers.down", "2")
	want("leader.changes", "4")
	want("db.size", "536870912")
	want("db.pused", "25.00")

	// Without a leader etcd answers 503 with the reason.
	health, status = `{"health":"false","reason":"RAFT NO LEADER"}`, http.StatusServiceUnavailable
	want("health", "0")
	want("reason", "RAFT NO LEADER")
	// An old version answers with a boolean and no reason.
	health, status = `{"health": false}`, http.StatusServiceUnavailable
	want("health", "0")
	want("reason", "etcd meldt zich niet gezond, zonder reden")
	health, status = `{"health": true}`, http.StatusOK
	want("health", "1")

	// Something else on the port, on a node without etcd: does not apply.
	health = `<html>`
	if v := readItem(r, key("health")); !v.NotApplicable {
		t.Errorf("another service, no etcd: %+v", v)
	}
	// The same on a node with etcd is an error, not a value.
	loaded = "LoadState=loaded\n"
	if v := readItem(r, key("health")); v.NotApplicable || v.Error == "" {
		t.Errorf("another service on the port of etcd: %+v", v)
	}

	for _, bad := range []string{"cf.etcd[]", "cf.etcd[leader]", "cf.etcd[health,0]", "cf.etcd[health,x]"} {
		if v := readItem(r, bad); v.Error == "" || v.NotApplicable {
			t.Errorf("%s: %+v", bad, v)
		}
	}

	// etcd is installed and does not answer: not healthy, with the reason;
	// the other items have no value.
	srv.Close()
	want("health", "0")
	want("reason", "etcd antwoordt niet op poort "+u.Port())
	for _, what := range []string{"members", "peers.down", "leader.changes", "db.size", "db.pused"} {
		if v := readItem(r, key(what)); v.Error == "" || v.NotApplicable {
			t.Errorf("%s without an answer: %+v", what, v)
		}
	}
	// No etcd on this node: none of the items apply.
	loaded = "LoadState=not-found\n"
	for _, what := range []string{"health", "reason", "members", "peers.down", "leader.changes", "db.size", "db.pused"} {
		if v := readItem(r, key(what)); !v.NotApplicable {
			t.Errorf("%s without etcd: %+v", what, v)
		}
	}
}

// An etcd without the quota metric counts against the default of 2 GiB.
func TestEtcdMetric(t *testing.T) {
	m := map[string]float64{"etcd_mvcc_db_total_size_in_bytes": 1 << 30}
	if v, err := etcdMetric("db.pused", m); err != nil || v != "50.00" {
		t.Errorf("default quota: %q (%v)", v, err)
	}
	if _, err := etcdMetric("leader.changes", m); err == nil {
		t.Error("a missing metric gave a value")
	}
}
