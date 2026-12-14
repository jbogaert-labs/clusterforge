package security

import (
	"testing"

	"github.com/google/uuid"
)

// TestOffReason: 7/12, AIDE uitzetten per cluster of per node.
func TestOffReason(t *testing.T) {
	c, other, n := uuid.New(), uuid.New(), uuid.New()
	offs := []ToolOff{{Tool: "aide", ClusterID: &c, Name: "media"}, {Tool: "clamav", NodeID: &n, Name: "i9"}}
	if r := offReason(offs, "aide", uuid.New(), &c); r != "AIDE staat uit voor cluster media" {
		t.Errorf("cluster: %q", r)
	}
	if r := offReason(offs, "aide", n, &other); r != "" {
		t.Errorf("ander cluster: %q", r)
	}
	if r := offReason(offs, "clamav", n, nil); r != "ClamAV staat uit voor deze node" {
		t.Errorf("node: %q", r)
	}
	if r := offReason(offs, "aide", n, nil); r != "" {
		t.Errorf("geen cluster: %q", r)
	}
}
