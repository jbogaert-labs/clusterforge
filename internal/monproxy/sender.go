package monproxy

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/nats-io/nats.go"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

// The sender receiver of the proxy: it speaks the sender protocol of Zabbix
// (zabbix_sender, and scripts that use it), so existing scripts can send
// their values to ClusterForge without a change. The proxy hands the values
// to the server over NATS and answers with the result.
//
// A message is "ZBXD", a flags byte (0x01 protocol, 0x02 zlib, 0x04 large),
// the data length and the uncompressed length (4 bytes each, 8 with large),
// then JSON: {"request":"sender data","data":[{"host","key","value","clock","ns"}]}.

const (
	// senderMaxData bounds a message before any memory is reserved: the
	// server takes at most 1 MiB over NATS anyway (security review CF-07).
	senderMaxData  = 1 << 20
	senderTimeout  = 30 * time.Second
	maxSenderConns = 64
	// maxSenderPerSource keeps one address from taking every slot.
	maxSenderPerSource = 8
	flagProtocol       = 0x01
	flagCompressed     = 0x02
	flagLarge          = 0x04
)

var senderMagic = []byte("ZBXD")

// senderStats are the counters of the sender receiver.
type senderStats struct {
	received atomic.Int64
	// failed counts values that were not kept, invalid connections without
	// a usable message (a port scan, a check that the port is open).
	failed  atomic.Int64
	invalid atomic.Int64

	mu      sync.Mutex
	refused map[refusalKey]*monitor.SenderRefusal
}

type refusalKey struct{ source, host, key, reason string }

const (
	// maxRefusals bounds what the proxy remembers: names and addresses
	// come from whoever connects.
	maxRefusals = 200
	// sentRefusals is how many of them go along with a hello.
	sentRefusals = 50
)

// refuse remembers why values of source were not kept. When the list is
// full the one that was last seen longest ago makes room.
func (st *senderStats) refuse(source, host, key, reason string, n int) {
	st.mu.Lock()
	defer st.mu.Unlock()
	k := refusalKey{source, host, key, reason}
	r := st.refused[k]
	if r == nil {
		if st.refused == nil {
			st.refused = map[refusalKey]*monitor.SenderRefusal{}
		}
		if len(st.refused) >= maxRefusals {
			var oldest refusalKey
			var at time.Time
			for k, v := range st.refused {
				if at.IsZero() || v.LastAt.Before(at) {
					oldest, at = k, v.LastAt
				}
			}
			delete(st.refused, oldest)
		}
		r = &monitor.SenderRefusal{Source: source, Host: host, Key: key, Reason: reason}
		st.refused[k] = r
	}
	r.Count += int64(n)
	r.LastAt = time.Now().UTC()
}

// drop notes a connection without a usable message.
func (st *senderStats) drop(source, reason string) {
	st.invalid.Add(1)
	st.refuse(source, "", "", reason, 1)
}

// refusals gives the latest refusals, newest first.
func (st *senderStats) refusals() []monitor.SenderRefusal {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := make([]monitor.SenderRefusal, 0, len(st.refused))
	for _, r := range st.refused {
		out = append(out, *r)
	}
	slices.SortFunc(out, func(a, b monitor.SenderRefusal) int { return b.LastAt.Compare(a.LastAt) })
	return out[:min(len(out), sentRefusals)]
}

// dropReason tells a connection that said nothing from one that spoke
// something else.
func dropReason(err error) string {
	if errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, os.ErrDeadlineExceeded) {
		return monitor.RefusedNoData
	}
	return monitor.RefusedFormat
}

func sourceOf(c net.Conn) string {
	if a, ok := c.RemoteAddr().(*net.TCPAddr); ok {
		return a.IP.String()
	}
	return ""
}

type senderRequest struct {
	Request string              `json:"request"`
	Data    []monitor.TrapValue `json:"data"`
}

type senderResponse struct {
	Response string `json:"response"`
	Info     string `json:"info,omitempty"`
}

// readSenderFrame reads one framed message.
func readSenderFrame(r io.Reader) ([]byte, error) {
	head := make([]byte, 5)
	if _, err := io.ReadFull(r, head); err != nil {
		return nil, err
	}
	if !bytes.Equal(head[:4], senderMagic) || head[4]&flagProtocol == 0 {
		return nil, errors.New("geen sender-protocol")
	}
	flags := head[4]
	var dataLen, rawLen uint64
	if flags&flagLarge != 0 {
		b := make([]byte, 16)
		if _, err := io.ReadFull(r, b); err != nil {
			return nil, err
		}
		dataLen, rawLen = binary.LittleEndian.Uint64(b[:8]), binary.LittleEndian.Uint64(b[8:])
	} else {
		b := make([]byte, 8)
		if _, err := io.ReadFull(r, b); err != nil {
			return nil, err
		}
		dataLen, rawLen = uint64(binary.LittleEndian.Uint32(b[:4])), uint64(binary.LittleEndian.Uint32(b[4:]))
	}
	if dataLen > senderMaxData || rawLen > senderMaxData {
		return nil, errors.New("bericht te groot")
	}
	data := make([]byte, dataLen)
	if _, err := io.ReadFull(r, data); err != nil {
		return nil, err
	}
	if flags&flagCompressed == 0 {
		return data, nil
	}
	zr, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer func() { _ = zr.Close() }()
	out, err := io.ReadAll(io.LimitReader(zr, int64(rawLen)+1))
	if err != nil {
		return nil, err
	}
	if uint64(len(out)) != rawLen {
		return nil, errors.New("verkeerde lengte na uitpakken")
	}
	return out, nil
}

