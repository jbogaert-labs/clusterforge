package pvehost

import (
	"slices"
	"testing"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func TestPruneNames(t *testing.T) {
	var snaps []protocol.PVESnapshotInfo
	for _, n := range []string{"cfupd20261206T2358", "cfupd20261201T1000", "handmatig", "cfupd20261203T0900", "cfupd20261205T1200", "current"} {
		snaps = append(snaps, protocol.PVESnapshotInfo{Name: n})
	}
	tracked := []string{"cfupd20261201T1000", "cfupd20261203T0900", "cfupd20261205T1200", "cfupd20261130T1000"}
	// De half afgebroken (niet gekend) gaat altijd weg; van de gelukte
	// blijven de nieuwste 2.
	got := pruneNames(snaps, tracked, 2)
	if !slices.Equal(got, []string{"cfupd20261201T1000", "cfupd20261206T2358"}) {
		t.Fatalf("weg: %v", got)
	}
	if got := pruneNames(snaps[1:2], tracked, 3); len(got) != 0 {
		t.Fatalf("te weinig, toch weg: %v", got)
	}
}
