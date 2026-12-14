package pvehost

import (
	"slices"
	"testing"

	"github.com/google/uuid"
)

// TestGameWarnings: een cluster dat door de spelmodus onder zijn volle
// bezetting zakt, geeft een waarschuwing (testronde 30/11, punt 13).
func TestGameWarnings(t *testing.T) {
	media := &GameCluster{ID: uuid.New(), Name: "Media", Env: "prod", Members: 3, Running: 3}
	lab := &GameCluster{ID: uuid.New(), Name: "Lab", Env: "lab", Members: 2, Running: 2}
	guests := []GameGuest{
		{VMID: 101, Status: "running", Cluster: media},
		{VMID: 102, Status: "running", Cluster: media},
		{VMID: 103, Status: "running"},
		{VMID: 104, Status: "stopped", Cluster: lab},
		{VMID: 105, Status: "running", Cluster: lab},
		{VMID: 106, Status: "running", Cluster: lab},
	}
	if w := GameWarnings(guests, []int{103, 104}); len(w) != 0 {
		t.Fatalf("geen clusternode die draait: %v", w)
	}
	want := []string{"cluster Media zakt van 3/3 naar 2/3 (productie)"}
	if w := GameWarnings(guests, []int{101, 103}); !slices.Equal(w, want) {
		t.Fatalf("got %v", w)
	}
	want = []string{"cluster Media zakt van 3/3 naar 1/3 en verliest zijn meerderheid (quorum) (productie)", "cluster Lab zakt van 2/2 naar 0/2 en ligt dan plat"}
	if w := GameWarnings(guests, []int{101, 102, 105, 106}); !slices.Equal(w, want) {
		t.Fatalf("got %v", w)
	}
}
