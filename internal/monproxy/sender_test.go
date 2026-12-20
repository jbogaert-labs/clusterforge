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
	addr, err := listenSender(ctx, "127.0.0.1:0", handIn, st)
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
