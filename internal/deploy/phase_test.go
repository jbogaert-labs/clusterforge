package deploy

import (
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/templates"
)

// TestPhaseSteps (test 19/12, media-platform): een stap met after_all komt
// niet bij de software van een node, maar pas in de tweede ronde.
func TestPhaseSteps(t *testing.T) {
	steps := []templates.Step{{Title: "a"}, {Title: "wacht", AfterAll: true}, {Title: "b"}}
	titles := func(s []templates.Step) (out []string) {
		for _, x := range s {
			out = append(out, x.Title)
		}
		return out
	}
	if got := titles(PhaseSteps(steps, false)); len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("eerste ronde: %v", got)
	}
	if got := titles(PhaseSteps(steps, true)); len(got) != 1 || got[0] != "wacht" {
		t.Fatalf("tweede ronde: %v", got)
	}
	if got := PhaseSteps(steps[:1], true); len(got) != 0 {
		t.Fatalf("zonder after_all: %v", got)
	}
}
