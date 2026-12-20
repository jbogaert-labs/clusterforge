package monitor

import (
	"encoding/json"
	"testing"
	"time"
)

const testWalk = `.1.3.6.1.2.1.2.2.1.2.1 = STRING: "lo"
.1.3.6.1.2.1.2.2.1.2.2 = STRING: "eth0 \"uplink\""
.1.3.6.1.2.1.2.2.1.6.2 = Hex-STRING: 00 1A 2B 3C 4D 5E
.1.3.6.1.2.1.2.2.1.10.1 = Counter32: 100
.1.3.6.1.2.1.2.2.1.10.2 = Counter32: 2500
.1.3.6.1.2.1.1.3.0 = Timeticks: (123456)
.1.3.6.1.2.1.1.5.0 = Hex-STRING: 73 77 69 74 63 68 00`

func TestSNMPPreprocessing(t *testing.T) {
	if v, err := snmpWalkValue(testWalk, "1.3.6.1.2.1.2.2.1.10.2", "0"); err != nil || v != "2500" {
		t.Fatalf("walk value: %q %v", v, err)
	}
	if v, _ := snmpWalkValue(testWalk, ".1.3.6.1.2.1.1.3.0", "0"); v != "123456" {
		t.Fatalf("timeticks: %q", v)
	}
	if v, _ := snmpWalkValue(testWalk, ".1.3.6.1.2.1.2.2.1.6.2", "2"); v != "00:1A:2B:3C:4D:5E" {
		t.Fatalf("mac: %q", v)
	}
	if v, _ := snmpWalkValue(testWalk, ".1.3.6.1.2.1.1.5.0", "1"); v != "switch" {
		t.Fatalf("utf-8: %q", v)
	}
	if v, _ := snmpFormat("01 01", "3"); v != "257" {
		t.Fatalf("bits: %q", v)
	}
	if _, err := snmpWalkValue(testWalk, ".1.2.3", "0"); err == nil {
		t.Fatal("missing OID")
	}
	out, err := snmpWalkToJSON(testWalk, []string{"{#IFNAME}", ".1.3.6.1.2.1.2.2.1.2", "0", "{#IFIN}", "1.3.6.1.2.1.2.2.1.10", "0"})
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]string
	if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 2 {
		t.Fatalf("json: %s %v", out, err)
	}
	if rows[1]["{#SNMPINDEX}"] != "2" || rows[1]["{#IFNAME}"] != `eth0 "uplink"` || rows[1]["{#IFIN}"] != "2500" {
		t.Fatalf("row: %+v", rows[1])
	}
	if _, err := snmpWalkToJSON(testWalk, []string{"{#A}", ".1"}); err == nil {
		t.Fatal("bad params")
	}
	// The step runs through the normal preprocessing too.
	if v, _, err := stepValue(Step{Type: "SNMP_WALK_VALUE", Parameters: []string{".1.3.6.1.2.1.2.2.1.10.1", "0"}}, testWalk, nil, time.Time{}); err != nil || v != "100" {
		t.Fatalf("step: %q %v", v, err)
	}
}
