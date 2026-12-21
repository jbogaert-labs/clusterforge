package monproxy

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"

	"github.com/vmware/govmomi/simulator"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

func TestVMware(t *testing.T) {
	model := simulator.VPX()
	if err := model.Create(); err != nil {
		t.Fatal(err)
	}
	defer model.Remove()
	model.Service.TLS = nil // plain HTTP in the test; production checks the certificate
	srv := model.Service.NewServer()
	defer srv.Close()
	u := *srv.URL
	user := u.User.Username()
	pw, _ := u.User.Password()
	u.User = nil
	vc := u.String()
	run := func(key string) (string, error) {
		return runCheck(context.Background(), monitor.CheckRequest{Key: key, Timeout: 10,
			Params: map[string]any{"username": user, "password": pw}})
	}
	if v, err := run("vmware.version[" + vc + "]"); err != nil || v == "" {
		t.Fatalf("version: %q %v", v, err)
	}
	v, err := run("vmware.hv.discovery[" + vc + "]")
	var hvs []map[string]string
	if err != nil || json.Unmarshal([]byte(v), &hvs) != nil || len(hvs) != 4 {
		t.Fatalf("hv discovery: %s %v", v, err)
	}
	hv := hvs[0]["{#HV.UUID}"]
	if v, err := run("vmware.hv.hw.memory[" + vc + "," + hv + "]"); err != nil || v == "0" {
		t.Fatalf("hv memory: %q %v", v, err)
	}
	if v, err := run("vmware.hv.status[" + vc + "," + hv + "]"); err != nil || v == "" {
		t.Fatalf("hv status: %q %v", v, err)
	}
	v, err = run("vmware.vm.discovery[" + vc + "]")
	var vms []map[string]string
	if err != nil || json.Unmarshal([]byte(v), &vms) != nil || len(vms) == 0 {
		t.Fatalf("vm discovery: %s %v", v, err)
	}
	vm := vms[0]["{#VM.UUID}"]
	if v, err := run("vmware.vm.powerstate[" + vc + "," + vm + "]"); err != nil || v != "1" {
		t.Fatalf("vm power: %q %v", v, err)
	}
	if v, err := run("vmware.vm.memory.size[" + vc + "," + vm + "]"); err != nil {
		t.Fatalf("vm memory: %q %v", v, err)
	} else if n, _ := strconv.Atoi(v); n <= 0 {
		t.Fatalf("vm memory: %q", v)
	}
	v, err = run("vmware.datastore.discovery[" + vc + "]")
	var dss []map[string]string
	if err != nil || json.Unmarshal([]byte(v), &dss) != nil || len(dss) == 0 {
		t.Fatalf("ds discovery: %s %v", v, err)
	}
	if v, err := run("vmware.datastore.size[" + vc + "," + dss[0]["{#DATASTORE}"] + ",pfree]"); err != nil || v == "" {
		t.Fatalf("ds pfree: %q %v", v, err)
	}
	if _, err := run("vmware.vm.cpu.num[" + vc + ",nope]"); err == nil {
		t.Fatal("unknown vm answered")
	}
	if _, err := runCheck(context.Background(), monitor.CheckRequest{Key: "vmware.version[" + vc + "]", Timeout: 5,
		Params: map[string]any{"username": "x", "password": "y"}}); err == nil {
		// The simulator accepts any user; at least the call must work.
		t.Log("simulator accepts any login")
	}
}
