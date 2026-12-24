// Package meldknoppen is the plugin meldknoppen: buttons in a notification
// on ntfy to acknowledge a problem of the monitoring, to keep its reminders
// quiet for an hour, or to start its remedy.
//
// A button makes the phone send a key to ClusterForge. Nobody is signed in
// there, so the key itself is the permission. It therefore names one action
// on one problem, is signed with a key derived from the master key, works
// once and for a limited time, and starts a remedy only when an
// administrator allowed that for the remedy.
package meldknoppen

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/locale"
	"github.com/Jonasz1996/clusterforge/internal/monitor"
	"github.com/Jonasz1996/clusterforge/internal/notify"
)

// Plugin is the key in the catalog of the plugins.
const Plugin = "meldknoppen"

// Path is where a button sends its key.
const Path = "/api/v1/notify/button"

// Purpose names the key that signs the buttons (secrets.Box.Derive).
const Purpose = "notification buttons"

const (
	// Valid is how long a button works after its notification was sent.
	Valid = 24 * time.Hour
	// SnoozeFor is how long the button "1 uur stil" keeps the reminders
	// of a problem quiet.
	SnoozeFor = time.Hour
	// MaxKey bounds what a button may send.
	MaxKey = 1024
	// maxChannel bounds the name of the channel in a key.
	maxChannel = 60
	// listDelay is how long after an alert of ClusterForge itself the
	// list of the monitoring may not have its problem yet: the alert goes
	// out at once, the list follows in the next round of the engine.
	listDelay = 2 * time.Minute
)

// The actions of a button.
const (
	opAck    = "ack"
	opSnooze = "snooze"
	opRemedy = "remedy"
)

// version is the first part of every key.
const version = "cf1"

// The texts on the buttons. The words are short and mean something else
// elsewhere in ClusterForge ("Herstellen" also restores a backup), so the
// catalog of translations has them with labelPrefix in front.
const labelPrefix = "Knop: "

var labels = map[string]string{
	opAck:    "Knop: Bevestigen",
	opSnooze: "Knop: 1 uur stil",
	opRemedy: "Knop: Herstellen",
}

// label gives the text on the button of an action, in the language of the
// server.
func label(op string) string { return labelIn(locale.Server(), op) }

// labelIn gives that text in a language; Dutch for one without the text.
func labelIn(lang, op string) string {
	nl := labels[op]
	if t := locale.Translate(lang, nl); t != nl {
		return t
	}
	return strings.TrimPrefix(nl, labelPrefix)
}

// ErrInvalid: this is not a key ClusterForge made, or the plugin is off.
var ErrInvalid = errors.New("deze knop is niet geldig")

// ErrExpired: the key was made too long ago.
var ErrExpired = errors.New("deze knop is verlopen; open ClusterForge")

// Refused: the key is good, and the action cannot be done now. Msg says why.
type Refused struct{ Msg string }

func (e *Refused) Error() string { return e.Msg }

// Result is what a pressed button did, in words.
type Result struct {
	Text string
}

// Monitor is what the buttons do in the monitoring.
type Monitor interface {
	Problem(ctx context.Context, id uuid.UUID) (monitor.Problem, error)
	CoreProblem(ctx context.Context, alertKey string, sent time.Time) (uuid.UUID, error)
	ProblemRemedy(ctx context.Context, problem uuid.UUID) (monitor.Remedy, error)
	AckProblem(ctx context.Context, actor events.Actor, userID *uuid.UUID, userName string, id uuid.UUID, message string, close bool) (monitor.Problem, error)
	SnoozeProblem(ctx context.Context, actor events.Actor, by string, id uuid.UUID, until time.Time) (monitor.Problem, error)
	StartRemedyByButton(ctx context.Context, problem uuid.UUID, by string) (monitor.RemedyRun, error)
}

// Service makes the buttons of a notification and does what a pressed
// button asks.
type Service struct {
	pool *pgxpool.Pool
	key  []byte
	mon  Monitor
	log  *slog.Logger

	// On says whether the plugin is on. Core says whether the alerts of
	// ClusterForge itself are problems in the list of the monitoring
	// (plugin kernproblemen); only then their notifications get buttons.
	On, Core func() bool
	// Link gives the address of ClusterForge as the phone reaches it,
	// without a path. Empty: no buttons.
	Link func(ctx context.Context) string
	Now  func() time.Time
}

// New makes the service. key signs the buttons; without one there are none.
func New(pool *pgxpool.Pool, key []byte, mon Monitor, log *slog.Logger) *Service {
	return &Service{pool: pool, key: key, mon: mon, log: log, Now: time.Now}
}

