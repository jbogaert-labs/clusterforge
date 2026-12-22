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

// WebFiles sends a web files request (plugin lookforge) to the agent of a
// node and waits for the answer, until ctx ends.
func (b *Bus) WebFiles(ctx context.Context, nodeID uuid.UUID, req protocol.WebFilesRequest) (protocol.WebFilesResponse, error) {
	if req.ID == "" {
		req.ID = uuid.NewString()
	}
	if req.Deadline.IsZero() {
		d, ok := ctx.Deadline()
		if !ok {
			d = time.Now().Add(protocol.WebFilesTimeout)
		}
		req.Deadline = d
	}
	body, err := json.Marshal(req)
	if err != nil {
		return protocol.WebFilesResponse{}, err
	}
	data, err := json.Marshal(protocol.Envelope{
		V: protocol.Version, ID: req.ID, Type: protocol.TypeWebFilesRequest, TS: time.Now().UTC(), Body: body,
	})
	if err != nil {
		return protocol.WebFilesResponse{}, err
	}
	msg, err := b.nc.RequestWithContext(ctx, protocol.Subject(nodeID.String(), protocol.SubjectWebFiles), data)
	switch {
	case errors.Is(err, nats.ErrNoResponders):
		return protocol.WebFilesResponse{}, ErrAgentOffline
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, nats.ErrTimeout):
		return protocol.WebFilesResponse{}, ErrNoAnswer
	case err != nil:
		return protocol.WebFilesResponse{}, err
	}
	var env protocol.Envelope
	if err := json.Unmarshal(msg.Data, &env); err != nil {
		return protocol.WebFilesResponse{}, fmt.Errorf("ongeldig antwoord van de agent: %w", err)
	}
	if env.Type != protocol.TypeWebFilesResult {
		return protocol.WebFilesResponse{}, fmt.Errorf("onverwacht antwoord van de agent: %s", env.Type)
	}
	var res protocol.WebFilesResponse
	if err := json.Unmarshal(env.Body, &res); err != nil {
		return protocol.WebFilesResponse{}, fmt.Errorf("ongeldig antwoord van de agent: %w", err)
	}
	return res, nil
}
