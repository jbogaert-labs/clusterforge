package monitor

import (
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// A resumed remedy task asks for the same run on the node, so the command
// does not run twice.
func TestRemedyRunIDStable(t *testing.T) {
	j := uuid.New()
	if remedyRunID(j) != remedyRunID(j) || remedyRunID(j) == remedyRunID(uuid.New()) {
		t.Fatal("run id not stable per task")
	}
	spec := protocol.RunSpec{ID: remedyRunID(j), Kind: protocol.RunScript, Script: "true"}
	if err := spec.Validate(); err != nil {
		t.Fatal(err)
	}
}
