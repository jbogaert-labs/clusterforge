package monproxy

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

func frame(t *testing.T, data []byte, compress bool) []byte {
	t.Helper()
	flags := byte(flagProtocol)
	payload := data
	if compress {
		var b bytes.Buffer
		zw := zlib.NewWriter(&b)
		_, _ = zw.Write(data)
		_ = zw.Close()
		payload = b.Bytes()
		flags |= flagCompressed
	}
	out := append([]byte("ZBXD"), flags)
	n := make([]byte, 8)
	binary.LittleEndian.PutUint32(n[:4], uint32(len(payload)))
	binary.LittleEndian.PutUint32(n[4:], uint32(len(data)))
	return append(append(out, n...), payload...)
}

func TestSenderProtocol(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var got monitor.TrapBatch
	handIn := func(_ context.Context, b monitor.TrapBatch) (monitor.TrapResult, error) {
		got = b
		return monitor.TrapResult{Processed: len(b.Values) - 1, Failed: 1, Total: len(b.Values)}, nil
	}
	st := &senderStats{}
	addr, err := listenSender(ctx, "127.0.0.1:0", handIn, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	req := []byte(`{"request":"sender data","data":[{"host":"nas-1","key":"backup.status","value":"1"},{"host":"x","key":"y","value":"2","clock":1700000000}]}`)
	for _, compress := range []bool{false, true} {
		c, err := net.Dial("tcp", addr.String())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Write(frame(t, req, compress)); err != nil {
			t.Fatal(err)
		}
		data, err := readSenderFrame(c)
		_ = c.Close()
		if err != nil {
			t.Fatal(err)
		}
		var resp senderResponse
		if err := json.Unmarshal(data, &resp); err != nil {
			t.Fatal(err)
		}
		if resp.Response != "success" || !strings.HasPrefix(resp.Info, "processed: 1; failed: 1; total: 2") {
			t.Fatalf("response %+v", resp)
		}
		if got.Source != "127.0.0.1" || len(got.Values) != 2 || got.Values[1].Clock != 1700000000 {
			t.Fatalf("batch %+v", got)
		}
	}
	if st.received.Load() != 2 || st.failed.Load() != 2 {
		t.Fatalf("stats %d %d", st.received.Load(), st.failed.Load())
	}

	// Something else than the sender protocol gets no answer.
	c, err := net.Dial("tcp", addr.String())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = c.Write([]byte("GET / HTTP/1.0\r\n\r\n"))
	if _, err := readSenderFrame(c); err == nil {
		t.Fatal("answered a non-sender request")
	}
	_ = c.Close()
}

func TestSNMPTrapReceiver(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	got := make(chan monitor.TrapBatch, 2)
	handIn := func(_ context.Context, b monitor.TrapBatch) (monitor.TrapResult, error) {
		got <- b
		return monitor.TrapResult{Processed: 1, Total: 1}, nil
	}
	st := &trapStats{}
	// Find a free UDP port.
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := pc.LocalAddr().(*net.UDPAddr)
	_ = pc.Close()
	if _, err := listenSNMPTraps(ctx, addr.String(), []string{"ups"}, handIn, st); err != nil {
		t.Fatal(err)
	}
	send := func(community string) {
		g := &gosnmp.GoSNMP{Target: "127.0.0.1", Port: uint16(addr.Port), Community: community, Version: gosnmp.Version2c, Timeout: time.Second}
		if err := g.Connect(); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = g.Conn.Close() }()
		_, err := g.SendTrap(gosnmp.SnmpTrap{Variables: []gosnmp.SnmpPDU{
			{Name: ".1.3.6.1.6.3.1.1.4.1.0", Type: gosnmp.ObjectIdentifier, Value: ".1.3.6.1.4.1.318.0.5"},
			{Name: ".1.3.6.1.4.1.318.2.3.3.0", Type: gosnmp.OctetString, Value: "On battery"},
		}})
		if err != nil {
			t.Fatal(err)
		}
	}
	send("public")
	send("ups")
	select {
	case b := <-got:
		if b.Source != "127.0.0.1" || len(b.SNMP) != 1 || !strings.Contains(b.SNMP[0], "1.3.6.1.4.1.318.0.5") || !strings.Contains(b.SNMP[0], `"On battery"`) {
			t.Fatalf("batch %+v", b)
		}
		if strings.Contains(b.SNMP[0], "ups") {
			t.Fatalf("community leaked into the text: %s", b.SNMP[0])
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no trap handed in")
	}
	time.Sleep(100 * time.Millisecond)
	if st.received.Load() != 1 || st.refused.Load() != 1 {
		t.Fatalf("stats %d received, %d refused", st.received.Load(), st.refused.Load())
	}
}
