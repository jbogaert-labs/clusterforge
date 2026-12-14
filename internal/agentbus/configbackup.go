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

// ConfigBackup stuurt een verzoek van de config-back-up (8/12) naar de agent van een node
// en wacht op het antwoord, tot ctx afloopt.
func (b *Bus) ConfigBackup(ctx context.Context, nodeID uuid.UUID, req protocol.ConfigBackupRequest) (protocol.ConfigBackupResponse, error) {
	if req.ID == "" {
		req.ID = uuid.NewString()
	}
	if req.Deadline.IsZero() {
		d, ok := ctx.Deadline()
		if !ok {
			d = time.Now().Add(protocol.ConfigBackupTimeout)
		}
		req.Deadline = d
	}
	body, err := json.Marshal(req)
	if err != nil {
		return protocol.ConfigBackupResponse{}, err
	}
	data, err := json.Marshal(protocol.Envelope{
		V: protocol.Version, ID: req.ID, Type: protocol.TypeConfigBackupRequest, TS: time.Now().UTC(), Body: body,
	})
	if err != nil {
		return protocol.ConfigBackupResponse{}, err
	}
	msg, err := b.nc.RequestWithContext(ctx, protocol.Subject(nodeID.String(), protocol.SubjectConfigBackup), data)
	switch {
	case errors.Is(err, nats.ErrNoResponders):
		return protocol.ConfigBackupResponse{}, ErrAgentOffline
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, nats.ErrTimeout):
		return protocol.ConfigBackupResponse{}, ErrNoAnswer
	case err != nil:
		return protocol.ConfigBackupResponse{}, err
	}
	var env protocol.Envelope
	if err := json.Unmarshal(msg.Data, &env); err != nil {
		return protocol.ConfigBackupResponse{}, fmt.Errorf("ongeldig antwoord van de agent: %w", err)
	}
	if env.Type != protocol.TypeConfigBackupResult {
		return protocol.ConfigBackupResponse{}, fmt.Errorf("onverwacht antwoord van de agent: %s", env.Type)
	}
	var res protocol.ConfigBackupResponse
	if err := json.Unmarshal(env.Body, &res); err != nil {
		return protocol.ConfigBackupResponse{}, fmt.Errorf("ongeldig antwoord van de agent: %w", err)
	}
	return res, nil
}
