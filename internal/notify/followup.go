package notify

import (
	"context"
	"slices"
)

// followUps are the messages about a monitoring problem that was reported
// before: it is over, or someone took it. They go to whoever heard about
// the problem: also to a channel that only wants critical messages, and
// not when the alarm itself was held back.
var followUps = map[string]bool{"monitor.problem_resolved": true, "monitor.group_resolved": true, "monitor.problem_acked": true}

// heard gives what happened to the alarms about ref: the channels they
// went to one by one, whether one was part of a bundle, and the outcome of
// the last one that was held back. known is false without any trace.
func (s *Service) heard(ctx context.Context, ref string) (channels []string, bundled bool, held string, known bool, err error) {
	rows, err := s.pool.Query(ctx, `SELECT outcome FROM notify_log WHERE ref = $1 AND NOT event = ANY($2) ORDER BY ts, id`, ref, followUpList)
	if err != nil {
		return nil, false, "", false, err
	}
	for rows.Next() {
		var o string
		if err := rows.Scan(&o); err != nil {
			rows.Close()
			return nil, false, "", false, err
		}
		known = true
		switch o {
		case OutcomeSent:
		case OutcomeBundled:
			bundled = true
		default:
			held = o
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, false, "", false, err
	}
	// Also a channel that did not accept the alarm: it gets the end then.
	rows, err = s.pool.Query(ctx, `SELECT DISTINCT channel_id FROM notify_deliveries WHERE ref = $1 AND NOT event = ANY($2)`, ref, followUpList)
	if err != nil {
		return nil, false, "", false, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, false, "", false, err
		}
		channels = append(channels, id)
	}
	return channels, bundled, held, known, rows.Err()
}

var followUpList = func() []string {
	var out []string
	for e := range followUps {
		out = append(out, e)
	}
	return out
}()

// followUp sends the message to the channels that heard about the problem.
// At night it only follows an alarm that came through at night too.
func (s *Service) followUp(ctx context.Context, st Settings, sec map[string]Secret, m Message) {
	channels, bundled, held, known, err := s.heard(ctx, m.Ref)
	if err != nil {
		s.log.Warn("notifications: reading earlier notifications", "err", err)
		known = false
	}
	if known && !bundled && len(channels) == 0 {
		if held == "" {
			held = OutcomeSent // no channel wanted the alarm either
		}
		s.logOutcome(ctx, m, held, 0)
		return
	}
	as := m
	if m.Was != "" {
		as.Level = m.Was
	}
	quiet := s.quiet(st.Rules) && as.Level != "critical"
	n, waiting := 0, 0
	for _, c := range st.Channels {
		switch {
		case m.Channels != nil && !slices.Contains(m.Channels, c.ID):
			continue
		case slices.Contains(channels, c.ID):
		case known && !bundled, m.Channels == nil && !c.wants(as):
			continue
		}
		if quiet && c.Quiet != "off" {
			waiting++
			continue
		}
		s.sendTo(ctx, c, sec, m)
		n++
	}
	if n == 0 && waiting > 0 {
		s.logOutcome(ctx, m, OutcomeQuiet, 0)
		return
	}
	s.logOutcome(ctx, m, OutcomeSent, n)
}
