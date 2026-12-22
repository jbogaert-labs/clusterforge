package deploy

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/templates"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// startBus antwoordt op de commando's van firstStart met answer.
type startBus struct {
	ids    map[string]bool
	calls  []string
	names  map[uuid.UUID]string
	answer func(node, run string, n int) (string, string)
}

func (b *startBus) Disconnect(string) {}
func (b *startBus) Command(_ context.Context, id uuid.UUID, cmd protocol.Command) (protocol.Result, error) {
	if b.ids[cmd.ID] {
		return protocol.Result{}, fmt.Errorf("id %s twee keer", cmd.ID)
	}
	b.ids[cmd.ID] = true
	run := cmd.Steps[0].Command.Run
	b.calls = append(b.calls, b.names[id]+" "+run)
	out, fail := b.answer(b.names[id], run, len(b.calls))
	sr := protocol.StepResult{Error: fail}
	if out != "" {
		sr.Output = []string{out}
	}
	return protocol.Result{OK: fail == "", Error: fail, Steps: []protocol.StepResult{sr}}, nil
}

// TestFirstStart: een verse uitrol meldt pas geslaagd als de app antwoordt.
func TestFirstStart(t *testing.T) {
	nodes := []plannedNode{{ID: uuid.New(), Hostname: "cam", Role: "camera"}, {ID: uuid.New(), Hostname: "n1", Role: "node"}, {ID: uuid.New(), Hostname: "n2", Role: "node"}}
	f := &templates.FirstStart{Role: "node", Hold: "mag", Run: "start", Ready: "klaar", WithinMinutes: 1}
	do := func(ctx context.Context, answer func(node, run string, n int) (string, string)) (*startBus, string, error) {
		b := &startBus{ids: map[string]bool{}, names: map[uuid.UUID]string{}, answer: answer}
		for _, n := range nodes {
			b.names[n.ID] = n.Hostname
		}
		var log []string
		err := firstStart(ctx, b, f, nodes, "job", time.Millisecond, func(s string, a ...any) { log = append(log, fmt.Sprintf(s, a...)) }, func() {})
		return b, strings.Join(log, "\n"), err
	}

	b, log, err := do(t.Context(), func(_, run string, n int) (string, string) {
		if run == "klaar" && n < 6 {
			return "http 000", "exit status 1"
		}
		return "", ""
	})
	if want := "n1 mag,n2 mag,n1 start,n1 klaar,n1 klaar,n1 klaar"; err != nil || strings.Join(b.calls, ",") != want {
		t.Fatalf("%v: %v", err, b.calls)
	}
	if strings.Count(log, "http 000") != 1 || !strings.Contains(log, "de app antwoordt na") {
		t.Errorf("logboek:\n%s", log)
	}

	// Een bestaande installatie op een van de nodes: niets starten.
	b, log, err = do(t.Context(), func(node, _ string, _ int) (string, string) {
		if node == "n2" {
			return "hier staat een single", ""
		}
		return "", ""
	})
	if err != nil || len(b.calls) != 2 || !strings.Contains(log, "n2: hier staat een single") || !strings.Contains(log, "niet vanzelf gestart") {
		t.Errorf("met een single: %v %v\n%s", err, b.calls, log)
	}

	if _, _, err = do(t.Context(), func(_, run string, _ int) (string, string) {
		if run == "start" {
			return "FOUT: niet gemount", "exit status 1"
		}
		return "", ""
	}); err == nil || !strings.Contains(err.Error(), "de app starten op n1") {
		t.Errorf("start mislukt: %v", err)
	}

	// De app komt nooit: de uitrol mislukt.
	f.WithinMinutes = 0
	if _, _, err = do(t.Context(), func(_, run string, _ int) (string, string) {
		if run == "klaar" {
			return "http 502", "exit status 1"
		}
		return "", ""
	}); err == nil || !strings.Contains(err.Error(), "antwoordt niet binnen 0 minuten: http 502") {
		t.Errorf("geslaagd zonder antwoord van de app: %v", err)
	}
}
