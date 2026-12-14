package agentbus

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func TestTooOldAgent(t *testing.T) {
	b := &Bus{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	old, cur := uuid.New(), uuid.New()
	b.noteProtocol(old, protocol.MinSupported-1)
	b.noteProtocol(cur, protocol.Version)
	var te *TooOldError
	if err := b.tooOld(old); !errors.As(err, &te) || !strings.HasPrefix(err.Error(), "update agent:") {
		t.Fatalf("oude agent: %v", err)
	}
	if err := b.tooOld(cur); err != nil {
		t.Fatalf("huidige agent: %v", err)
	}
	if err := b.tooOld(uuid.New()); err != nil {
		t.Fatalf("node zonder heartbeat: %v", err)
	}
	// Commando's weigeren, behalve bijwerken (dat gaat naar NATS en geeft
	// zonder verbinding een andere fout, maar niet TooOldError).
	if _, err := b.Command(context.Background(), old, protocol.Command{Action: protocol.CmdFactsCollect}); !errors.As(err, &te) {
		t.Fatalf("commando aan oude agent: %v", err)
	}
	func() {
		defer func() { _ = recover() }()
		_, err := b.Command(context.Background(), old, protocol.Command{Action: protocol.CmdAgentUpgrade})
		if errors.As(err, &te) {
			t.Fatal("bijwerken geweigerd")
		}
	}()
	// Het minimum hoger zetten.
	b.SetMinProtocol(protocol.Version + 5)
	if b.minProtocol() != protocol.Version+5 {
		t.Fatalf("min = %d", b.minProtocol())
	}
	b.SetMinProtocol(1)
	if b.minProtocol() != protocol.MinSupported {
		t.Fatalf("min onder MinSupported: %d", b.minProtocol())
	}
	if got := protocol.MinProtocol(""); got != protocol.MinSupported {
		t.Fatalf("MinProtocol leeg = %d", got)
	}
	if got := protocol.MinProtocol("9999"); got != protocol.Version {
		t.Fatalf("MinProtocol te hoog = %d", got)
	}
}
