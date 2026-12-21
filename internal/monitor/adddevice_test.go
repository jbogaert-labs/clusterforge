package monitor

import (
	"context"
	"log/slog"
	"os"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// TestAddDevice adds devices with ping, a website and SNMP in one step and
// checks the macros and the shipped templates they are linked to.
func TestAddDevice(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}

	for _, bad := range []DeviceInput{
		{Name: "x", Address: "192.0.2.1"},
		{Name: "x", Address: "192.0.2.1", Web: &WebCheck{URL: "ftp://x"}},
		{Name: "x", Web: &WebCheck{URL: "https://example.com/", StatusOK: "200-abc"}},
		{Name: "x", Address: "192.0.2.1", SNMP: &SNMPCheck{Version: "4"}},
		{Name: "x", Address: "192.0.2.1", SNMP: &SNMPCheck{Version: "3"}},
		{Name: "x", Address: "192.0.2.1", SNMP: &SNMPCheck{Version: "3", SecName: "u", AuthProto: "SHA256", AuthPass: "a"}},
		{Name: "x", Address: "https://192.0.2.1/", Ping: true},
	} {
		if _, err := s.AddDevice(ctx, admin, bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}

	web, err := s.AddDevice(ctx, admin, DeviceInput{Web: &WebCheck{URL: "https://lan.example.com/app", StatusOK: "200-399, 403"}})
	if err != nil {
		t.Fatal(err)
	}
	h := web.Host
	if h.Name != "lan.example.com" || h.Address != "lan.example.com" || h.Mode != "cf" || !slices.Equal(web.Templates, []string{TemplateWebsite}) {
		t.Fatalf("website device: %+v", web)
	}
	macro := func(h Host, name string) (Macro, bool) {
		for _, m := range h.Macros {
			if m.Macro == name {
				return m, true
			}
		}
		return Macro{}, false
	}
	if m, _ := macro(h, "{$WEB.STATUS.OK}"); m.Value != "200-399,403" {
		t.Fatalf("status macro: %+v", h.Macros)
	}
	if m, _ := macro(h, "{$WEB.URL}"); m.Value != "https://lan.example.com/app" {
		t.Fatalf("url macro: %+v", h.Macros)
	}
	if !slices.Contains(h.Templates, TemplateWebsite) {
		t.Fatalf("templates: %v", h.Templates)
	}

	sw, err := s.AddDevice(ctx, admin, DeviceInput{Name: "switch-1", Address: "192.0.2.10", Ping: true,
		SNMP: &SNMPCheck{Version: "3", SecName: "mon", AuthProto: "SHA256", AuthPass: "a-secret", PrivProto: "AES128", PrivPass: "p-secret", Port: 1161}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sw.Templates, []string{TemplatePing, TemplateSNMP}) || len(sw.Host.Templates) != 2 {
		t.Fatalf("switch: %+v", sw)
	}
	if m, ok := macro(sw.Host, "{$CF.SNMP.AUTHPASSPHRASE}"); !ok || !m.Secret {
		t.Fatalf("auth pass not secret: %+v", sw.Host.Macros)
	}
	if m, _ := macro(sw.Host, "{$CF.SNMP.PORT}"); m.Value != "1161" {
		t.Fatalf("port: %+v", sw.Host.Macros)
	}
	v2, err := s.AddDevice(ctx, admin, DeviceInput{Name: "ups", Address: "192.0.2.11", SNMP: &SNMPCheck{Community: "c0mm"}})
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := macro(v2.Host, "{$SNMP_COMMUNITY}"); !ok || !m.Secret || m.Value != "c0mm" {
		t.Fatalf("community: %+v", v2.Host.Macros)
	}
	if _, err := s.AddDevice(ctx, admin, DeviceInput{Name: "ups", Address: "192.0.2.12", Ping: true}); err == nil {
		t.Fatal("duplicate name accepted")
	}
}
