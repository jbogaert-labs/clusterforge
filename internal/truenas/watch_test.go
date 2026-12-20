package truenas

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
	"github.com/google/uuid"
)

// methodBus answers TrueNAS API calls from a map; a missing method fails
// the way TrueNAS does when the method does not exist.
type methodBus struct {
	answers map[string]string
	asked   []string
}

func (b *methodBus) Run(context.Context, uuid.UUID, protocol.RunRequest) (protocol.RunResponse, error) {
	return protocol.RunResponse{}, nil
}

func (b *methodBus) PVE(_ context.Context, _ uuid.UUID, req protocol.PVERequest) (protocol.PVEResponse, error) {
	b.asked = append(b.asked, req.Path)
	if a, ok := b.answers[req.Path]; ok {
		return protocol.PVEResponse{Data: json.RawMessage(a)}, nil
	}
	return protocol.PVEResponse{Error: "Method does not exist"}, nil
}

func TestUpdateAvailable(t *testing.T) {
	for _, tc := range []struct {
		name      string
		answers   map[string]string
		want      string
		askedOnly bool // only update.status was asked
	}{
		{"TrueNAS 27 with update", map[string]string{"update.status": `{"status":{"current_version":{"version":"27.0.0"},"new_version":{"version":"27.0.1"}}}`}, "27.0.1", true},
		{"TrueNAS 27 up to date", map[string]string{"update.status": `{"status":{"current_version":{"version":"27.0.1"},"new_version":null}}`}, "", true},
		{"TrueNAS 25.04 with update", map[string]string{"update.check_available": `{"status":"AVAILABLE","version":"25.04.2"}`}, "25.04.2", false},
		{"TrueNAS 25.04 up to date", map[string]string{"update.check_available": `{"status":"UNAVAILABLE"}`}, "", false},
		{"no answer", nil, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &methodBus{answers: tc.answers}
			s := &Service{bus: b}
			if got := s.updateAvailable(context.Background(), Server{NodeID: uuid.New()}); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			if tc.askedOnly && len(b.asked) != 1 {
				t.Fatalf("asked %v, want only update.status", b.asked)
			}
			if b.asked[0] != "update.status" {
				t.Fatalf("asked %v first, want update.status", b.asked)
			}
		})
	}
}
