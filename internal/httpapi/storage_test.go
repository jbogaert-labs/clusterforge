package httpapi

import "testing"

// Each retention is set apart; the other keeps its value.
func TestStorageSettings(t *testing.T) {
	_, c := adminClient(t)
	var st struct {
		Jobs struct {
			KeepDays int `json:"keep_days"`
		} `json:"jobs"`
		History struct {
			KeepDays int `json:"keep_days"`
		} `json:"history"`
	}
	check := func(method string, body any, status, jobs, history int) {
		t.Helper()
		if s := c.do(method, "/api/v1/settings/storage", body, &st); s != status || st.Jobs.KeepDays != jobs || st.History.KeepDays != history {
			t.Fatalf("%v: %d %+v", body, s, st)
		}
	}
	check("GET", nil, 200, 90, 365)
	check("PUT", map[string]any{"keep_days": 30}, 200, 30, 365)
	check("PUT", map[string]any{"history_keep_days": 730}, 200, 30, 730)
	if s := c.do("PUT", "/api/v1/settings/storage", map[string]any{"history_keep_days": 10}, nil); s != 400 {
		t.Fatalf("10 days: %d", s)
	}
	check("GET", nil, 200, 30, 730)
}
