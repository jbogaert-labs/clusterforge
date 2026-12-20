package notify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestPublishScheduled(t *testing.T) {
	var got map[string]any
	var auth, path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth, path = r.Header.Get("Authorization"), r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&got)
	}))
	defer srv.Close()
	sec := Secret{URL: srv.URL + "/alerts", Token: "tk"}
	if err := publishScheduled(context.Background(), srv.Client(), sec, "cf-monitor-deadman", 15*time.Minute, "t", "b"); err != nil {
		t.Fatal(err)
	}
	if path != "/" || auth != "Bearer tk" || got["topic"] != "alerts" || got["sequence_id"] != "cf-monitor-deadman" || got["delay"] != "900s" {
		t.Fatalf("%s %s %v", path, auth, got)
	}
}
