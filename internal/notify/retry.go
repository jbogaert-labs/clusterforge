package notify

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// A message a channel did not accept (the ntfy server restarts, the
// internet connection drops) is sent again after 1, 2, 5, 10 and 30
// minutes. Without this, one bad moment loses an alarm for good.
var retryAfter = []time.Duration{time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 30 * time.Minute}

// retryBatch is how many messages one round sends again.
const retryBatch = 20

// keepForRetry stores a message a channel did not accept; false when that
// failed.
func (s *Service) keepForRetry(ctx context.Context, c Channel, m Message) bool {
	// The central notifications report their own ntfy trouble by mail, and
	// a test shows its result right away.
	if strings.HasPrefix(m.Event, "central.") || m.Event == "test" || m.Event == "monitor.alert_test" {
		return true
	}
	b, err := json.Marshal(m)
	if err == nil {
		now := s.Now()
		_, err = s.pool.Exec(ctx, `INSERT INTO notify_retries (channel_id, ref, event, message, first_at, next_at) VALUES ($1, $2, $3, $4, $5, $6)`,
			c.ID, retryRef(m), m.Event, b, now, now.Add(retryAfter[0]))
	}
	if err != nil {
		s.log.Warn("notifications: saving a failed notification", "err", err)
	}
	return err == nil
}

// retryRef names the problem a stored message is about.
func retryRef(m Message) string {
	if m.Ref != "" {
		return m.Ref
	}
	return m.Key
}

// dropRetries forgets the alarms of a problem that is over: the message
// about the end says enough, and an alarm after it would mislead.
func (s *Service) dropRetries(ctx context.Context, ref string) {
	if _, err := s.pool.Exec(ctx, `DELETE FROM notify_retries WHERE ref = $1`, ref); err != nil {
		s.log.Warn("meldingen: mislukte melding opruimen", "err", err)
	}
}

// retry sends the messages that are due again. With two servers each row
// goes to the one that claims it first.
func (s *Service) retry(ctx context.Context, st Settings) error {
	now := s.Now()
	// The claim moves next_at on, so a server that stops halfway loses
	// nothing.
	rows, err := s.pool.Query(ctx, `UPDATE notify_retries SET attempts = attempts + 1, next_at = $1::timestamptz + interval '1 minute'
		WHERE id IN (SELECT id FROM notify_retries WHERE next_at <= $1 ORDER BY id LIMIT $2 FOR UPDATE SKIP LOCKED)
		RETURNING id, channel_id, message, attempts, first_at`, now, retryBatch)
	if err != nil {
		return err
	}
	type item struct {
		id       int64
		channel  string
		message  []byte
		attempts int
		first    time.Time
	}
	var list []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.id, &it.channel, &it.message, &it.attempts, &it.first); err != nil {
			rows.Close()
			return err
		}
		list = append(list, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(list) == 0 {
		return err
	}
	slices.SortFunc(list, func(a, b item) int { return int(a.id - b.id) })
	sec, err := s.secrets(st)
	if err != nil {
		return err
	}
	drop := func(id int64) error {
		_, err := s.pool.Exec(ctx, `DELETE FROM notify_retries WHERE id = $1`, id)
		return err
	}
	// After one failure the rest of that channel waits too, so a server
	// that hangs does not hold up the round.
	down := map[string]bool{}
	for _, it := range list {
		i := slices.IndexFunc(st.Channels, func(c Channel) bool { return c.ID == it.channel })
		var m Message
		if i < 0 || json.Unmarshal(it.message, &m) != nil {
			if err := drop(it.id); err != nil {
				return err
			}
			continue
		}
		c := st.Channels[i]
		if !down[c.ID] {
			m.Body = "Vertraagd: dit bericht is van " + it.first.In(s.Loc).Format("15:04") + "; het kanaal nam het toen niet aan.\n" + m.Body
			if err := s.send(ctx, c, sec[c.ID], m, false); err == nil {
				if err := drop(it.id); err != nil {
					return err
				}
				continue
			}
			down[c.ID] = true
		}
		if it.attempts >= len(retryAfter) {
			s.log.Warn("notification permanently undelivered", "channel", c.Name, "title", m.Title, "attempts", it.attempts+1)
			if err := drop(it.id); err != nil {
				return err
			}
			continue
		}
		if _, err := s.pool.Exec(ctx, `UPDATE notify_retries SET next_at = $2 WHERE id = $1`, it.id, now.Add(retryAfter[it.attempts])); err != nil {
			return err
		}
	}
	return nil
}
