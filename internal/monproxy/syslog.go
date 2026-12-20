package monproxy

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// The syslog receiver of the proxy (plugin firewall-logs). Devices such as
// OPNsense send their logs to the proxy over UDP or TCP; the proxy parses
// them and writes them to the VictoriaLogs next to it. Lines from the pf
// filter log (program filterlog) get their fields (action, interface,
// source, destination, ports), so they can be searched and counted.
//
// Everything else is stored as a plain syslog line, with host, program,
// facility and severity.

// Limits of the receiver.
const (
	// maxSyslogLine is the longest line taken; longer ones are cut.
	maxSyslogLine = 16 << 10
	// syslogBuffer is how many lines wait for VictoriaLogs; when it is
	// full new lines are dropped and counted.
	syslogBuffer = 20000
	// syslogBatch is the most lines in one write to VictoriaLogs.
	syslogBatch = 2000
	// syslogFlush is how long a line waits at most before it is written.
	syslogFlush = 2 * time.Second
	// maxTCPConns is the most syslog TCP connections at the same time.
	maxTCPConns = 64
)

// LogEntry is one stored log line, as VictoriaLogs gets it (jsonline).
// _msg, _time and the stream fields (host, app) are what VictoriaLogs
// needs; the rest are fields to search on.
type LogEntry map[string]string

// syslogStats are the counters of the receiver.
type syslogStats struct {
	received atomic.Int64
	dropped  atomic.Int64
	failed   atomic.Int64
}

// receiver takes syslog lines and writes them in batches.
type receiver struct {
	p     *Proxy
	in    chan LogEntry
	stats syslogStats
	now   func() time.Time
}

func newReceiver(p *Proxy) *receiver {
	return &receiver{p: p, in: make(chan LogEntry, syslogBuffer), now: time.Now}
}

// add parses one line from sender and queues it.
func (r *receiver) add(line []byte, sender string) {
	line = bytes.TrimRight(line, "\r\n\x00")
	if len(bytes.TrimSpace(line)) == 0 {
		return
	}
	if len(line) > maxSyslogLine {
		line = line[:maxSyslogLine]
	}
	r.stats.received.Add(1)
	e := ParseSyslog(string(line), sender, r.now())
	select {
	case r.in <- e:
	default:
		r.stats.dropped.Add(1)
	}
}

// listen starts the UDP and TCP listeners on addr and the writer. It
// returns once both listen; they stop with ctx.
func (r *receiver) listen(ctx context.Context, addr string) error {
	var lc net.ListenConfig
	pc, err := lc.ListenPacket(ctx, "udp", addr)
	if err != nil {
		return fmt.Errorf("syslog udp %s: %w", addr, err)
	}
	ln, err := lc.Listen(ctx, "tcp", addr)
	if err != nil {
		_ = pc.Close()
		return fmt.Errorf("syslog tcp %s: %w", addr, err)
	}
	go func() {
		<-ctx.Done()
		_ = pc.Close()
		_ = ln.Close()
	}()
	go r.serveUDP(pc)
	go r.serveTCP(ctx, ln)
	go r.write(ctx)
	return nil
}

func (r *receiver) serveUDP(pc net.PacketConn) {
	buf := make([]byte, 64<<10)
	for {
		n, from, err := pc.ReadFrom(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		sender := hostOf(from)
		// One datagram is one message; some senders put several lines in it.
		for _, l := range bytes.Split(buf[:n], []byte{'\n'}) {
			r.add(l, sender)
		}
	}
}

func (r *receiver) serveTCP(ctx context.Context, ln net.Listener) {
	slots := make(chan struct{}, maxTCPConns)
	for {
		c, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(100 * time.Millisecond)
			continue
		}
		select {
		case slots <- struct{}{}:
		default:
			_ = c.Close()
			continue
		}
		go func() {
			defer func() { <-slots }()
			defer func() { _ = c.Close() }()
			stop := context.AfterFunc(ctx, func() { _ = c.Close() })
			defer stop()
			r.readStream(c, hostOf(c.RemoteAddr()))
		}()
	}
}

