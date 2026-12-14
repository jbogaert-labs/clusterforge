package pvehost

import (
	"context"
	"testing"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// TestGuardUnlock: Slot vrijgeven kan alleen als de gast een slot heeft.
func TestGuardUnlock(t *testing.T) {
	s := &Service{}
	req := Request{Op: protocol.PVERun{Action: protocol.PVEUnlock, Type: "lxc", VMID: 101}}
	if err := s.guard(context.Background(), Host{}, protocol.PVEGuest{VMID: 101}, req); err == nil {
		t.Fatal("zonder slot moet het geweigerd worden")
	}
	if err := s.guard(context.Background(), Host{}, protocol.PVEGuest{VMID: 101, Lock: "backup"}, req); err != nil {
		t.Fatal(err)
	}
	if got := Describe(req.Op); got != "CT 101 slot vrijgeven" {
		t.Fatalf("Describe = %q", got)
	}
	if err := req.Op.Validate(); err != nil {
		t.Fatal(err)
	}
}
