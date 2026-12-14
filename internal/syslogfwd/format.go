// Package syslogfwd stuurt het logboek door naar een syslog-server
// (backlog 27): RFC 5424-berichten met octet counting (RFC 6587) over TCP
// of TLS, voor een SIEM. Wat al verstuurd is, houdt de database bij, zodat
// een herstart niets dubbel of niets te weinig stuurt.
package syslogfwd

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/audit"
)

// sdID is de structured data van ClusterForge. 32473 is het
// voorbeeldnummer uit RFC 5424 (een eigen IANA-nummer heeft ClusterForge
// niet); SIEM's lezen de parameters op naam.
const sdID = "clusterforge@32473"

// Ernsten (RFC 5424).
const (
	sevWarning = 4
	sevNotice  = 5
	sevInfo    = 6
)

// severity: mislukt en geblokkeerd is een waarschuwing, wat een mens doet
// een notice, de rest info.
func severity(e audit.Entry) int {
	a := e.Action
	switch {
	case strings.Contains(a, "failed") || strings.Contains(a, "blocked") || strings.HasSuffix(a, "_down") || strings.Contains(a, "kev_found"):
		return sevWarning
	case e.Actor.Type == "user":
		return sevNotice
	}
	return sevInfo
}

// sdEscape ontsnapt ", \ en ] in een SD-PARAM-waarde.
func sdEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, `]`, `\]`).Replace(s)
}

// printable houdt alleen zichtbare ASCII over (voor HOSTNAME en MSGID).
func printable(s string, max int) string {
	var b strings.Builder
	for _, r := range s {
		if r > 32 && r < 127 {
			b.WriteRune(r)
		}
		if b.Len() >= max {
			break
		}
	}
	if b.Len() == 0 {
		return "-"
	}
	return b.String()
}

// Format maakt één RFC 5424-bericht (zonder framing).
func Format(e audit.Entry, facility int, hostname string) string {
	pri := facility*8 + severity(e)
	params := [][2]string{{"id", strconv.FormatInt(e.ID, 10)}, {"category", e.Category}, {"actor_type", e.Actor.Type}}
	add := func(k, v string) {
		if v != "" {
			params = append(params, [2]string{k, v})
		}
	}
	add("actor", e.Actor.Name)
	add("actor_id", e.Actor.ID)
	if e.OnBehalfOf != nil {
		add("on_behalf_of", e.OnBehalfOf.Name)
	}
	add("subject_type", e.Subject.Type)
	add("subject", e.Subject.Name)
	add("subject_id", e.Subject.ID)
	if e.Cluster != nil {
		add("cluster", e.Cluster.Name)
	}
	if e.Node != nil {
		add("node", e.Node.Name)
	}
	if e.Job != nil {
		add("job_id", e.Job.ID)
	}
	if e.IP != nil {
		add("ip", *e.IP)
	}
	var sd strings.Builder
	sd.WriteString("[" + sdID)
	for _, p := range params {
		fmt.Fprintf(&sd, ` %s="%s"`, p[0], sdEscape(p[1]))
	}
	sd.WriteString("]")
	// MSG in UTF-8 met BOM, zoals RFC 5424 vraagt.
	return fmt.Sprintf("<%d>1 %s %s clusterforge - %s %s \ufeff%s",
		pri, e.Ts.UTC().Format("2006-01-02T15:04:05.000000Z"), printable(hostname, 255), printable(e.Action, 32), sd.String(), e.Summary)
}

// Frame zet er de lengte voor (octet counting, RFC 6587).
func Frame(msg string) []byte {
	return []byte(strconv.Itoa(len(msg)) + " " + msg)
}

// testEntry is het testbericht van de knop Test.
func testEntry(now time.Time, user string) audit.Entry {
	return audit.Entry{ID: 0, Ts: now, Action: "audit.syslog_test", Category: "security",
		Summary: "Testbericht van ClusterForge: het doorsturen van het logboek werkt.",
		Actor:   audit.Actor{Type: "user", Name: user}}
}
