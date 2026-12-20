package monproxy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"sync/atomic"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
)

type pingResult struct {
	received int
	avg      time.Duration
}

var pingSeq atomic.Uint32

// ping sends count echo requests over an unprivileged ICMP socket (Docker
// allows those in a container by default: net.ipv4.ping_group_range), one
// every 200 ms, and waits up to to for each answer. IPv4 only.
func ping(ctx context.Context, host string, count int, to time.Duration) (pingResult, error) {
	var res pingResult
	if host == "" {
		return res, errors.New("geen adres")
	}
	addrs, err := net.DefaultResolver.LookupIP(ctx, "ip4", host)
	if err != nil || len(addrs) == 0 {
		return res, fmt.Errorf("adres %q niet gevonden", host)
	}
	dst := &net.UDPAddr{IP: addrs[0]}
	conn, err := icmp.ListenPacket("udp4", "0.0.0.0")
	if err != nil {
		return res, fmt.Errorf("ICMP niet toegestaan: %w", err)
	}
	defer func() { _ = conn.Close() }()
	var total time.Duration
	buf := make([]byte, 1500)
	for i := 0; i < count; i++ {
		if ctx.Err() != nil {
			break
		}
		seq := int(pingSeq.Add(1) & 0xffff)
		msg := icmp.Message{Type: ipv4.ICMPTypeEcho, Body: &icmp.Echo{ID: os.Getpid() & 0xffff, Seq: seq, Data: []byte("cf-monproxy")}}
		b, err := msg.Marshal(nil)
		if err != nil {
			return res, err
		}
		start := time.Now()
		if _, err := conn.WriteTo(b, dst); err != nil {
			continue
		}
		deadline := start.Add(to)
		if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
			deadline = d
		}
		_ = conn.SetReadDeadline(deadline)
		for {
			n, _, err := conn.ReadFrom(buf)
			if err != nil {
				break
			}
			m, err := icmp.ParseMessage(1, buf[:n])
			if err != nil || m.Type != ipv4.ICMPTypeEchoReply {
				continue
			}
			// The kernel sets the id of an unprivileged socket itself; the
			// sequence number tells the answers apart.
			if e, ok := m.Body.(*icmp.Echo); ok && e.Seq == seq {
				res.received++
				total += time.Since(start)
				break
			}
		}
		if i < count-1 {
			time.Sleep(200 * time.Millisecond)
		}
	}
	if res.received > 0 {
		res.avg = total / time.Duration(res.received)
	}
	return res, nil
}
