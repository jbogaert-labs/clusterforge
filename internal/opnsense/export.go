package opnsense

// Wat andere plugins (firewall-vereisten, internal/netreqs) van de
// OPNsense-module gebruiken: lezen op de master en wijzigen via
// opnsense.change, met herstelpunt, terugdraaitimer en proeven.

import (
	"context"

	"github.com/google/uuid"
)

// Row is een rij uit een zoekopdracht van de OPNsense-API.
type Row struct {
	UUID string
	F    map[string]string
}

// SearchRows leest alle rijen van een zoekopdracht (zoals
// firewall/alias/searchItem) op de firewall id.
func (s *Service) SearchRows(ctx context.Context, id uuid.UUID, path string) ([]Row, error) {
	rows, err := s.searchRows(ctx, id, path)
	if err != nil {
		return nil, err
	}
	out := make([]Row, 0, len(rows))
	for _, r := range rows {
		out = append(out, Row(r))
	}
	return out, nil
}

// ReadNode is de firewall waarop ClusterForge leest: de master, of anders
// de eerste die klaar is; nil als er geen is.
func ReadNode(c Cluster) *Firewall { return readNodeOf(c) }
