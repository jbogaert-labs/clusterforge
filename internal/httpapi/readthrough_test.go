package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/noderun"
	"github.com/Jonasz1996/clusterforge/internal/opnsense"
	"github.com/Jonasz1996/clusterforge/internal/pbs"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/truenas"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// readThroughBus answers every read of an agent and keeps what was asked.
type readThroughBus struct {
	noderun.Bus
	asked []string
}

func (b *readThroughBus) PVE(_ context.Context, _ uuid.UUID, req protocol.PVERequest) (protocol.PVEResponse, error) {
	b.asked = append(b.asked, req.Path)
	return protocol.PVEResponse{Data: json.RawMessage(`{"rows":[{"name":"web","enabled":"1"}],"value":"answer"}`)}, nil
}

// TestReadThroughViewer: a read-only user reads of TrueNAS, PBS and OPNsense
// what the pages show. The rest is for administrators and does not reach the
// machine.
func TestReadThroughViewer(t *testing.T) {
	e, c := adminClient(t)
	id := uuid.New()
	for _, q := range []string{
		`INSERT INTO nodes (id, hostname) VALUES ($1, 'opslag1')`,
		`INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'x', '{"truenas":{"version":"25.10"},"pbs":{"version":"4.0"},"opnsense":{"version":"26.1"}}', now())`,
		`INSERT INTO node_status (node_id, heartbeat_at) VALUES ($1, now())`,
		`INSERT INTO agents (id, node_id, nkey_public, protocol_version) VALUES (gen_random_uuid(), $1, 'Uopslag1', 80)`,
	} {
		if _, err := e.pool.Exec(t.Context(), q, id); err != nil {
			t.Fatal(err)
		}
	}
	bus := &readThroughBus{}
	log := slog.New(slog.DiscardHandler)
	e.api.truenas = truenas.NewService(e.pool, nil, log, nil, bus)
	e.api.pbs = pbs.NewService(e.pool, nil, log, nil, bus)
	e.api.opnsense = opnsense.NewService(e.pool, nil, log, nil, bus)
	e.createUser("kijker", "een-lang-wachtwoord", store.UserRoleViewer)
	v := e.client()
	if s, _, _ := v.login("kijker", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("login: %d", s)
	}
	nas := func(method, args string) string {
		return "/api/v1/truenas/" + id.String() + "/api?" + url.Values{"method": {method}, "args": {args}}.Encode()
	}
	backup := func(path string) string {
		return "/api/v1/pbs/servers/" + id.String() + "/api?" + url.Values{"path": {path}}.Encode()
	}
	fw := func(path string) string {
		return "/api/v1/opnsense/firewalls/" + id.String() + "/api?" + url.Values{"path": {path}}.Encode()
	}
	for p, viewer := range map[string]bool{
		nas("replication.query", ""):                                true,
		nas("pool.snapshot.query", `[[],{"extra":{}}]`):             true,
		nas("disk.query", `[[],{"extra":{"passwords":true}}]`):      false,
		nas("app.query", `[[],{"extra":{"retrieve_config":true}}]`): false,
		nas("app.config", `["nextcloud"]`):                          false,
		nas("virt.instance.query", ""):                              false,
		nas("alertservice.query", ""):                               false,
		nas("audit.query", ""):                                      false,

		backup("/admin/datastore"):                true,
		backup("/nodes/localhost/tasks"):          true,
		backup("/nodes/localhost/report"):         false,
		backup("/nodes/localhost/config"):         false,
		backup("/config/s3"):                      false,
		backup("/admin/datastore/store1/catalog"): false,

		fw("firewall/alias/searchItem"):   true,
		fw("core/firmware/status"):        true,
		fw("ipsec/key_pairs/get_item/1"):  false,
		fw("acmeclient/validations/get"):  false,
		fw("core/hasync/get"):             false,
		fw("dyndns/accounts/search_item"): false,
	} {
		bus.asked = nil
		s, _, body := v.get(p)
		if viewer && (s != http.StatusOK || !strings.Contains(body, "answer")) {
			t.Errorf("viewer %s: %d %s", p, s, body)
		}
		if !viewer && (s != http.StatusBadRequest || len(bus.asked) > 0) {
			t.Errorf("viewer %s: %d, asked %v", p, s, bus.asked)
		}
		if s, _, body := c.get(p); s != http.StatusOK || !strings.Contains(body, "answer") {
			t.Errorf("administrator %s: %d %s", p, s, body)
		}
	}
}
