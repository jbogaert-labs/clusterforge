package httpapi

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/noderun"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// fakeSnaps neemt een snapshot voor elke node en onthoudt de rollbacks.
type fakeSnaps struct {
	e        *testEnv
	mu       sync.Mutex
	taken    []uuid.UUID
	rolled   []uuid.UUID
	unlinked uuid.UUID
}

func (f *fakeSnaps) Take(ctx context.Context, log noderun.Log, nodeID, jobID uuid.UUID, name string) (uuid.UUID, bool, error) {
	if nodeID == f.unlinked {
		return uuid.Nil, false, nil
	}
	row, err := store.New(f.e.pool).InsertUpdateSnapshot(ctx, store.InsertUpdateSnapshotParams{
		NodeID: nodeID, HostNodeID: nodeID, GuestType: "lxc", Vmid: 101, Name: name, JobID: &jobID,
	})
	if err != nil {
		return uuid.Nil, false, err
	}
	f.mu.Lock()
	f.taken = append(f.taken, nodeID)
	f.mu.Unlock()
	return row.ID, true, nil
}

func (f *fakeSnaps) Rollback(ctx context.Context, log noderun.Log, id uuid.UUID) error {
	f.mu.Lock()
	f.rolled = append(f.rolled, id)
	f.mu.Unlock()
	return store.New(f.e.pool).SetUpdateSnapshotRolledBack(ctx, id)
}

// TestUpdateSnapshotRollback: met snapshot neemt de update er een per
// node; mislukt de update, dan draait de taak die node terug en stopt.
// De snapshots blijven staan.
func TestUpdateSnapshotRollback(t *testing.T) {
	e, c := adminClient(t)
	var lab cluster
	c.do("POST", "/api/v1/clusters", map[string]any{"slug": "web", "name": "Web", "type": "keepalived", "environment": "lab"}, &lab)
	var web01, web02 node
	c.do("POST", "/api/v1/nodes", map[string]any{"hostname": "web01", "cluster_id": lab.ID}, &web01)
	c.do("POST", "/api/v1/nodes", map[string]any{"hostname": "web02", "cluster_id": lab.ID}, &web02)
	n1 := startRunNode(t, e, c, web01.ID, strings.Repeat("1", 32), "192.0.2.11")
	n2 := startRunNode(t, e, c, web02.ID, strings.Repeat("2", 32), "192.0.2.12")
	fs := &fakeSnaps{e: e}
	e.upd.Snaps = fs
	t.Cleanup(func() { e.upd.Snaps = nil })

	var ov struct {
		Nodes []struct {
			Online    bool `json:"online"`
			Supported bool `json:"supported"`
		} `json:"nodes"`
	}
	eventually(t, "twee nodes", func() bool {
		c.do("GET", "/api/v1/updates", nil, &ov)
		return len(ov.Nodes) == 2 && ov.Nodes[0].Online && ov.Nodes[1].Online
	})

	// Een geslaagde update: twee snapshots, geen rollback.
	var started struct {
		Jobs []job `json:"jobs"`
	}
	if s := c.do("POST", "/api/v1/updates", map[string]any{"cluster_id": lab.ID, "apt": map[string]any{}, "snapshot": true}, &started); s != http.StatusAccepted {
		t.Fatalf("bijwerken: %d", s)
	}
	j := waitJob(t, c, started.Jobs[0].ID)
	if j.Status != "succeeded" || len(fs.taken) != 2 || len(fs.rolled) != 0 || !strings.HasSuffix(j.Steps[0].Name, "snapshot vooraf") {
		t.Fatalf("geslaagd: %+v %v %v", j, fs.taken, fs.rolled)
	}

	// De eerste node faalt: terugdraaien en stoppen; de tweede komt niet aan de beurt.
	n1.mu.Lock()
	n1.fail = "apt"
	n1.mu.Unlock()
	n2.mu.Lock()
	n2.fail = "apt"
	n2.mu.Unlock()
	if s := c.do("POST", "/api/v1/updates", map[string]any{"cluster_id": lab.ID, "apt": map[string]any{}, "snapshot": true}, &started); s != http.StatusAccepted {
		t.Fatalf("bijwerken 2: %d", s)
	}
	j = waitJob(t, c, started.Jobs[0].ID)
	var names []string
	for _, st := range j.Steps {
		names = append(names, st.Name)
	}
	if j.Status != "failed" || len(fs.rolled) != 1 || !strings.HasSuffix(names[len(names)-1], "terugdraaien naar de snapshot") || len(fs.taken) != 3 {
		t.Fatalf("mislukt: %s %v %v", strings.Join(names, "|"), fs.taken, fs.rolled)
	}

	// Niets verdwijnt vanzelf: alle drie staan in de lijst, één teruggedraaid.
	var list struct {
		Snapshots []updateSnapshotOut `json:"snapshots"`
	}
	if s := c.do("GET", "/api/v1/update-snapshots", nil, &list); s != http.StatusOK || len(list.Snapshots) != 3 {
		t.Fatalf("lijst: %d %+v", s, list)
	}
	rolled := 0
	for _, x := range list.Snapshots {
		if x.RolledBackAt != nil {
			rolled++
		}
	}
	if rolled != 1 {
		t.Fatalf("teruggedraaid: %d", rolled)
	}

	// Een node zonder gast: de update gaat door zonder snapshot.
	n1.mu.Lock()
	n1.fail = ""
	n1.mu.Unlock()
	n2.mu.Lock()
	n2.fail = ""
	n2.mu.Unlock()
	fs.unlinked = uuid.MustParse(web02.ID)
	if s := c.do("POST", "/api/v1/updates", map[string]any{"node_ids": []string{web02.ID}, "apt": map[string]any{}, "snapshot": true}, &started); s != http.StatusAccepted {
		t.Fatalf("bijwerken 3: %d", s)
	}
	if j = waitJob(t, c, started.Jobs[0].ID); j.Status != "succeeded" || !strings.Contains(strings.Join(j.Steps[0].Log, "\n"), "zonder snapshot") {
		t.Fatalf("zonder gast: %+v", j)
	}
	if s := c.do("POST", "/api/v1/update-snapshots/delete", map[string]any{"ids": []string{}}, nil); s != http.StatusBadRequest {
		t.Fatalf("leeg verwijderen: %d", s)
	}
	// Backlog 270: met de hand terugzetten. Hier hangt er geen gast in
	// Proxmox aan de node, dus weigert het; een onbekende snapshot ook.
	var ae apiErr
	if s := c.do("POST", "/api/v1/update-snapshots/"+list.Snapshots[0].ID.String()+"/rollback", nil, &ae); s != http.StatusBadRequest || !strings.Contains(ae.Message, "niet meer aan de node gekoppeld") {
		t.Fatalf("terugzetten zonder gast: %d %+v", s, ae)
	}
	if s := c.do("POST", "/api/v1/update-snapshots/"+uuid.NewString()+"/rollback", nil, &ae); s != http.StatusBadRequest || !strings.Contains(ae.Message, "bestaat niet") {
		t.Fatalf("terugzetten onbekend: %d %+v", s, ae)
	}
}
