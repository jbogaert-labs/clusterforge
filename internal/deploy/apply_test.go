package deploy

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/agentbus"
	"github.com/Jonasz1996/clusterforge/internal/templates"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// applyBus is een node met één bestand per pad: schrijven verandert alleen de
// eerste keer iets, zoals bij een echte agent.
type applyBus struct {
	files map[string]string
	calls []string
	// answer beslist over een stap na het uitvoeren; nil is gewoon gelukt.
	answer func(call string) error
	// stale zegt of de controle (unless) een oude configuratie ziet.
	stale func() bool
	// active: de service draait al, dus state started start hem niet.
	active bool
}

func (b *applyBus) Command(_ context.Context, _ uuid.UUID, cmd protocol.Command) (protocol.Result, error) {
	s := cmd.Steps[0]
	sr := protocol.StepResult{}
	call := ""
	switch {
	case s.File != nil:
		call = "file " + s.File.Path
		sr.Changed = b.files[s.File.Path] != s.File.Content
		b.files[s.File.Path] = s.File.Content
	case s.Service != nil && s.Service.State == "started" && b.active:
		call = "enable " + s.Service.Name
		sr.Changed, sr.Output = true, []string{"systemctl enable " + s.Service.Name}
	case s.Service != nil:
		call = s.Service.State + " " + s.Service.Name
		sr.Changed = true
		sr.Output = []string{"systemctl " + map[string]string{"started": "start", "restarted": "restart"}[s.Service.State] + " " + s.Service.Name}
	case s.Command != nil:
		call = "command " + s.Command.Run
		sr.Changed = b.stale != nil && b.stale()
	}
	b.calls = append(b.calls, call)
	if b.answer != nil {
		if err := b.answer(call); err != nil {
			if errors.Is(err, agentbus.ErrNoAnswer) {
				return protocol.Result{}, err
			}
			sr.Error = err.Error()
			return protocol.Result{Error: err.Error(), Steps: []protocol.StepResult{sr}}, nil
		}
	}
	return protocol.Result{OK: true, Steps: []protocol.StepResult{sr}}, nil
}

func keySteps() []templates.Step {
	restart := []protocol.ServiceStep{{Name: "store", State: "restarted"}}
	return []templates.Step{
		{Step: protocol.Step{File: &protocol.FileStep{Path: "/etc/store/key", Content: "nieuw"}}, Title: "sleutel", Notify: restart},
		{Step: protocol.Step{Command: &protocol.CommandStep{Run: "later"}}, Title: "later"},
	}
}

func applyOpts(pending *[]protocol.ServiceStep) ApplyOptions {
	return ApplyOptions{CommandID: "x", Retry: time.Millisecond, Logf: func(string, ...any) {}, Pending: slices.Clone(*pending),
		SavePending: func(l []protocol.ServiceStep) error { *pending = slices.Clone(l); return nil }}
}

// TestApplyKeepsRestartAfterFailure (storing 22/12): een nieuwe sleutel stond
// op de node, een latere stap faalde, en bij de volgende poging was het
// bestand ongewijzigd. De herstart viel weg en de taak eindigde groen.
func TestApplyKeepsRestartAfterFailure(t *testing.T) {
	b := &applyBus{files: map[string]string{}}
	var pending []protocol.ServiceStep
	b.answer = func(call string) error {
		if call == "command later" {
			return errors.New("kapot")
		}
		return nil
	}
	if _, err := ApplySteps(context.Background(), b, applyOpts(&pending), keySteps()); err == nil {
		t.Fatal("de mislukte stap telt niet")
	}
	if len(pending) != 1 || pending[0].Name != "store" {
		t.Fatalf("te doen na de fout: %+v", pending)
	}
	b.answer, b.calls = nil, nil
	if _, err := ApplySteps(context.Background(), b, applyOpts(&pending), keySteps()); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(b.calls, "restarted store") || len(pending) != 0 {
		t.Fatalf("tweede poging: %v, te doen %+v", b.calls, pending)
	}
	// Daarna is er niets meer te doen.
	b.calls = nil
	if _, err := ApplySteps(context.Background(), b, applyOpts(&pending), keySteps()); err != nil || slices.Contains(b.calls, "restarted store") {
		t.Fatalf("derde poging: %v %v", err, b.calls)
	}
}

