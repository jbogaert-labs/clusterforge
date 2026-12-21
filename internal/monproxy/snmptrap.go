package monproxy

import (
	"context"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

// The SNMP trap receiver of the proxy: devices send SNMPv1 and v2c traps
// (and informs); the proxy writes each one as text and hands it to the
// server, which keeps it on the snmptrap items of the host with the
// sender's address. Communities in CF_MON_SNMPTRAP_COMMUNITIES (separated
// by commas) limit who is heard; empty hears every community.

// trapStats are the counters of the trap receiver.
type trapStats struct {
	received atomic.Int64
	refused  atomic.Int64
}

// trapText writes a trap as text, close to what snmptrapd gives Zabbix:
// time and sender on the first line, then the trap OID and the varbinds.
func trapText(p *gosnmp.SnmpPacket, from string, at time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s ZBXTRAP %s\n", at.UTC().Format(time.RFC3339), from)
	fmt.Fprintf(&b, "PDU INFO:\n  version %s\n  community %s\n", p.Version, "*")
	if p.Version == gosnmp.Version1 {
		fmt.Fprintf(&b, "  enterprise %s\n  generic %d\n  specific %d\n", p.Enterprise, p.GenericTrap, p.SpecificTrap)
	}
	b.WriteString("VARBINDS:\n")
	for _, v := range p.Variables {
		fmt.Fprintf(&b, "  %s type=%d value=%s\n", strings.TrimPrefix(v.Name, "."), v.Type, varbindText(v))
	}
	return b.String()
}

func varbindText(v gosnmp.SnmpPDU) string {
	switch x := v.Value.(type) {
	case []byte:
		return fmt.Sprintf("%q", string(x))
	case string:
		return x
	case nil:
		return ""
	default:
		if v.Type == gosnmp.ObjectIdentifier {
			return strings.TrimPrefix(fmt.Sprint(x), ".")
		}
		return fmt.Sprint(x)
	}
}

// maxTrapHandlers bounds the traps that are handed in at the same time.
const maxTrapHandlers = 64

// listenSNMPTraps receives traps on addr (UDP) until ctx ends.
func listenSNMPTraps(ctx context.Context, addr string, communities []string, handIn handInFunc, st *trapStats) (*gosnmp.TrapListener, error) {
	tl := gosnmp.NewTrapListener()
	tl.Params = &gosnmp.GoSNMP{Version: gosnmp.Version2c, Timeout: 2 * time.Second, Logger: gosnmp.NewLogger(nil)}
	// At most maxTrapHandlers traps are handed in at once; a flood beyond
	// that is dropped and counted instead of starting a goroutine per
	// packet (security review CF-07).
	handlers := make(chan struct{}, maxTrapHandlers)
	tl.OnNewTrap = func(p *gosnmp.SnmpPacket, from *net.UDPAddr) {
		if len(communities) > 0 && !contains(communities, p.Community) {
			st.refused.Add(1)
			return
		}
		select {
		case handlers <- struct{}{}:
		default:
			st.refused.Add(1)
			return
		}
		st.received.Add(1)
		ip := from.IP.String()
		text := trapText(p, ip, time.Now())
		go func() {
			defer func() { <-handlers }()
			hctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			if res, err := handIn(hctx, monitor.TrapBatch{Source: ip, SNMP: []string{text}}); err != nil || res.Processed == 0 {
				st.refused.Add(1)
			}
		}()
	}
	errc := make(chan error, 1)
	go func() { errc <- tl.Listen(addr) }()
	select {
	case <-tl.Listening():
	case err := <-errc:
		return nil, err
	case <-time.After(5 * time.Second):
		tl.Close()
		return nil, fmt.Errorf("SNMP-traps: luisteren op %s duurt te lang", addr)
	}
	go func() {
		<-ctx.Done()
		tl.Close()
	}()
	return tl, nil
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}
