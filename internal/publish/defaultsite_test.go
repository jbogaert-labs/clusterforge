package publish

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// defaultSiteBus speelt de NPM-API na: aanmelden en de standaardsite.
type defaultSiteBus struct {
	mu    sync.Mutex
	value string
	puts  int
}

func (b *defaultSiteBus) Web(_ context.Context, _ uuid.UUID, req protocol.WebRequest) (protocol.WebResponse, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	h := req.HTTP
	switch {
	case h.Method == http.MethodPost && h.Path == "/api/tokens":
		return protocol.WebResponse{Status: 200, Body: []byte(`{"token":"t"}`)}, nil
	case h.Method == http.MethodGet && h.Path == "/api/settings/default-site":
		b2, _ := json.Marshal(map[string]any{"id": "default-site", "value": b.value, "meta": map[string]any{}})
		return protocol.WebResponse{Status: 200, Body: b2}, nil
	case h.Method == http.MethodPut && h.Path == "/api/settings/default-site":
		var in struct {
			Value string `json:"value"`
		}
		_ = json.Unmarshal(h.Body, &in)
		b.value = in.Value
		b.puts++
		return protocol.WebResponse{Status: 200, Body: h.Body}, nil
	}
	return protocol.WebResponse{Status: 404}, nil
}

// TestEnsureDefaultSite: de "Congratulations"-pagina van NPM wordt 444
// (pentest 13/12); een eigen keuze (redirect, html) blijft staan.
func TestEnsureDefaultSite(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	bus := &defaultSiteBus{value: "congratulations"}
	s := NewService(pool, events.NewWriter(store.New(pool), log), log, nil, bus, box)
	npm := seedNode(t, pool, "npm1", "127.0.0.1")
	st, err := s.SaveSettings(ctx, events.System(), nil, SettingsInput{Domain: "example.test", NPMNodeID: &npm, NPMPort: 81, NPMIdentity: "cf@example.test", NPMSecret: "geheim"})
	if err != nil {
		t.Fatal(err)
	}
	s.ensureDefaultSite(ctx, st)
	if bus.value != DefaultSite || bus.puts != 1 {
		t.Fatalf("na de eerste keer: %q, %d keer gezet", bus.value, bus.puts)
	}
	s.ensureDefaultSite(ctx, st)
	if bus.puts != 1 {
		t.Fatal("444 opnieuw gezet")
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action = 'publish.default_site'`).Scan(&n)
	if n != 1 {
		t.Fatalf("events: %d", n)
	}
	bus.value = "redirect"
	s.ensureDefaultSite(ctx, st)
	if bus.value != "redirect" || bus.puts != 1 {
		t.Fatal("eigen keuze overschreven")
	}
}
