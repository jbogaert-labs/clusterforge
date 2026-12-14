package httpapi

import (
	"context"
	"strings"
	"testing"
)

// TestSpecGrowWithoutProxmox: een cluster zonder Proxmox-koppeling (zoals
// een overgenomen cluster) kan geen nodes bijkrijgen; het plan zegt dat
// meteen bij het juiste veld, in plaats van dat de taak halverwege faalt.
func TestSpecGrowWithoutProxmox(t *testing.T) {
	e, c := adminClient(t)
	_, clusterID, _, _, _ := deployWebPVE(t, e, c)
	if _, err := e.pool.Exec(context.Background(),
		`UPDATE clusters SET spec = jsonb_set(spec, '{target,proxmox_id}', '"00000000-0000-0000-0000-000000000000"') WHERE id = $1`, clusterID); err != nil {
		t.Fatal(err)
	}
	var ae struct {
		Code    string `json:"code"`
		Field   string `json:"field"`
		Message string `json:"message"`
	}
	s := c.do("POST", "/api/v1/clusters/"+clusterID+"/spec/plan", map[string]any{"params": map[string]any{"node_count": 3}}, &ae)
	if s != 400 || ae.Field != "params.node_count" || !strings.Contains(ae.Message, "geen Proxmox-koppeling") {
		t.Fatalf("plan zonder Proxmox: %d %+v", s, ae)
	}
}
