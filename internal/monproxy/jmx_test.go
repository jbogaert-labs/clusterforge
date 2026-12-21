package monproxy

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

// fakeJolokia answers read and search requests for two beans.
func fakeJolokia(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, _ := r.BasicAuth(); u != "jmx" || p != "pw" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		answer := func(v any) { _ = json.NewEncoder(w).Encode(map[string]any{"status": 200, "value": v}) }
		switch body["type"] {
		case "search":
			answer([]string{"java.lang:type=Memory", "java.lang:type=Threading"})
		case "read":
			switch {
			case body["mbean"] == "java.lang:type=Memory" && body["attribute"] == "HeapMemoryUsage" && body["path"] == "used":
				answer(1024)
			case body["mbean"] == "java.lang:type=Threading" && body["attribute"] == "ThreadCount":
				answer(42)
			case body["attribute"] == nil && body["mbean"] == "java.lang:type=Memory":
				answer(map[string]any{"Verbose": false, "HeapMemoryUsage": map[string]any{"used": 1024}})
			case body["attribute"] == nil:
				answer(map[string]any{"ThreadCount": 42})
			default:
				_ = json.NewEncoder(w).Encode(map[string]any{"status": 404, "error": "javax.management.InstanceNotFoundException"})
			}
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestJMX(t *testing.T) {
	srv := fakeJolokia(t)
	run := func(key string) (string, error) {
		return runCheck(context.Background(), monitor.CheckRequest{Key: key, Timeout: 5,
			Params: map[string]any{"jmx_endpoint": "service:jmx:rmi:///jndi/rmi://x:12345/jmxrmi", "jolokia_url": srv.URL + "/jolokia", "username": "jmx", "password": "pw"}})
	}
	if v, err := run(`jmx["java.lang:type=Memory","HeapMemoryUsage.used"]`); err != nil || v != "1024" {
		t.Fatalf("composite: %q %v", v, err)
	}
	if v, err := run(`jmx["java.lang:type=Threading",ThreadCount]`); err != nil || v != "42" {
		t.Fatalf("plain: %q %v", v, err)
	}
	if _, err := run(`jmx["java.lang:type=Nope",X]`); err == nil {
		t.Fatal("missing bean answered")
	}
	v, err := run(`jmx.discovery[beans,"java.lang:*"]`)
	var rows []map[string]any
	if err != nil || json.Unmarshal([]byte(v), &rows) != nil || len(rows) != 2 || rows[0]["{#JMXOBJ}"] != "java.lang:type=Memory" || rows[0]["{#TYPE}"] != "Memory" {
		t.Fatalf("beans: %s %v", v, err)
	}
	v, err = run(`jmx.get[attributes,"java.lang:*"]`)
	if err != nil || json.Unmarshal([]byte(v), &rows) != nil || len(rows) != 3 || rows[0]["JMXATTR"] != "HeapMemoryUsage" {
		t.Fatalf("attributes: %s %v", v, err)
	}
	if a, p := splitAttribute(`a\.b.c.d`); a != "a.b" || p != "c/d" {
		t.Fatalf("split: %s %s", a, p)
	}
	// Without a Jolokia URL the address of the host is used on 8778.
	if u, err := jolokiaURL(monitor.CheckRequest{Address: "192.0.2.5"}); err != nil || u != "http://"+net.JoinHostPort("192.0.2.5", "8778")+"/jolokia" {
		t.Fatalf("default url: %s %v", u, err)
	}
}
