package cronjobs

import (
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// TestSyncTargetsRole (7/12): binnen het cluster gaat een sync alleen naar
// nodes met dezelfde rol; een node zonder rol telt als elke rol.
func TestSyncTargetsRole(t *testing.T) {
	c, other := uuid.New(), uuid.New()
	node := func(host, role string, cl uuid.UUID) store.ListCronCandidateNodesRow {
		return store.ListCronCandidateNodesRow{ID: uuid.New(), Hostname: host, ClusterID: &cl, Role: role}
	}
	src := node("media-01", "node", c)
	w := world{nodes: []store.ListCronCandidateNodesRow{
		src, node("media-02", "node", c), node("media-camera-01", "camera", c), node("oud", "", c), node("elders", "web", other),
	}}
	j := store.ListCronJobsRow{ClusterID: c, Kind: protocol.CronKindSync}
	var got []string
	for _, n := range w.syncTargets(j, src.ID) {
		got = append(got, n.Hostname)
	}
	if len(got) != 2 || got[0] != "media-02" || got[1] != "oud" {
		t.Fatalf("doelen %v", got)
	}
	// Naar een ander cluster: de rol telt niet.
	j.SyncToCluster = &other
	got = nil
	for _, n := range w.syncTargets(j, src.ID) {
		got = append(got, n.Hostname)
	}
	if len(got) != 1 || got[0] != "elders" {
		t.Fatalf("doelen naar een ander cluster %v", got)
	}
	if !sameRole(j, src, w.nodes[4]) || sameRole(store.ListCronJobsRow{ClusterID: c}, src, w.nodes[2]) {
		t.Fatal("sameRole")
	}
}
