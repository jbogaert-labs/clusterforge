package noderun

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/agentbus"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// fakeAgent starts a run it already knows only once, like the real agent.
type fakeAgent struct {
	starts  map[string]int
	offline bool
	refuse  string
	onStart func() error // after the start: a lost answer
}

func (a *fakeAgent) Run(_ context.Context, _ uuid.UUID, req protocol.RunRequest) (protocol.RunResponse, error) {
	if a.offline {
		return protocol.RunResponse{}, agentbus.ErrAgentOffline
	}
	if a.refuse != "" {
		return protocol.RunResponse{Error: a.refuse}, nil
	}
	if req.Op == protocol.RunStart {
		a.starts[req.Spec.ID]++
		if a.onStart != nil {
			if err := a.onStart(); err != nil {
				return protocol.RunResponse{}, err
			}
		}
	}
	return protocol.RunResponse{Status: &protocol.RunStatus{State: protocol.RunOK}}, nil
}

type fakeLog struct{}

func (fakeLog) Logf(string, ...any)         {}
func (fakeLog) Flush(context.Context) error { return nil }

type fakeState struct {
	raw  []byte
	fail func() error
}

func (s *fakeState) State(v any) bool {
	return s.raw != nil && json.Unmarshal(s.raw, v) == nil
}

func (s *fakeState) SetState(_ context.Context, v any) error {
	if s.fail != nil {
		if err := s.fail(); err != nil {
			return err
		}
	}
	s.raw, _ = json.Marshal(v)
	return nil
}

// The server is lost right after the agent got the run: the resumed task
// goes on with that run and does not start a second one.
func TestResumeAfterLostStart(t *testing.T) {
	lost := errors.New("answer lost")
	a := &fakeAgent{starts: map[string]int{}, onStart: func() error { return lost }}
	st := &fakeState{}
	r := &Runner{Bus: a, Poll: time.Millisecond}
	if _, err := r.DoWith(context.Background(), fakeLog{}, st, uuid.New(), protocol.RunSpec{ID: "one"}); !errors.Is(err, lost) {
		t.Fatal(err)
	}
	a.onStart = nil
	res, err := r.DoWith(context.Background(), fakeLog{}, st, uuid.New(), protocol.RunSpec{ID: "two"})
	if err != nil || res.State != protocol.RunOK {
		t.Fatalf("%+v %v", res, err)
	}
	if a.starts["one"] != 2 || a.starts["two"] != 0 {
		t.Fatalf("starts: %v", a.starts)
	}
}

// Nothing is started when the run could not be written down first.
func TestNoStartWithoutState(t *testing.T) {
	a := &fakeAgent{starts: map[string]int{}}
	st := &fakeState{fail: func() error { return errors.New("no database") }}
	r := &Runner{Bus: a}
	if _, err := r.DoWith(context.Background(), fakeLog{}, st, uuid.New(), protocol.RunSpec{ID: "one"}); err == nil || len(a.starts) != 0 {
		t.Fatalf("%v, starts %v", err, a.starts)
	}
}

// A run that never got to the agent, or was refused, leaves nothing behind:
// the next attempt uses its own run.
func TestRetryAfterRefusedStart(t *testing.T) {
	for name, a := range map[string]*fakeAgent{
		"offline": {starts: map[string]int{}, offline: true},
		"refused": {starts: map[string]int{}, refuse: "no"},
	} {
		st := &fakeState{}
		r := &Runner{Bus: a, Poll: time.Millisecond, Offline: 5 * time.Millisecond, ConnectPoll: time.Millisecond}
		if _, err := r.DoWith(context.Background(), fakeLog{}, st, uuid.New(), protocol.RunSpec{ID: "one"}); err == nil {
			t.Fatalf("%s: no error", name)
		}
		a.offline, a.refuse = false, ""
		if _, err := r.DoWith(context.Background(), fakeLog{}, st, uuid.New(), protocol.RunSpec{ID: "two"}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if a.starts["one"] != 0 || a.starts["two"] != 1 {
			t.Fatalf("%s: starts %v", name, a.starts)
		}
	}
}