// TestApplyKeepsFailedRestart: mislukt de herstart zelf, dan probeert de
// volgende poging hem opnieuw.
func TestApplyKeepsFailedRestart(t *testing.T) {
	b := &applyBus{files: map[string]string{}, answer: func(call string) error {
		if call == "restarted store" {
			return errors.New("signal: killed")
		}
		return nil
	}}
	var pending []protocol.ServiceStep
	if _, err := ApplySteps(context.Background(), b, applyOpts(&pending), keySteps()); err == nil || len(pending) != 1 {
		t.Fatalf("mislukte herstart: %v %+v", err, pending)
	}
}

// TestApplyRestartsAfterLostAnswer: de agent schreef het bestand, maar zijn
// antwoord kwam niet aan. De herhaling ziet geen wijziging meer.
func TestApplyRestartsAfterLostAnswer(t *testing.T) {
	lost := false
	b := &applyBus{files: map[string]string{}, answer: func(call string) error {
		if strings.HasPrefix(call, "file ") && !lost {
			lost = true
			return agentbus.ErrNoAnswer
		}
		return nil
	}}
	var pending []protocol.ServiceStep
	if _, err := ApplySteps(context.Background(), b, applyOpts(&pending), keySteps()); err != nil || !slices.Contains(b.calls, "restarted store") {
		t.Fatalf("na een verloren antwoord: %v %v", err, b.calls)
	}
}

// TestApplyEnableIsNoStart: een service die al draaide en alleen enabled
// werd, las de nieuwe configuratie niet; de herstart blijft nodig.
func TestApplyEnableIsNoStart(t *testing.T) {
	steps := append(keySteps(), templates.Step{Step: protocol.Step{Service: &protocol.ServiceStep{Name: "store", State: "started"}}, Title: "service"})
	for _, active := range []bool{true, false} {
		b := &applyBus{files: map[string]string{}, active: active}
		var pending []protocol.ServiceStep
		if _, err := ApplySteps(context.Background(), b, applyOpts(&pending), steps); err != nil {
			t.Fatal(err)
		}
		if got := slices.Contains(b.calls, "restarted store"); got != active {
			t.Errorf("draaide al %v: herstart %v (%v)", active, got, b.calls)
		}
	}
}

// TestApplyVerifies: een stap met verifies loopt na alle andere, neemt de
// herstart over en maakt de taak rood als de service niet bijgewerkt is.
func TestApplyVerifies(t *testing.T) {
	steps := append([]templates.Step{{Step: protocol.Step{Command: &protocol.CommandStep{Run: "controle"}}, Title: "controle", Verifies: []string{"store"}}}, keySteps()...)
	b := &applyBus{files: map[string]string{}}
	var pending []protocol.ServiceStep
	if _, err := ApplySteps(context.Background(), b, applyOpts(&pending), steps); err != nil {
		t.Fatal(err)
	}
	if want := []string{"file /etc/store/key", "command later", "command controle"}; !slices.Equal(b.calls, want) {
		t.Fatalf("volgorde: %v", b.calls)
	}
	// Het bestand staat er al; alleen de controle ziet dat de service niet
	// herstart is.
	b.answer = func(call string) error {
		if call == "command controle" {
			return errors.New("draait nog op de oude configuratie")
		}
		return nil
	}
	if _, err := ApplySteps(context.Background(), b, applyOpts(&pending), steps); err == nil || !strings.Contains(err.Error(), "oude configuratie") {
		t.Fatalf("de taak eindigt groen zonder herstart: %v", err)
	}
}

func (*applyBus) Disconnect(string) {}
