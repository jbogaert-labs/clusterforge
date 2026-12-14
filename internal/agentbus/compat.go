package agentbus

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// TooOldError: de agent spreekt een protocol onder het minimum van de
// server. Error() begint met "update agent".
type TooOldError struct{ Have, Want int }

func (e *TooOldError) Error() string { return protocol.TooOldMessage(e.Have, e.Want) }

// compat onthoudt per node het protocol uit de laatste heartbeat, zodat de
// bus een te oude agent kan weigeren.
type compat struct {
	mu     sync.Mutex
	min    int
	proto  map[uuid.UUID]int
	warned map[uuid.UUID]time.Time
}

// SetMinProtocol zet het laagste protocol dat de bus aanvaardt
// (config.AgentMinProtocol). Standaard protocol.MinSupported.
func (b *Bus) SetMinProtocol(n int) {
	b.compat.mu.Lock()
	defer b.compat.mu.Unlock()
	b.compat.min = max(n, protocol.MinSupported)
}

func (b *Bus) minProtocol() int {
	if b.compat.min == 0 {
		return protocol.MinSupported
	}
	return b.compat.min
}

// noteProtocol onthoudt het protocol van een heartbeat. Is de agent te oud,
// dan schrijft het hoogstens één keer per uur per node een event en een
// waarschuwing in de log.
func (b *Bus) noteProtocol(nodeID uuid.UUID, p int) {
	b.compat.mu.Lock()
	if b.compat.proto == nil {
		b.compat.proto = map[uuid.UUID]int{}
		b.compat.warned = map[uuid.UUID]time.Time{}
	}
	b.compat.proto[nodeID] = p
	want := b.minProtocol()
	warn := false
	if p < want {
		if last, ok := b.compat.warned[nodeID]; !ok || time.Since(last) > time.Hour {
			b.compat.warned[nodeID] = time.Now()
			warn = true
		}
	} else {
		delete(b.compat.warned, nodeID)
	}
	b.compat.mu.Unlock()
	if !warn {
		return
	}
	msg := protocol.TooOldMessage(p, want)
	b.log.Warn("agent te oud, geweigerd", "node", nodeID, "protocol", p, "min", want)
	if b.ev == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		e := events.Event{
			Actor: events.System(), SubjectType: "node", SubjectID: nodeID.String(), Action: "node.agent_too_old",
			Payload: map[string]any{"protocol": p, "min_protocol": want, "message": msg},
		}
		if n, err := b.q.GetNode(ctx, nodeID); err == nil {
			e.ClusterID = n.Node.ClusterID
			e.Payload["hostname"] = n.Node.Hostname
		}
		if err := b.ev.Write(ctx, nil, e); err != nil {
			b.log.Warn("event schrijven mislukt", "err", err)
		}
	}()
}

// tooOld geeft een *TooOldError als de laatste heartbeat van de node een
// te oud protocol had. Een node zonder heartbeat sinds de start geldt niet
// als te oud.
func (b *Bus) tooOld(nodeID uuid.UUID) error {
	b.compat.mu.Lock()
	defer b.compat.mu.Unlock()
	p, ok := b.compat.proto[nodeID]
	if want := b.minProtocol(); ok && p < want {
		return &TooOldError{Have: p, Want: want}
	}
	return nil
}

// refuse antwoordt een te oude agent met de melding, als hij om een
// antwoord vroeg, en zegt of hij te oud is.
func (b *Bus) refuse(m *nats.Msg) bool {
	nodeID, _, err := envelopeOf(m)
	if err != nil {
		return false
	}
	terr := b.tooOld(nodeID)
	if terr == nil {
		return false
	}
	if m.Reply != "" {
		data, _ := json.Marshal(protocol.Ack{OK: false, Error: terr.Error()})
		_ = m.Respond(data)
	}
	return true
}
