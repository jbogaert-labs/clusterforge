package truenas

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	ok := []struct{ m, a, title string }{
		{"pool.scrub.scrub", `["tank","START"]`, "scrub van tank starten"},
		{"alert.dismiss", `["a1b2"]`, "melding wegklikken"},
		{"smart.test.manual_test", `[[{"identifier":"{serial}ABC","type":"SHORT"}]]`, "SMART-test short op {serial}ABC"},
		{"core.job_abort", `[42]`, "TrueNAS-taak 42 afbreken"},
		{"pool.snapshot.create", `[{"dataset":"tank/data","name":"cf-20261117-1300","recursive":true}]`, "snapshot tank/data@cf-20261117-1300 maken (met onderliggende datasets)"},
		{"pool.snapshot.delete", `["tank/data@auto-1"]`, "snapshot tank/data@auto-1 verwijderen"},
		{"pool.snapshottask.update", `[3,{"enabled":false}]`, "snapshot-taak 3 uitzetten"},
		{"cloudsync.sync", `[2]`, "cloud-sync-taak 2 nu uitvoeren"},
		{"service.control", `["RESTART","cifs",{"silent":false}]`, "dienst cifs herstarten"},
		{"service.update", `[4,{"enable":true}]`, "dienst 4 automatisch laten starten"},
		{"sharing.smb.update", `[1,{"enabled":false}]`, "SMB-share 1 uitzetten"},
	}
	for _, c := range ok {
		a, err := check(c.m, json.RawMessage(c.a))
		if err != nil || a.Title != c.title {
			t.Errorf("%s %s: %+v %v", c.m, c.a, a, err)
		}
	}
	bad := []struct{ m, a string }{
		{"pool.delete", `["tank"]`},
		{"pool.scrub.scrub", `["tank","DESTROY"]`},
		{"pool.scrub.scrub", `["../x","START"]`},
		{"smart.test.manual_test", `[[{"identifier":"sda; rm","type":"SHORT"}]]`},
		{"core.job_abort", `["x"]`},
		{"pool.snapshot.create", `[{"dataset":"tank/../x","name":"a"}]`},
		{"pool.snapshot.create", `[{"dataset":"tank","name":"a","vmware_sync":true}]`},
		{"pool.snapshottask.update", `[3,{"enabled":true,"lifetime_value":1}]`},
		{"pool.snapshot.delete", `["tank"]`},
		{"service.control", `["STOP","middlewared"]`},
		{"service.update", `[4,{"enable":true,"state":"x"}]`},
		{"sharing.smb.update", `[1,{"path":"/"}]`},
	}
	for _, c := range bad {
		if _, err := check(c.m, json.RawMessage(c.a)); err == nil {
			t.Errorf("%s %s toegelaten", c.m, c.a)
		}
	}
}

func TestViewerMay(t *testing.T) {
	for _, c := range []struct {
		method, args string
		want         bool
	}{
		{"update.status", "", true},
		{"pool.dataset.details", "", true},
		{"replication.query", "", true},
		{"service.query", `[[["service","=","nfs"]],{"limit":1}]`, true},
		{"pool.snapshot.query", `[[["dataset","=","tank/data"]],{"extra":{"properties":["used"]}}]`, true},
		{"zfs.snapshot.query", `[[["dataset","=","tank/data"]]]`, true},
		{"disk.query", `[]`, true},
		{"disk.query", `[[],{"extra":{"passwords":true}}]`, false},
		{"pool.query", `{"extra":{}}`, false},
		{"app.query", `[[],{"extra":{"retrieve_config":true}}]`, false},
		{"app.config", `["nextcloud"]`, false},
		{"audit.query", `[]`, false},
		{"alertservice.query", "", false},
		{"kerberos.keytab.query", "", false},
		{"iscsi.auth.query", "", false},
		{"virt.instance.query", "", false},
		{"keychaincredential.query", "", false},
		{"user.query", "", false},
		{"something.new.query", "", false},
	} {
		if got := viewerMay(c.method, json.RawMessage(c.args)); got != c.want {
			t.Errorf("%s %s: %v", c.method, c.args, got)
		}
	}
}

