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

// Items asks the agent of a node for the values of monitoring item keys
// (monitoring plan step 16) and waits for the answer, until ctx ends.
func (b *Bus) Items(ctx context.Context, nodeID uuid.UUID, req protocol.ItemsRequest) (protocol.ItemsResponse, error) {
	if req.ID == "" {
		req.ID = uuid.NewString()
	}
	if req.Deadline.IsZero() {
		d, ok := ctx.Deadline()
		if !ok {
			d = time.Now().Add(protocol.ItemsRequestTimeout)
		}
		req.Deadline = d
	}
	body, err := json.Marshal(req)
	if err != nil {
		return protocol.ItemsResponse{}, err
	}
	data, err := json.Marshal(protocol.Envelope{
		V: protocol.Version, ID: req.ID, Type: protocol.TypeItemsRequest, TS: time.Now().UTC(), Body: body,
	})
	if err != nil {
		return protocol.ItemsResponse{}, err
	}
	msg, err := b.nc.RequestWithContext(ctx, protocol.Subject(nodeID.String(), protocol.SubjectItems), data)
	switch {
	case errors.Is(err, nats.ErrNoResponders):
		return protocol.ItemsResponse{}, ErrAgentOffline
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, nats.ErrTimeout):
		return protocol.ItemsResponse{}, ErrNoAnswer
	case err != nil:
		return protocol.ItemsResponse{}, err
	}
	var env protocol.Envelope
	if err := json.Unmarshal(msg.Data, &env); err != nil {
		return protocol.ItemsResponse{}, fmt.Errorf("ongeldig antwoord van de agent: %w", err)
	}
	if env.Type != protocol.TypeItemsResult {
		return protocol.ItemsResponse{}, fmt.Errorf("onverwacht antwoord van de agent: %s", env.Type)
	}
	var res protocol.ItemsResponse
	if err := json.Unmarshal(env.Body, &res); err != nil {
		return protocol.ItemsResponse{}, fmt.Errorf("ongeldig antwoord van de agent: %w", err)
	}
	return res, nil
}