// claim is what a key says: one action on one problem.
type claim struct {
	Op string `json:"o"`
	// Problem is the id of the problem in the monitoring; Key is that of
	// the alert of ClusterForge behind it, when the notification went out
	// before the list had the problem.
	Problem string `json:"p,omitempty"`
	Key     string `json:"k,omitempty"`
	// Channel is the name of the channel the button was sent to, for the
	// logbook.
	Channel string `json:"c,omitempty"`
	Expires int64  `json:"e"`
	// ID is random: a button works once.
	ID string `json:"i"`
}

func (s *Service) on() bool { return s.On != nil && s.On() && len(s.key) > 0 }

func (s *Service) sign(data string) string {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte(data))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// token makes the key of a button.
func (s *Service) token(c claim) (string, error) {
	id := make([]byte, 12)
	if _, err := rand.Read(id); err != nil {
		return "", err
	}
	c.ID = base64.RawURLEncoding.EncodeToString(id)
	raw, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	data := version + "." + base64.RawURLEncoding.EncodeToString(raw)
	return data + "." + s.sign(data), nil
}

// parse reads a key and checks that ClusterForge made it.
func (s *Service) parse(token string) (claim, error) {
	if len(token) > MaxKey {
		return claim{}, ErrInvalid
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] != version {
		return claim{}, ErrInvalid
	}
	if !hmac.Equal([]byte(s.sign(parts[0]+"."+parts[1])), []byte(parts[2])) {
		return claim{}, ErrInvalid
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return claim{}, ErrInvalid
	}
	var c claim
	if err := json.Unmarshal(raw, &c); err != nil {
		return claim{}, ErrInvalid
	}
	if c.ID == "" || (c.Problem == "") == (c.Key == "") || !slices.Contains([]string{opAck, opSnooze, opRemedy}, c.Op) {
		return claim{}, ErrInvalid
	}
	return c, nil
}

// coreAlert says whether a message is an alert of ClusterForge itself that
// opens a problem with a fixed key.
func coreAlert(m notify.Message) bool {
	return m.Key != "" && (m.Event == "service.down" || slices.Contains(notify.ProblemActions, m.Event))
}

// Buttons gives the buttons of a message on a channel: nothing when the
// plugin is off, when the message is not about one open problem, or when
// ClusterForge has no address the phone can reach.
func (s *Service) Buttons(ctx context.Context, c notify.Channel, m notify.Message) []notify.Action {
	if !s.on() || m.Resolve || s.Link == nil {
		return nil
	}
	cl := claim{Channel: c.Name}
	if r := []rune(cl.Channel); len(r) > maxChannel {
		cl.Channel = string(r[:maxChannel])
	}
	var problem uuid.UUID
	switch {
	case m.Event == monitor.EventProblemOpened || m.Event == monitor.EventProblemEscalated:
		// The alert of a group is about several problems: no buttons.
		id, err := uuid.Parse(m.Ref)
		if err != nil {
			return nil
		}
		problem, cl.Problem = id, id.String()
	case s.Core != nil && s.Core() && coreAlert(m):
		cl.Key = m.Key
	default:
		return nil
	}
	base := strings.TrimRight(strings.TrimSpace(s.Link(ctx)), "/")
	if base == "" {
		return nil
	}
	cl.Expires = s.Now().Add(Valid).Unix()
	var out []notify.Action
	add := func(op string, clear bool) {
		cl.Op = op
		t, err := s.token(cl)
		if err != nil {
			s.log.Warn("notification buttons: making a key failed", "err", err)
			return
		}
		// A key that Press would refuse for its length gives no button.
		if len(t) > MaxKey {
			return
		}
		out = append(out, notify.Action{Label: label(op), URL: base + Path, Body: t, Clear: clear})
	}
	add(opAck, true)
	add(opSnooze, true)
	// The remedy only when an administrator allowed it for this remedy.
	if problem != uuid.Nil {
		if r, err := s.mon.ProblemRemedy(ctx, problem); err == nil && r.Button {
			add(opRemedy, false)
		}
	}
	return out
}

