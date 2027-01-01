package monproxy

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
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

// What the sender port did not accept is kept with its reason, and a
// connection without a message is not a refused value.
func TestSenderRefusals(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	down := false
	handIn := func(_ context.Context, b monitor.TrapBatch) (monitor.TrapResult, error) {
		if down {
			return monitor.TrapResult{}, errors.New("server antwoordt niet")
		}
		return monitor.TrapResult{Failed: len(b.Values), Total: len(b.Values),
			Refused: []monitor.TrapRefusal{{Host: "old-nas", Key: "backup.status", Reason: monitor.RefusedHost, Count: len(b.Values)}}}, nil
	}
	st := &senderStats{}
	addr, err := listenSender(ctx, "127.0.0.1:0", handIn, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	send := func(data []byte) {
		t.Helper()
		c, err := net.Dial("tcp", addr.String())
		if err != nil {
			t.Fatal(err)
		}
		if len(data) > 0 {
			if _, err := c.Write(data); err != nil {
				t.Fatal(err)
			}
			_, _ = readSenderFrame(c)
		}
		_ = c.Close()
	}
	wait := func(failed, invalid int64) {
		t.Helper()
		for range 200 {
			if st.failed.Load() == failed && st.invalid.Load() == invalid {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("failed %d, invalid %d; want %d and %d", st.failed.Load(), st.invalid.Load(), failed, invalid)
	}
	two := frame(t, []byte(`{"request":"sender data","data":[{"host":"old-nas","key":"backup.status","value":"1"},{"host":"old-nas","key":"backup.status","value":"2"}]}`), false)
	send(two)
	send(two)
	wait(4, 0)
	// A check that the port is open, and an agent that asks for its checks.
	send(nil)
	wait(4, 1)
	send(frame(t, []byte(`{"request":"active checks","host":"web1"}`), false))
	wait(4, 2)
	send([]byte("GET / HTTP/1.0\r\n\r\n"))
	wait(4, 3)
	// The server is away: these values are lost.
	down = true
	send(two)
	wait(6, 3)

	got := map[string]int64{}
	for _, r := range st.refusals() {
		if r.Source != "127.0.0.1" || r.LastAt.IsZero() {
			t.Errorf("refusal %+v", r)
		}
		got[r.Host+"/"+r.Key+"/"+r.Reason] = r.Count
	}
	if len(got) != 4 || got["old-nas/backup.status/host"] != 4 || got["//no_data"] != 1 || got["//format"] != 2 || got["//server"] != 2 {
		t.Fatalf("refusals %v", got)
	}

	// Whoever connects cannot fill the memory of the proxy.
	for i := range 3 * maxRefusals {
		st.refuse("192.0.2.1", fmt.Sprint("h", i), "k", monitor.RefusedHost, 1)
	}
	if list := st.refusals(); len(st.refused) != maxRefusals || len(list) != sentRefusals {
		t.Fatalf("%d kept, %d sent", len(st.refused), len(list))
	}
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
