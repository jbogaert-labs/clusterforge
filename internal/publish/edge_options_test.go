package publish

import (
	"strings"
	"testing"
)

// The CrowdSec edge block and the NPM options block live side by side in
// Advanced: turning one on or off leaves the other in place.
func TestEdgeAndOptionsTogether(t *testing.T) {
	own := "client_max_body_size 5m;"
	adv := withOptions(withEdge(own, true), HostOptions{Gzip: true})
	if !HasEdgeBlock(adv) || !strings.Contains(adv, optionsBegin) || !strings.Contains(adv, own) {
		t.Fatalf("both on:\n%s", adv)
	}
	off := withEdge(adv, false)
	if HasEdgeBlock(off) || !strings.Contains(off, optionsBegin) || !strings.Contains(off, own) {
		t.Fatalf("edge off:\n%s", off)
	}
	noOpt := withOptions(adv, HostOptions{})
	if !HasEdgeBlock(noOpt) || strings.Contains(noOpt, optionsBegin) {
		t.Fatalf("options off:\n%s", noOpt)
	}
	if got := ownAdvanced(adv); got != own {
		t.Fatalf("own Advanced = %q", got)
	}
}
