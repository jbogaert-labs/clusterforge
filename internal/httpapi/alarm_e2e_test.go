package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/notify"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// fakeNtfy is een nagespeelde ntfy-server die elke melding bijhoudt.
type fakeNtfy struct {
	mu   sync.Mutex
	got  []map[string]any
	auth []string
	srv  *httptest.Server
}

func newFakeNtfy(t *testing.T) *fakeNtfy {
	f := &fakeNtfy{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		f.mu.Lock()
		f.got = append(f.got, m)
		f.auth = append(f.auth, r.Header.Get("Authorization"))
		f.mu.Unlock()
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// take geeft de meldingen sinds de vorige keer.
func (f *fakeNtfy) take() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.got
	f.got = nil
	return out
}

// TestAlarmChainEndToEnd (backlog 14): de belangrijkste alarmketen in één
// keer, zoals de server ze aan elkaar hangt. Iets ligt plat → de rode balk
// (GET /service-down) en Wat moet ik doen tonen het → de meldingen sturen
// één kritieke push naar ntfy, ook in de stille uren → geen herhaling →
// het werkt weer → één "Werkt weer". Een mislukking (SMART-fout) loopt
// via het logboek naar dezelfde ntfy.
func TestAlarmChainEndToEnd(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	ntfy := newFakeNtfy(t)
	ntf := e.api.notify
	ntf.Down = notify.ServiceDown(store.New(e.pool), time.Now)
	ntf.HTTP = ntfy.srv.Client()

	// Kanaal en regels via de API, zoals in Instellingen. Stille uren over
	// het huidige uur: alleen wat kritiek is, mag erdoor.
	h := time.Now().In(ntf.Loc).Hour()
	rules := map[string]any{"incidents": "high", "resolved": true, "lab": true, "failures": true, "certificates": false,
		"service_down": true, "quiet_from": h, "quiet_to": (h + 1) % 24, "link": "https://cf.example.be"}
	in := map[string]any{"channels": []map[string]any{{"kind": "ntfy", "name": "gsm", "url": ntfy.srv.URL + "/cf-alarm", "token": "tk"}}, "rules": rules}
	if s := c.do("PUT", "/api/v1/notify", in, nil); s != http.StatusOK {
		t.Fatalf("meldingen instellen: %d", s)
	}
	tick := func() []map[string]any {
		t.Helper()
		if err := ntf.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		return ntfy.take()
	}
	// Alles gezond: niets.
	if got := tick(); len(got) != 0 {
		t.Fatalf("alles gezond: %+v", got)
	}

	// Een prodcluster plat en een container met onboot=1 die een uur uit
	// staat.
	conn := uuid.New()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO proxmox_connections (id, name, api_url, token_id, token_secret_enc, key_id) VALUES ($1, 'I9', 'https://i9:8006', 't', 'x', 'k')`, conn)
	exec(`INSERT INTO clusters (slug, name, type, environment, status) VALUES ('media', 'Media', 'generic', 'prod', 'down')`)
	exec(`INSERT INTO proxmox_resources (connection_id, pve_id, type, pve_node, vmid, name, status, data, synced_at, status_since)
		VALUES ($1, 'lxc/120', 'lxc', 'i9', 120, 'jellyfin', 'stopped', '{}', now(), $2)`, conn, time.Now().Add(-time.Hour))
	exec(`INSERT INTO proxmox_guest_config (connection_id, vmid, onboot, read_at) VALUES ($1, 120, true, now())`, conn)

	// De rode balk en Wat moet ik doen.
	var sd struct {
		Items []struct {
			Title string `json:"title"`
		} `json:"items"`
	}
	if s := c.do("GET", "/api/v1/service-down", nil, &sd); s != http.StatusOK || len(sd.Items) != 2 {
		t.Fatalf("rode balk: %d %+v", s, sd)
	}
	var att struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	c.do("GET", "/api/v1/attention", nil, &att)
	ids := map[string]bool{}
	for _, it := range att.Items {
		ids[it.ID] = true
	}
	if !ids["clusters-down"] || !ids["guests-onboot-stopped"] {
		t.Fatalf("Wat moet ik doen: %+v", att.Items)
	}

	// De push: één per item, kritiek (prioriteit 5), met link en token,
	// ondanks de stille uren; dezelfde titels als de rode balk.
	got := tick()
	if len(got) != 2 {
		t.Fatalf("pushes: %+v", got)
	}
	for i, m := range got {
		title, _ := m["title"].(string)
		if m["topic"] != "cf-alarm" || m["priority"] != float64(5) || !strings.HasPrefix(title, "Dienst plat: ") ||
			!strings.HasPrefix(m["click"].(string), "https://cf.example.be") || ntfy.auth[i] != "Bearer tk" {
			t.Fatalf("push %d: %+v", i, m)
		}
		found := false
		for _, it := range sd.Items {
			found = found || strings.TrimPrefix(title, "Dienst plat: ") == it.Title
		}
		if !found {
			t.Fatalf("push %q staat niet in de rode balk %+v", title, sd.Items)
		}
	}
	// Niets nieuws: geen herhaling.
	if got := tick(); len(got) != 0 {
		t.Fatalf("herhaling: %+v", got)
	}

	// Een gewone waarschuwing (warning) blijft in de stille uren stil, een
	// SMART-fout (kritiek) niet.
	ev := events.NewWriter(store.New(e.pool), slog.New(slog.DiscardHandler))
	_ = ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "node", SubjectID: uuid.NewString(), Action: "disk.wear_high",
		Payload: map[string]any{"host": "db1", "disk": "/dev/sda (Crucial)", "used": 72, "level": 70}})
	_ = ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "node", SubjectID: uuid.NewString(), Action: "disk.smart_failed",
		Payload: map[string]any{"host": "db1", "disk": "/dev/sdb (WD Red)", "health": "FAILED"}})
	got = tick()
	if len(got) != 1 || got[0]["priority"] != float64(5) || got[0]["title"] != "Schijf /dev/sdb (WD Red) op db1" {
		t.Fatalf("SMART-fout: %+v", got)
	}

	// Alles werkt weer: één "Werkt weer" per item, en de rode balk is leeg.
	exec(`UPDATE clusters SET status = 'healthy' WHERE slug = 'media'`)
	exec(`UPDATE proxmox_resources SET status = 'running' WHERE vmid = 120`)
	if s := c.do("GET", "/api/v1/service-down", nil, &sd); s != http.StatusOK || len(sd.Items) != 0 {
		t.Fatalf("rode balk na herstel: %d %+v", s, sd)
	}
	// Buiten de stille uren, zodat "Werkt weer" (info) erdoor mag.
	rules["quiet_from"], rules["quiet_to"] = 0, 0
	var cur testNotify
	c.do("GET", "/api/v1/notify", nil, &cur)
	in["channels"] = []map[string]any{{"id": cur.Channels[0].ID, "kind": "ntfy", "name": "gsm"}}
	if s := c.do("PUT", "/api/v1/notify", in, nil); s != http.StatusOK {
		t.Fatalf("stille uren uit: %d", s)
	}
	got = tick()
	if len(got) != 2 || got[0]["title"] != "Werkt weer" || got[1]["title"] != "Werkt weer" || got[0]["priority"] != float64(3) {
		t.Fatalf("werkt weer: %+v", got)
	}
	if got := tick(); len(got) != 0 {
		t.Fatalf("na herstel: %+v", got)
	}
}
