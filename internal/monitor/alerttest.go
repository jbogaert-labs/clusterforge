package monitor

import (
	"context"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/google/uuid"
)

// A test alarm goes the way a real alarm goes: an event that the
// notifications pick up and send to the channels of an alert action. The
// outcome (sent, held in quiet hours, muted, limited) and every delivery
// carry a reference, so the page can show whether it arrived; the same
// works for a real problem by its id.

const EventAlertTest = "monitor.alert_test"

// AlertTest is a test alarm that was sent off.
type AlertTest struct {
	Ref    string    `json:"ref"`
	Action string    `json:"action"`
	At     time.Time `json:"at"`
	// AllChannels: the action sends to every channel.
	AllChannels bool     `json:"all_channels"`
	Channels    []string `json:"channels"`
}

// SendAlertTest sends a test alarm through the channels of every step of
// an action.
func (s *Service) SendAlertTest(ctx context.Context, actor events.Actor, actionID uuid.UUID) (AlertTest, error) {
	a, err := s.action(ctx, actionID)
	if err != nil {
		return AlertTest{}, err
	}
	if s.ev == nil {
		return AlertTest{}, invalid("meldingen zijn niet beschikbaar")
	}
	var r route
	for _, st := range a.Steps {
		r.add(st.Channels)
	}
	if len(a.Steps) == 0 {
		r.all = true
	}
	out := AlertTest{Ref: "test:" + uuid.NewString(), Action: a.Name, At: time.Now(), AllChannels: r.all, Channels: []string{}}
	payload := map[string]any{"notify": true, "ref": out.Ref, "action": a.Name, "name": "Testalarm", "severity": 3}
	if !r.all {
		out.Channels = r.channels
		payload["channels"] = r.channels
	}
	if err := s.ev.Write(ctx, nil, events.Event{Actor: actor, SubjectType: "mon_action", SubjectID: a.ID.String(),
		Action: EventAlertTest, Payload: payload}); err != nil {
		return AlertTest{}, err
	}
	return out, nil
}

// AlertOutcome is what the notifications did with an alarm.
type AlertOutcome struct {
	At       time.Time `json:"at"`
	Outcome  string    `json:"outcome"`
	Channels int       `json:"channels"`
	Title    string    `json:"title"`
}

// AlertDelivery is one delivery to a channel.
type AlertDelivery struct {
	At      time.Time `json:"at"`
	Channel string    `json:"channel"`
	Kind    string    `json:"kind"`
	OK      bool      `json:"ok"`
}

// AlertDeliveries is the outcome and the deliveries of an alarm.
type AlertDeliveries struct {
	Ref        string          `json:"ref"`
	Outcomes   []AlertOutcome  `json:"outcomes"`
	Deliveries []AlertDelivery `json:"deliveries"`
}

// AlertDeliveriesFor gives what happened to the alarms with ref: a test
// alarm or a problem id.
func (s *Service) AlertDeliveriesFor(ctx context.Context, ref string) (AlertDeliveries, error) {
	out := AlertDeliveries{Ref: ref, Outcomes: []AlertOutcome{}, Deliveries: []AlertDelivery{}}
	if ref == "" || len(ref) > 64 {
		return out, invalid("ongeldige verwijzing")
	}
	rows, err := s.pool.Query(ctx, `SELECT ts, outcome, channels, title FROM notify_log WHERE ref = $1 ORDER BY ts LIMIT 200`, ref)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var o AlertOutcome
		if err := rows.Scan(&o.At, &o.Outcome, &o.Channels, &o.Title); err != nil {
			rows.Close()
			return out, err
		}
		out.Outcomes = append(out.Outcomes, o)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	rows, err = s.pool.Query(ctx, `SELECT ts, channel, kind, ok FROM notify_deliveries WHERE ref = $1 ORDER BY ts LIMIT 200`, ref)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var d AlertDelivery
		if err := rows.Scan(&d.At, &d.Channel, &d.Kind, &d.OK); err != nil {
			return out, err
		}
		out.Deliveries = append(out.Deliveries, d)
	}
	return out, rows.Err()
}