// writeSenderFrame writes one uncompressed message.
func writeSenderFrame(w io.Writer, data []byte) error {
	head := make([]byte, 13)
	copy(head, senderMagic)
	head[4] = flagProtocol
	binary.LittleEndian.PutUint32(head[5:9], uint32(len(data)))
	if _, err := w.Write(head); err != nil {
		return err
	}
	_, err := w.Write(data)
	return err
}

// handInFunc hands a batch to the server.
type handInFunc func(ctx context.Context, b monitor.TrapBatch) (monitor.TrapResult, error)

// natsHandIn sends a batch to the server over NATS.
func natsHandIn(nc *nats.Conn, proxy string) handInFunc {
	return func(ctx context.Context, b monitor.TrapBatch) (monitor.TrapResult, error) {
		data, err := json.Marshal(b)
		if err != nil {
			return monitor.TrapResult{}, err
		}
		msg, err := nc.RequestWithContext(ctx, monitor.SubjectProxyTrap(proxy), data)
		if err != nil {
			return monitor.TrapResult{}, fmt.Errorf("server antwoordt niet: %w", err)
		}
		var res monitor.TrapResult
		err = json.Unmarshal(msg.Data, &res)
		return res, err
	}
}

// serveSender answers one connection: one request, one answer.
func serveSender(ctx context.Context, raw net.Conn, handIn handInFunc, st *senderStats, tlsc *senderTLS) {
	defer func() { _ = raw.Close() }()
	_ = raw.SetDeadline(time.Now().Add(senderTimeout))
	src := sourceOf(raw)
	c, peer, err := acceptSender(raw, tlsc)
	if err != nil {
		st.drop(src, dropReason(err))
		return
	}
	data, err := readSenderFrame(c)
	if err != nil {
		st.drop(src, dropReason(err))
		return
	}
	var req senderRequest
	resp := senderResponse{Response: "failed"}
	if err := json.Unmarshal(data, &req); err != nil || req.Request != "sender data" {
		resp.Info = "unsupported request"
		st.drop(src, monitor.RefusedFormat)
	} else if len(req.Data) > monitor.MaxTrapValues {
		resp.Info = fmt.Sprintf("too many values (at most %d)", monitor.MaxTrapValues)
		st.failed.Add(int64(len(req.Data)))
		st.refuse(src, "", "", monitor.RefusedMany, len(req.Data))
	} else {
		hctx, cancel := context.WithTimeout(ctx, 25*time.Second)
		res, err := handIn(hctx, monitor.TrapBatch{Source: src, Values: req.Data, CertSerial: peer.serial, CertHost: peer.host})
		cancel()
		if err != nil {
			resp.Info = err.Error()
			st.failed.Add(int64(len(req.Data)))
			st.refuse(src, "", "", monitor.RefusedServer, len(req.Data))
		} else {
			resp.Response, resp.Info = "success", res.Info()
			st.received.Add(int64(res.Processed))
			st.failed.Add(int64(res.Failed))
			for _, r := range res.Refused {
				st.refuse(src, r.Host, r.Key, r.Reason, r.Count)
			}
		}
	}
	out, _ := json.Marshal(resp)
	_ = writeSenderFrame(c, out)
}

// listenSender accepts sender connections on addr until ctx ends. With
// tlsc, connections that start with TLS are served with TLS.
func listenSender(ctx context.Context, addr string, handIn handInFunc, st *senderStats, tlsc *senderTLS) (net.Addr, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	slots := make(chan struct{}, maxSenderConns)
	var mu sync.Mutex
	perSource := map[string]int{}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				time.Sleep(100 * time.Millisecond)
				continue
			}
			src := sourceOf(c)
			mu.Lock()
			if perSource[src] >= maxSenderPerSource {
				mu.Unlock()
				st.drop(src, monitor.RefusedMany)
				_ = c.Close()
				continue
			}
			perSource[src]++
			mu.Unlock()
			release := func() {
				mu.Lock()
				if perSource[src]--; perSource[src] <= 0 {
					delete(perSource, src)
				}
				mu.Unlock()
			}
			select {
			case slots <- struct{}{}:
				go func() {
					defer func() { <-slots; release() }()
					serveSender(ctx, c, handIn, st, tlsc)
				}()
			default:
				release()
				_ = c.Close()
			}
		}
	}()
	return ln.Addr(), nil
}