// readStream reads syslog over TCP: newline-separated (RFC 6587 non-transparent
// framing) or octet-counted ("123 <134>1 ...").
func (r *receiver) readStream(rd io.Reader, sender string) {
	br := bufio.NewReaderSize(rd, 64<<10)
	for {
		b, err := br.Peek(1)
		if err != nil {
			return
		}
		if b[0] >= '1' && b[0] <= '9' {
			if n, ok := octetCount(br); ok {
				msg := make([]byte, min(n, maxSyslogLine))
				if _, err := io.ReadFull(br, msg); err != nil {
					return
				}
				if n > len(msg) {
					if _, err := br.Discard(n - len(msg)); err != nil {
						return
					}
				}
				r.add(msg, sender)
				continue
			}
		}
		line, err := br.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			r.add(line, sender)
			for errors.Is(err, bufio.ErrBufferFull) {
				_, err = br.ReadSlice('\n')
			}
			continue
		}
		if len(line) > 0 {
			r.add(line, sender)
		}
		if err != nil {
			return
		}
	}
}

// octetCount reads the length in front of an octet-counted message. It
// leaves the reader alone when there is none.
func octetCount(br *bufio.Reader) (int, bool) {
	head, _ := br.Peek(8)
	sp := bytes.IndexByte(head, ' ')
	if sp <= 0 {
		return 0, false
	}
	n, err := strconv.Atoi(string(head[:sp]))
	if err != nil || n <= 0 || n > 1<<20 {
		return 0, false
	}
	if _, err := br.Discard(sp + 1); err != nil {
		return 0, false
	}
	return n, true
}

// write sends the queued lines to VictoriaLogs in batches.
func (r *receiver) write(ctx context.Context) {
	t := time.NewTicker(syslogFlush)
	defer t.Stop()
	batch := make([]LogEntry, 0, syslogBatch)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		if err := r.p.insertLogs(ctx, batch); err != nil {
			r.stats.failed.Add(int64(len(batch)))
			r.p.log.Warn("monproxy: logs niet weggeschreven", "lines", len(batch), "err", err)
		} else {
			r.p.lines.Add(int64(len(batch)))
		}
		batch = batch[:0]
	}
	for {
		select {
		case <-ctx.Done():
			flush()
			return
		case e := <-r.in:
			batch = append(batch, e)
			if len(batch) >= syslogBatch {
				flush()
			}
		case <-t.C:
			flush()
		}
	}
}

