package protocol

import (
	"strings"
	"testing"
	"time"
)

func TestBouncerIdle(t *testing.T) {
	at := time.Date(2026, 12, 13, 16, 0, 0, 0, time.UTC)
	fw := func(ip string, pull time.Time, valid bool) CrowdSecBouncer {
		return CrowdSecBouncer{Name: "cs-firewall-bouncer-1", Type: "crowdsec-firewall-bouncer", IP: ip, LastPull: pull, Valid: valid}
	}
	for _, tc := range []struct {
		name string
		st   CrowdSecStatus
		want string
	}{
		{"in orde", CrowdSecStatus{Bouncer: "active", Bouncers: []CrowdSecBouncer{fw("127.0.0.1", at.Add(-time.Minute), true)}}, ""},
		{"bouncer uit: dat meldt de unit al", CrowdSecStatus{Bouncer: "failed"}, ""},
		{"lege lijst: niet te zien", CrowdSecStatus{Bouncer: "active"}, ""},
		{"niet aangemeld", CrowdSecStatus{Bouncer: "active", Bouncers: []CrowdSecBouncer{{Name: "cs-nginx-bouncer", Type: "crowdsec-nginx-bouncer", Valid: true}}}, "niet aangemeld"},
		{"lijst niet leesbaar", CrowdSecStatus{Bouncer: "active", Errors: []string{"cscli bouncers list: exit 1"}}, ""},
		{"nooit opgehaald", CrowdSecStatus{Bouncer: "active", Bouncers: []CrowdSecBouncer{fw("", time.Time{}, true)}}, "nog nooit"},
		{"stil", CrowdSecStatus{Bouncer: "active", Bouncers: []CrowdSecBouncer{fw("127.0.0.1", at.Add(-time.Hour), true)}}, "sinds 2026-12-13 15:00"},
		{"ingetrokken", CrowdSecStatus{Bouncer: "active", Bouncers: []CrowdSecBouncer{fw("127.0.0.1", at, false)}}, "ingetrokken"},
		{"LAPI elders", CrowdSecStatus{Bouncer: "active", Bouncers: []CrowdSecBouncer{fw("192.168.10.5", time.Time{}, true)}}, ""},
	} {
		got := tc.st.BouncerIdle(at)
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%s: %q", tc.name, got)
		}
	}
}
