package notify

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

// The outbox (notify_outbox) holds the messages of a round until each was
// handled: sent, kept for another try, or held back on purpose. Without it
// a server that stopped, or lost the database, between moving the event
// cursor and sending would lose those messages for good.

// claimFor is how long a message stays with the server that is sending it
// after its last sign of life; claimBeat is how often it gives one.
const (
	claimFor  = "3 minutes"
	claimBeat = 30 * time.Second
)

// queue saves messages to be sent.
func queue(ctx context.Context, db store.DBTX, msgs []Message) error {
	if len(msgs) == 0 {
		return nil
	}
	refs, bodies := make([]string, 0, len(msgs)), make([]string, 0, len(msgs))
	for _, m := range msgs {
		b, err := json.Marshal(m)
		if err != nil {
			return err
		}
		refs, bodies = append(refs, retryRef(m)), append(bodies, string(b))
	}
	_, err := db.Exec(ctx, `INSERT INTO notify_outbox (ref, message)
		SELECT ref, message::jsonb FROM unnest($1::text[], $2::text[]) WITH ORDINALITY AS x (ref, message, n) ORDER BY n`, refs, bodies)
	return err
}

// queued saves messages that did not come from the events and gives those
// it could not save, to send right away.
func (s *Service) queued(ctx context.Context, msgs []Message) []Message {
	if err := queue(ctx, s.pool, msgs); err != nil {
		s.log.Warn("notifications: saving the messages of a round failed", "err", err)
		return msgs
	}
	return nil
}

// claim takes the messages that wait, oldest first, also those of a server
// that stopped while it was sending them.
func (s *Service) claim(ctx context.Context) ([]Message, error) {
	// Handled before, but the database did not take it then.
	if len(s.handled) > 0 {
		if _, err := s.pool.Exec(ctx, `DELETE FROM notify_outbox WHERE id = ANY($1)`, s.handled); err != nil {
			return nil, err
		}
		s.handled = nil
	}
	rows, err := s.pool.Query(ctx, `WITH due AS (
			SELECT id, claimed_at IS NOT NULL AS again FROM notify_outbox
			WHERE claimed_at IS NULL OR claimed_at < now() - interval '`+claimFor+`' ORDER BY id LIMIT $1 FOR UPDATE SKIP LOCKED)
		UPDATE notify_outbox o SET claimed_at = now() FROM due WHERE o.id = due.id RETURNING o.id, o.message, due.again`, maxEventsPerRound)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var id int64
		var b []byte
		var again bool
		if err := rows.Scan(&id, &b, &again); err != nil {
			return nil, err
		}
		var m Message
		if err := json.Unmarshal(b, &m); err != nil {
			s.log.Error("notifications: unreadable message dropped", "id", id, "err", err)
			s.handled = append(s.handled, id)
			continue
		}
		m.outbox, m.Redelivered = id, again
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b Message) int { return int(a.outbox - b.outbox) })
	return out, rows.Err()
}

// keepClaim keeps the messages with this server until stop is called; many
// messages to a channel that does not answer can take a while.
func (s *Service) keepClaim(ctx context.Context, msgs []Message) (stop func()) {
	ids := outboxIDs(msgs)
	if len(ids) == 0 {
		return func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(claimBeat)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			if _, err := s.pool.Exec(ctx, `UPDATE notify_outbox SET claimed_at = now() WHERE id = ANY($1)`, ids); err != nil && ctx.Err() == nil {
				s.log.Warn("notifications: keeping the messages of a round failed", "err", err)
			}
		}
	}()
	return func() { cancel(); <-done }
}

func outboxIDs(msgs []Message) []int64 {
	var ids []int64
	for _, m := range msgs {
		if m.outbox != 0 {
			ids = append(ids, m.outbox)
		}
	}
	return ids
}

// settle takes a handled message out of the outbox.
func (s *Service) settle(ctx context.Context, m Message) {
	if m.outbox == 0 {
		return
	}
	// Also when the server is stopping: this one did go out.
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, err := s.pool.Exec(c, `DELETE FROM notify_outbox WHERE id = $1`, m.outbox); err != nil {
		s.log.Warn("notifications: marking a message as handled failed", "err", err)
		s.handled = append(s.handled, m.outbox)
	}
}

// dropQueued forgets the alarms about ref that wait outside this round
// (batch): the message about the end, m, says enough.
func (s *Service) dropQueued(ctx context.Context, ref string, m Message, batch []int64) {
	if m.outbox == 0 {
		return
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM notify_outbox WHERE ref = $1 AND id < $2 AND NOT id = ANY($3)`, ref, m.outbox, batch); err != nil {
		s.log.Warn("notifications: dropping an alarm that is over failed", "err", err)
	}
}
