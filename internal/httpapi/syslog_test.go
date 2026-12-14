package httpapi

import (
	"net"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Backlog 27: instellingen van syslog bewaren, nakijken en testen.
func TestSyslogSettings(t *testing.T) {
	e, c := adminClient(t)
	var st struct {
		Enabled bool   `json:"enabled"`
		Address string `json:"address"`
		TLS     bool   `json:"tls"`
	}
	if s := c.do("GET", "/api/v1/settings/syslog", nil, &st); s != 200 || st.Enabled || !st.TLS {
		t.Fatalf("standaard: %d %+v", s, st)
	}
	if s := c.do("PUT", "/api/v1/settings/syslog", map[string]any{"enabled": true, "address": "", "tls": true, "facility": 16}, nil); s != 400 {
		t.Fatalf("zonder adres: %d", s)
	}
	if s := c.do("PUT", "/api/v1/settings/syslog", map[string]any{"enabled": true, "address": "siem.thuis", "tls": true, "facility": 16}, &st); s != 200 || st.Address != "siem.thuis:6514" {
		t.Fatalf("bewaren: %d %+v", s, st)
	}
	// Een viewer mag niet wijzigen.
	e.createUser("kijker", "een-lang-wachtwoord", store.UserRoleViewer)
	v := e.client()
	if s, _, _ := v.login("kijker", "een-lang-wachtwoord", ""); s != 200 {
		t.Fatal("login kijker")
	}
	if s := v.do("PUT", "/api/v1/settings/syslog", map[string]any{"enabled": false}, nil); s != 403 {
		t.Fatalf("viewer: %d", s)
	}
	// Test naar een poort waar niets luistert: ok=false met de fout.
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	_ = ln.Close()
	var res struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if s := c.do("POST", "/api/v1/settings/syslog/test", map[string]any{"address": addr, "tls": false, "facility": 16}, &res); s != 200 || res.OK || res.Error == "" {
		t.Fatalf("test: %d %+v", s, res)
	}
}
