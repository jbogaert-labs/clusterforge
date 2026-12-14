package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
)

// TestRunbookSteps: het draaiboek geeft herstelknoppen met het script en de
// nodes waarop ze draaien.
func TestRunbookSteps(t *testing.T) {
	e, c := adminClient(t)
	_, clusterID, _, _, _ := deployWebPVE(t, e, c)

	if s, _, _ := c.get("/api/v1/runbook-steps?cluster=nope"); s != http.StatusBadRequest {
		t.Fatalf("ongeldig: %d", s)
	}
	if s, _, _ := c.get("/api/v1/runbook-steps?cluster=" + uuid.NewString()); s != http.StatusNotFound {
		t.Fatalf("onbekend: %d", s)
	}
	s, _, body := c.get("/api/v1/runbook-steps?cluster=" + clusterID)
	if s != http.StatusOK {
		t.Fatalf("stappen: %d %s", s, body)
	}
	var out runbookStepsOut
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	if out.ClusterID.String() != clusterID || len(out.Nodes) == 0 {
		t.Fatalf("cluster %+v", out)
	}
	byTitle := map[string]runbookStepOut{}
	for _, st := range out.Steps {
		byTitle[st.Title] = st
	}
	disk, ok := byTitle["Schijfruimte bekijken"]
	if !ok || !disk.ReadOnly || disk.On != "all" {
		t.Fatalf("schijfruimte ontbreekt of is fout: %+v", out.Steps)
	}
	if ka, ok := byTitle["keepalived herstarten"]; ok && (ka.ReadOnly || len(ka.NodeIDs) != 0) {
		t.Fatalf("keepalived herstarten: %+v", ka)
	}
}
