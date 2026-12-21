package monitor

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/metrics"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Temperatures per chip: the hottest sensor with its name, per chip, and
// the discovery of the chips. An older agent without chip_name on the
// sample still gets it from the join in tempExpr (the fake answers as
// VictoriaMetrics would after that join).
func TestTempSensors(t *testing.T) {
	host, old := uuid.New(), uuid.New()
	vm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if q := r.URL.Query().Get("query"); q != tempExpr {
			t.Errorf("query %q", q)
		}
		res := []string{
			fmt.Sprintf(`{"metric":{"node_id":%q,"chip":"hwmon3","chip_name":"coretemp","sensor":"temp1","label":"Package id 0"},"value":[0,"93"]}`, host),
			fmt.Sprintf(`{"metric":{"node_id":%q,"chip":"hwmon3","chip_name":"coretemp","sensor":"temp2","label":"Core 0"},"value":[0,"88"]}`, host),
			fmt.Sprintf(`{"metric":{"node_id":%q,"chip":"hwmon1","chip_name":"nvme","sensor":"temp1","label":"Composite"},"value":[0,"50"]}`, host),
			fmt.Sprintf(`{"metric":{"node_id":%q,"chip":"hwmon6","chip_name":"acpitz","sensor":"temp1"},"value":[0,"40"]}`, old),
		}
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[%s]}}`, strings.Join(res, ","))
	}))
	defer vm.Close()
	s := NewService(nil, nil, nil)
	s.SetMetrics(metrics.NewClient(vm.URL))
	r := s.newBuiltinRun(context.Background(), time.Now())
	ct := uuid.New()
	r.factsCache = map[uuid.UUID]*protocol.Facts{host: {}, old: {}, ct: {Virtualization: "lxc"}}
	check := func(id uuid.UUID, key, want string) {
		t.Helper()
		got, err := r.value(&engHost{nodeID: &id}, key)
		if err != nil || got != want {
			t.Errorf("%s = %q, %v; want %q", key, got, err, want)
		}
	}
	check(host, "sensor.temp.max", "93.0")
	check(host, "sensor.temp.max.source", "coretemp Package id 0")
	check(host, "sensor.temp.max[nvme]", "50.0")
	check(host, "sensor.temp.max.source[nvme]", "nvme Composite")
	check(host, "sensor.temp.discovery", `[{"{#CHIP}":"coretemp"},{"{#CHIP}":"nvme"}]`)
	check(old, "sensor.temp.max.source", "acpitz temp1")
	if _, err := r.value(&engHost{nodeID: &host}, "sensor.temp.max[k10temp]"); err == nil {
		t.Error("a chip the node does not have gave a value")
	}
	if _, err := r.value(&engHost{nodeID: &ct}, "sensor.temp.max"); err == nil {
		t.Error("a container gave a temperature")
	}
	check(ct, "sensor.temp.discovery", `[]`)
}