// Press does what the key of a pressed button asks. A button that was
// pressed before, or whose problem is over, is no error: there is nothing
// left to do, and the answer says so.
func (s *Service) Press(ctx context.Context, token string) (Result, error) {
	if !s.on() {
		return Result{}, ErrInvalid
	}
	cl, err := s.parse(strings.TrimSpace(token))
	if err != nil {
		return Result{}, err
	}
	now := s.Now()
	if now.Unix() >= cl.Expires {
		return Result{}, ErrExpired
	}
	var id uuid.UUID
	if cl.Problem != "" {
		if id, err = uuid.Parse(cl.Problem); err != nil {
			return Result{}, ErrInvalid
		}
	} else {
		// The same key alerts again when the same thing fails again, so
		// the problem of this button is the one of the time its alert went
		// out. A key keeps whole seconds: that was within the second that
		// starts at sent. A problem that was over before the end of that
		// second counts as an earlier one: asking to press again is better
		// than saying "solved" about something that just failed again.
		sent := time.Unix(cl.Expires, 0).Add(-Valid)
		id, err = s.mon.CoreProblem(ctx, cl.Key, sent.Add(time.Second))
		if errors.Is(err, monitor.ErrNotFound) {
			// A press right after the alert, before the list has the
			// problem, is asked to come again: said as a failure, so the
			// phone keeps the notification and its buttons.
			if now.Sub(sent) < listDelay {
				return Result{}, &Refused{"dit probleem staat nog niet in de lijst; probeer het zo opnieuw"}
			}
			return Result{Text: "Dit probleem is al voorbij."}, nil
		}
		if err != nil {
			return Result{}, err
		}
	}
	p, err := s.mon.Problem(ctx, id)
	if errors.Is(err, monitor.ErrNotFound) {
		return Result{Text: "Dit probleem bestaat niet meer."}, nil
	}
	if err != nil {
		return Result{}, err
	}
	if p.ResolvedAt != nil {
		return Result{Text: fmt.Sprintf("Al opgelost: %s", p.Name)}, nil
	}
	// Someone acknowledged it meanwhile: no reminder comes for it, so
	// there is nothing to acknowledge or to keep quiet, and nobody has to
	// hear a second time that it was acknowledged.
	if p.AcknowledgedAt != nil && cl.Op != opRemedy {
		return Result{Text: fmt.Sprintf("Al bevestigd: %s", p.Name)}, nil
	}
	first, err := s.use(ctx, cl)
	if err != nil {
		return Result{}, err
	}
	if !first {
		return Result{Text: "Deze knop is al gebruikt."}, nil
	}
	by := "knop in de melding"
	if cl.Channel != "" {
		by = fmt.Sprintf("knop in de melding (%s)", cl.Channel)
	}
	res, err := s.do(ctx, cl.Op, p, by, now)
	if err != nil {
		// Not done: the button may be pressed again.
		s.release(ctx, cl.ID)
	}
	return res, err
}

func (s *Service) do(ctx context.Context, op string, p monitor.Problem, by string, now time.Time) (Result, error) {
	switch op {
	case opAck:
		if _, err := s.mon.AckProblem(ctx, events.System(), nil, by, p.ID, "", false); err != nil {
			return Result{}, refused(err)
		}
		return Result{Text: fmt.Sprintf("Bevestigd: %s", p.Name)}, nil
	case opSnooze:
		if _, err := s.mon.SnoozeProblem(ctx, events.System(), by, p.ID, now.Add(SnoozeFor)); err != nil {
			return Result{}, refused(err)
		}
		return Result{Text: fmt.Sprintf("Herinneringen %d minuten stil: %s", int(SnoozeFor/time.Minute), p.Name)}, nil
	case opRemedy:
		run, err := s.mon.StartRemedyByButton(ctx, p.ID, by)
		if errors.Is(err, monitor.ErrNotFound) {
			return Result{}, &Refused{"dit probleem heeft geen herstel (meer)"}
		}
		if err != nil {
			return Result{}, refused(err)
		}
		return Result{Text: fmt.Sprintf("Herstel gestart: %s op %s", run.Command, run.HostName)}, nil
	}
	return Result{}, ErrInvalid
}

// refused turns what the monitoring says about the request into a refusal;
// any other error stays as it is.
func refused(err error) error {
	var busy *monitor.RemedyBusyError
	var bad *monitor.ValidationError
	switch {
	case errors.As(err, &busy):
		return &Refused{busy.Msg}
	case errors.As(err, &bad):
		return &Refused{bad.Error()}
	}
	return err
}

// use marks the button as pressed; false when it was pressed before.
func (s *Service) use(ctx context.Context, cl claim) (bool, error) {
	// What expired long ago can go: such a key no longer works anyway.
	if _, err := s.pool.Exec(ctx, `DELETE FROM notify_button_uses WHERE expires_at < now() - interval '1 day'`); err != nil {
		return false, err
	}
	tag, err := s.pool.Exec(ctx, `INSERT INTO notify_button_uses (id, expires_at) VALUES ($1, $2) ON CONFLICT (id) DO NOTHING`,
		cl.ID, time.Unix(cl.Expires, 0))
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

func (s *Service) release(ctx context.Context, id string) {
	if _, err := s.pool.Exec(context.WithoutCancel(ctx), `DELETE FROM notify_button_uses WHERE id = $1`, id); err != nil {
		s.log.Warn("notification buttons: releasing a button failed", "err", err)
	}
}