// insertLogs writes entries to VictoriaLogs (/insert/jsonline). The stream
// is the sender and the program, as VictoriaLogs advises: few streams with
// many lines.
func (p *Proxy) insertLogs(ctx context.Context, entries []LogEntry) error {
	if p.opt.LogsURL == "" {
		return errors.New("geen VictoriaLogs (CF_MON_LOGS_URL)")
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	for _, e := range entries {
		if err := enc.Encode(e); err != nil {
			return err
		}
	}
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(c, http.MethodPost,
		p.opt.LogsURL+"/insert/jsonline?_stream_fields=host,app&_time_field=_time&_msg_field=_msg", &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/stream+json")
	resp, err := p.logsHTTP.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("VictoriaLogs: HTTP %d", resp.StatusCode)
	}
	return nil
}

func hostOf(a net.Addr) string {
	if a == nil {
		return ""
	}
	h, _, err := net.SplitHostPort(a.String())
	if err != nil {
		return a.String()
	}
	return h
}

var facilities = []string{"kern", "user", "mail", "daemon", "auth", "syslog", "lpr", "news",
	"uucp", "cron", "authpriv", "ftp", "ntp", "security", "console", "solaris-cron",
	"local0", "local1", "local2", "local3", "local4", "local5", "local6", "local7"}

var severities = []string{"emerg", "alert", "crit", "err", "warning", "notice", "info", "debug"}

// ParseSyslog reads one syslog message: RFC 5424 ("<134>1 2026-... host app
// procid msgid [sd] msg") or RFC 3164 ("<134>Dec 20 12:00:01 host app[12]:
// msg"). What it cannot read stays whole in _msg. A filterlog line gets the
// fields of ParseFilterLog.
func ParseSyslog(line, sender string, now time.Time) LogEntry {
	e := LogEntry{"sender": sender, "host": sender, "app": "-"}
	t := time.Time{}
	rest := line
	if strings.HasPrefix(rest, "<") {
		if end := strings.IndexByte(rest, '>'); end > 1 && end <= 4 {
			if pri, err := strconv.Atoi(rest[1:end]); err == nil && pri >= 0 && pri < 192 {
				if f := pri / 8; f < len(facilities) {
					e["facility"] = facilities[f]
				}
				e["severity"] = severities[pri%8]
				rest = rest[end+1:]
			}
		}
	}
	if strings.HasPrefix(rest, "1 ") {
		// RFC 5424: version timestamp host app procid msgid sd msg
		f := strings.SplitN(rest[2:], " ", 6)
		if len(f) == 6 {
			if ts, err := time.Parse(time.RFC3339Nano, f[0]); err == nil {
				t = ts
			}
			setNil(e, "host", f[1])
			setNil(e, "app", f[2])
			setNil(e, "procid", f[3])
			rest = skipSD(f[5])
		}
	} else if len(rest) >= 16 {
		if ts, err := time.ParseInLocation(time.Stamp, rest[:15], time.Local); err == nil {
			t = ts.AddDate(now.Year(), 0, 0)
			if t.After(now.Add(24 * time.Hour)) {
				t = t.AddDate(-1, 0, 0)
			}
			rest = rest[16:]
			if host, r2, ok := strings.Cut(rest, " "); ok {
				e["host"] = host
				rest = r2
			}
		}
		// "app[pid]: msg" or "app: msg"
		if i := strings.Index(rest, ": "); i > 0 && !strings.ContainsAny(rest[:i], " ") {
			tag := rest[:i]
			if j := strings.IndexByte(tag, '['); j > 0 && strings.HasSuffix(tag, "]") {
				e["procid"] = tag[j+1 : len(tag)-1]
				tag = tag[:j]
			}
			e["app"] = tag
			rest = rest[i+2:]
		}
	}
	if t.IsZero() || t.After(now.Add(time.Hour)) || t.Before(now.AddDate(0, 0, -30)) {
		// A wrong clock on the sender: keep the time of arrival.
		t = now
	}
	e["_time"] = t.UTC().Format(time.RFC3339Nano)
	e["_msg"] = strings.TrimSpace(rest)
	if e["_msg"] == "" {
		e["_msg"] = "-"
	}
	if e["app"] == "filterlog" {
		if f, ok := ParseFilterLog(e["_msg"]); ok {
			for k, v := range f {
				e[k] = v
			}
			e["kind"] = "firewall"
		}
	}
	return e
}

func setNil(e LogEntry, k, v string) {
	if v != "" && v != "-" {
		e[k] = v
	}
}

// skipSD drops the structured data of RFC 5424 ("-" or "[id k="v"]...").
func skipSD(s string) string {
	if strings.HasPrefix(s, "- ") || s == "-" {
		return strings.TrimPrefix(strings.TrimPrefix(s, "-"), " ")
	}
	if !strings.HasPrefix(s, "[") {
		return s
	}
	quoted := false
	depth := 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\\' && quoted:
			i++
		case c == '"':
			quoted = !quoted
		case c == '[' && !quoted:
			depth++
		case c == ']' && !quoted:
			depth--
			if depth == 0 && (i+1 == len(s) || s[i+1] != '[') {
				return strings.TrimPrefix(s[i+1:], " ")
			}
		}
	}
	return s
}

// ParseFilterLog reads the CSV of a pf filter log line (OPNsense, pfSense):
// rule number, sub rule, anchor, label, interface, reason, action,
// direction, IP version, and per version the rest. It gives the fields
// action, interface, direction, proto, src, dst, src_port, dst_port, rule.
func ParseFilterLog(csv string) (map[string]string, bool) {
	f := strings.Split(csv, ",")
	if len(f) < 9 {
		return nil, false
	}
	out := map[string]string{"rule": f[3], "interface": f[4], "action": f[6], "direction": f[7]}
	switch out["action"] {
	case "pass", "block", "reject":
	default:
		return nil, false
	}
	var proto, src, dst, sport, dport string
	switch f[8] {
	case "4":
		if len(f) < 20 {
			return nil, false
		}
		proto, src, dst = f[16], f[18], f[19]
		if len(f) > 21 {
			sport, dport = f[20], f[21]
		}
	case "6":
		if len(f) < 17 {
			return nil, false
		}
		proto, src, dst = f[12], f[15], f[16]
		if len(f) > 18 {
			sport, dport = f[17], f[18]
		}
	default:
		return nil, false
	}
	out["ip"] = "ipv" + f[8]
	out["proto"] = strings.ToLower(proto)
	out["src"], out["dst"] = src, dst
	if out["proto"] == "tcp" || out["proto"] == "udp" {
		if p, err := strconv.Atoi(sport); err == nil && p > 0 && p < 65536 {
			out["src_port"] = sport
		}
		if p, err := strconv.Atoi(dport); err == nil && p > 0 && p < 65536 {
			out["dst_port"] = dport
		}
	}
	if out["rule"] == "" {
		delete(out, "rule")
	}
	return out, true
}
