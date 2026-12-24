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

	"github.com/Jonasz1996/clusterforge/internal/dockerhost"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// dockerBus answers like the agent of a node with one container.
type dockerBus struct{ dockerhost.Bus }

func (dockerBus) Docker(_ context.Context, _ uuid.UUID, req protocol.DockerRequest) (protocol.DockerResponse, error) {
	data := map[string]string{
		"/containers/json": `[{"Id":"a1","Names":["/redis"],"Command":"redis-server --requirepass geheim","State":"running"}]`,
		"/containers/redis/json": `{"Id":"a1","Name":"/redis","Args":["--requirepass","geheim"],"Config":{"Env":["TOKEN=geheim"],"Entrypoint":["redis-server"],
			"Cmd":["--requirepass","geheim"]}}`,
		"/containers/redis/top":            `{"Titles":["PID","CMD"],"Processes":[["12","redis-server --requirepass geheim"]]}`,
		"/volumes":                         `{"Volumes":[{"Name":"media","Options":{"o":"username=u,password=geheim"}}]}`,
		"/images/redis:8/history":          `[{"CreatedBy":"ENV TOKEN=geheim"}]`,
		"/distribution/nas.example/x/json": `{"Descriptor":{"digest":"sha256:geheim"}}`,
	}[req.Path]
	return protocol.DockerResponse{Status: http.StatusOK, Data: json.RawMessage(data)}, nil
}

// TestDockerViewer: a read-only user sees containers, processes and volumes
// without what can hold a secret, on one node and on all nodes. An
// administrator sees it all.
func TestDockerViewer(t *testing.T) {
	e, c := adminClient(t)
	id := uuid.New()
	for _, q := range []string{
		`INSERT INTO nodes (id, hostname) VALUES ($1, 'docker1')`,
		`INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'x', '{"docker":{"version":"29.1"}}', now())`,
		`INSERT INTO node_status (node_id, heartbeat_at) VALUES ($1, now())`,
		`INSERT INTO agents (id, node_id, nkey_public, protocol_version) VALUES (gen_random_uuid(), $1, 'Udocker1', 80)`,
	} {
		if _, err := e.pool.Exec(t.Context(), q, id); err != nil {
			t.Fatal(err)
		}
	}
	e.api.docker = dockerhost.NewService(e.pool, nil, slog.New(slog.DiscardHandler), nil, dockerBus{})
	e.createUser("kijker", "een-lang-wachtwoord", store.UserRoleViewer)
	v := e.client()
	if s, _, _ := v.login("kijker", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("login: %d", s)
	}
	read := func(path, query string) string {
		return "/api/v1/docker/nodes/" + id.String() + "/api?path=" + url.QueryEscape(path) + "&query=" + url.QueryEscape(query)
	}
	for p, viewer := range map[string]int{
		read("/containers/json", ""):                       http.StatusOK,
		read("/containers/redis/json", ""):                 http.StatusOK,
		read("/containers/redis/top", ""):                  http.StatusOK,
		read("/volumes", ""):                               http.StatusOK,
		read("/images/redis:8/history", ""):                http.StatusOK,
		"/api/v1/docker/all?path=/containers/json":         http.StatusOK,
		"/api/v1/docker/all?path=/volumes":                 http.StatusOK,
		read("/containers/redis/top", `{"ps_args":"eww"}`): http.StatusForbidden,
		read("/distribution/nas.example/x/json", ""):       http.StatusForbidden,
	} {
		if s, _, body := v.get(p); s != viewer || strings.Contains(body, "geheim") {
			t.Errorf("viewer %s: %d %s", p, s, body)
		}
		if s, _, body := c.get(p); s != http.StatusOK || !strings.Contains(body, "geheim") {
			t.Errorf("administrator %s: %d %s", p, s, body)
		}
	}
}