func TestWarnings(t *testing.T) {
	w := warnings(map[string]json.RawMessage{
		"pools":  json.RawMessage(`[{"name":"tank","status":"DEGRADED","healthy":false,"size":100,"allocated":85}]`),
		"temps":  json.RawMessage(`{"sda":50,"sdb":{"temperature":60}}`),
		"alerts": json.RawMessage(`[{"level":"CRITICAL","formatted":"x","dismissed":false},{"level":"INFO","formatted":"y"}]`),
	})
	if len(w) != 5 {
		t.Fatalf("%d waarschuwingen: %+v", len(w), w)
	}
}

// The monitoring follows a warning by its ID: the same matter keeps it
// when a number changes or it gets worse, and two matters never share one.
func TestWarningIDs(t *testing.T) {
	read := func(alloc, temp int) map[string]string {
		w := warnings(map[string]json.RawMessage{
			"pools": json.RawMessage(fmt.Sprintf(`[{"name":"tank","status":"DEGRADED","healthy":false,"size":100,"allocated":%d},{"name":"fast","status":"ONLINE","healthy":true,"size":100,"allocated":%d}]`, alloc, alloc)),
			"temps": json.RawMessage(fmt.Sprintf(`{"sda":%d,"sdb":%d}`, temp, temp)),
			"alerts": json.RawMessage(`[{"uuid":"a1","klass":"SMART","level":"CRITICAL","formatted":"disk 1"},{"uuid":"a2","klass":"SMART","level":"CRITICAL","formatted":"disk 2"},
				{"level":"ERROR","formatted":"old version"}]`),
			"repl": json.RawMessage(`[{"id":1,"name":"a","enabled":true,"state":{"state":"ERROR"}},{"id":2,"name":"b","enabled":true,"state":{"state":"ERROR"}}]`),
			"boot": json.RawMessage(`{"status":"DEGRADED"}`),
		})
		out := map[string]string{}
		for _, v := range w {
			if v.ID == "" || v.Name == "" || out[v.ID] != "" {
				t.Errorf("warning %+v", v)
			}
			out[v.ID] = v.Name
		}
		return out
	}
	low, high := read(82, 49), read(95, 60)
	if len(low) != 11 || !maps.Equal(low, high) {
		t.Fatalf("%v\n%v", low, high)
	}
}

func TestRollbackConfirm(t *testing.T) {
	a, err := check("pool.snapshot.rollback", json.RawMessage(`["tank/data@x",{"force":true}]`))
	if err != nil || a.Confirm != "tank/data" {
		t.Fatalf("%+v %v", a, err)
	}
}

func TestScrubSecrets(t *testing.T) {
	in := `[{"id":1,"description":"b2","credentials":{"id":2,"name":"b2","attributes":{"account":"x","key":"y"}},"encryption_password":"z","enabled":true}]`
	out := string(scrubSecrets(json.RawMessage(in)))
	if strings.Contains(out, `"y"`) || strings.Contains(out, `"z"`) || !strings.Contains(out, `"b2"`) {
		t.Fatal(out)
	}
	for _, k := range []string{"encryption_key", "encryption_salt", "passwd", "sed_passwd", "monpwd", "peersecret", "api_key"} {
		if out := string(scrubSecrets(json.RawMessage(`[{"name":"x","` + k + `":"geheim"}]`))); strings.Contains(out, "geheim\"") {
			t.Errorf("%s: %s", k, out)
		}
	}
	same := `[{"name":"tank","used":1,"encryption_key_format":"HEX"}]`
	if string(scrubSecrets(json.RawMessage(same))) != same {
		t.Fatal("onveranderd antwoord herschreven")
	}
}

func TestSNMPCommunity(t *testing.T) {
	if _, err := check("snmp.update", []byte(`[{"community":"abcdefghijkmnopqrstuvwx"}]`)); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`[{"community":"public"}]`, `[{"community":"abcdefghijkmnopqrstuvwx","v3":true}]`, `[]`} {
		if _, err := check("snmp.update", []byte(bad)); err == nil {
			t.Fatalf("%s mocht", bad)
		}
	}
}
