package agentbus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Watch asks the agent of a node about its outside watch on ClusterForge and
// waits for the answer, until ctx ends.
func (b *Bus) Watch(ctx context.Context, nodeID uuid.UUID, req protocol.WatchRequest) (protocol.WatchResponse, error) {
	if req.ID == "" {
		req.ID = uuid.NewString()
	}
	if req.Deadline.IsZero() {
		d, ok := ctx.Deadline()
		if !ok {
			d = time.Now().Add(30 * time.Second)
		}
		req.Deadline = d
	}
	body, err := json.Marshal(req)
	if err != nil {
		return protocol.WatchResponse{}, err
	}
	data, err := json.Marshal(protocol.Envelope{
		V: protocol.Version, ID: req.ID, Type: protocol.TypeWatchRequest, TS: time.Now().UTC(), Body: body,
	})
	if err != nil {
		return protocol.WatchResponse{}, err
	}
	msg, err := b.nc.RequestWithContext(ctx, protocol.Subject(nodeID.String(), protocol.SubjectWatch), data)
	switch {
	case errors.Is(err, nats.ErrNoResponders):
		return protocol.WatchResponse{}, ErrAgentOffline
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, nats.ErrTimeout):
		return protocol.WatchResponse{}, ErrNoAnswer
	case err != nil:
		return protocol.WatchResponse{}, err
	}
	var env protocol.Envelope
	if err := json.Unmarshal(msg.Data, &env); err != nil {
		return protocol.WatchResponse{}, fmt.Errorf("ongeldig antwoord van de agent: %w", err)
	}
	if env.Type != protocol.TypeWatchResult {
		return protocol.WatchResponse{}, fmt.Errorf("onverwacht antwoord van de agent: %s", env.Type)
	}
	var res protocol.WatchResponse
	if err := json.Unmarshal(env.Body, &res); err != nil {
		return protocol.WatchResponse{}, fmt.Errorf("ongeldig antwoord van de agent: %w", err)
	}
	return res, nil
}
