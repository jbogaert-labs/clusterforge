package selfhost

import (
	"context"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// EventServerBehind: this server is older than the schema of its database.
const EventServerBehind = "clusterforge.server_behind"

// Behind says that a newer server migrated the database this one runs on:
// a node that missed an update took over, or somebody went back a version.
// Schema is the newest migration in the database, Known that of this server.
type Behind struct {
	Schema, Known int64
}

// SchemaBehind gives the outcome of the last check; nil when this server is
// not behind.
func (s *Service) SchemaBehind() *Behind { return s.behind.Load() }

// CheckSchema compares this server with the schema of its database.
func (s *Service) CheckSchema(ctx context.Context) (*Behind, error) {
	schema, known, err := store.SchemaAhead(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	var b *Behind
	if schema > known {
		b = &Behind{Schema: schema, Known: known}
	}
	s.behind.Store(b)
	return b, nil
}

// WatchSchema checks every period, and reports once when this server is
// behind in two checks in a row: during an update the old server still runs
// for a moment after the new one migrated the database.
func (s *Service) WatchSchema(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	was, reported := false, false
	for {
		b, err := s.CheckSchema(ctx)
		if err != nil && ctx.Err() == nil {
			s.log.Debug("comparing the server with the database schema failed", "err", err)
		}
		if err == nil {
			if b != nil && was && !reported {
				reported = s.reportBehind(ctx, *b) == nil
			}
			was = b != nil
			reported = reported && was
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Service) reportBehind(ctx context.Context, b Behind) error {
	s.log.Error("this server is older than the database schema: update it to the version of the other nodes", "schema", b.Schema, "known", b.Known)
	return s.ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "server", SubjectID: "clusterforge", Action: EventServerBehind,
		Payload: map[string]any{"version": s.Version, "schema": b.Schema, "known": b.Known}})
}
