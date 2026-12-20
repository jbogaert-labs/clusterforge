package monproxy

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

func TestSNMPClient(t *testing.T) {
	g, err := snmpClient(map[string]any{}, "192.0.2.9", time.Second)
	if err != nil || g.Version != gosnmp.Version2c || g.Community != "public" || g.Port != 161 {
		t.Fatalf("default: %+v %v", g, err)
	}
	g, err = snmpClient(map[string]any{"version": "3", "secname": "mon", "authpass": "a-secret", "privpass": "p-secret",
		"authproto": "SHA256", "privproto": "AES256", "port": "1161"}, "192.0.2.9", time.Second)
	if err != nil || g.MsgFlags != gosnmp.AuthPriv || g.Port != 1161 {
		t.Fatalf("v3: %+v %v", g, err)
	}
	usm := g.SecurityParameters.(*gosnmp.UsmSecurityParameters)
	if usm.AuthenticationProtocol != gosnmp.SHA256 || usm.PrivacyProtocol != gosnmp.AES256 {
		t.Fatalf("usm: %+v", usm)
	}
	for _, bad := range []map[string]any{{"version": "4"}, {"version": "3"}, {"port": "x"}, {"version": "3", "secname": "m", "authproto": "XX"}} {
		if _, err := snmpClient(bad, "192.0.2.9", time.Second); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
}

func TestSNMPFormat(t *testing.T) {
	cases := []struct {
		pdu  gosnmp.SnmpPDU
		line string
	}{
		{gosnmp.SnmpPDU{Name: ".1.3.6.1.2.1.1.5.0", Type: gosnmp.OctetString, Value: []byte(`sw "1"`)}, `.1.3.6.1.2.1.1.5.0 = STRING: "sw \"1\""`},
		{gosnmp.SnmpPDU{Name: "1.3.6.1.2.1.2.2.1.6.2", Type: gosnmp.OctetString, Value: []byte{0, 0x1a, 0xff}}, `.1.3.6.1.2.1.2.2.1.6.2 = Hex-STRING: 00 1A FF`},
		{gosnmp.SnmpPDU{Name: ".1.3.6.1.2.1.2.2.1.10.1", Type: gosnmp.Counter32, Value: uint(42)}, `.1.3.6.1.2.1.2.2.1.10.1 = Counter32: 42`},
		{gosnmp.SnmpPDU{Name: ".1.3.6.1.2.1.31.1.1.1.6.1", Type: gosnmp.Counter64, Value: uint64(1 << 40)}, `.1.3.6.1.2.1.31.1.1.1.6.1 = Counter64: 1099511627776`},
		{gosnmp.SnmpPDU{Name: ".1.3.6.1.2.1.1.3.0", Type: gosnmp.TimeTicks, Value: uint32(500)}, `.1.3.6.1.2.1.1.3.0 = Timeticks: (500)`},
		{gosnmp.SnmpPDU{Name: ".1.3.6.1.2.1.2.2.1.8.1", Type: gosnmp.Integer, Value: 1}, `.1.3.6.1.2.1.2.2.1.8.1 = INTEGER: 1`},
	}
	for _, c := range cases {
		if got := walkLine(c.pdu); got != c.line {
			t.Fatalf("walk line:\n got %s\nwant %s", got, c.line)
		}
	}
	if v := pduValue(gosnmp.SnmpPDU{Type: gosnmp.OctetString, Value: []byte("up")}); v != "up" {
		t.Fatalf("value: %q", v)
	}
}

func TestSNMPCheckErrors(t *testing.T) {
	ctx := context.Background()
	req := monitor.CheckRequest{Key: "if.status[1]", Address: "127.0.0.1", Params: map[string]any{"snmp_oid": "IF-MIB::ifOperStatus.1"}}
	if _, err := runCheck(ctx, req); err == nil || !strings.Contains(err.Error(), "niet ondersteund") {
		t.Fatalf("MIB name: %v", err)
	}
	req.Params["snmp_oid"] = "walk[IF-MIB::ifDescr]"
	if _, err := runCheck(ctx, req); err == nil || !strings.Contains(err.Error(), "niet numeriek") {
		t.Fatalf("walk MIB name: %v", err)
	}
	// Nobody answers SNMP on this port: a timeout, not a hang.
	req.Params = map[string]any{"snmp_oid": ".1.3.6.1.2.1.1.3.0", "snmp": map[string]any{"port": "1"}}
	req.Timeout = 1
	start := time.Now()
	if _, err := runCheck(ctx, req); err == nil || time.Since(start) > 5*time.Second {
		t.Fatalf("no agent: %v after %s", err, time.Since(start))
	}
}
