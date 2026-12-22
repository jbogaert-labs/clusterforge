package deploy

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/templates"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// firstStart start de app van een nieuw cluster (first_start van de
// template) en komt pas terug als ze antwoordt. Zo meldt een uitrol nooit
// geslaagd terwijl de app niet draait.
func firstStart(ctx context.Context, bus Commander, f *templates.FirstStart, all []plannedNode, id string, poll time.Duration,
	logf func(string, ...any), flush func()) error {
	var nodes []plannedNode
	for _, n := range all {
		if n.Role == f.Role {
			nodes = append(nodes, n)
		}
	}
	if len(nodes) == 0 {
		return fmt.Errorf("geen node met rol %s om de app op te starten", f.Role)
	}
	seq := 0
	// run geeft wat het commando afdrukte. Elk commando heeft een eigen id:
	// de agent voert een id maar één keer uit.
	run := func(n plannedNode, command string) (string, error) {
		seq++
		var out []string
		o := ApplyOptions{NodeID: n.ID, Hostname: n.Hostname, CommandID: fmt.Sprintf("%s-start-%d", id, time.Now().UnixNano()), Retry: poll,
			Logf: func(format string, a ...any) { out = append(out, strings.TrimSpace(fmt.Sprintf(format, a...))) }}
		_, _, err := applyOne(ctx, bus, o, fmt.Sprint(seq), protocol.Step{Command: &protocol.CommandStep{Run: command, Unless: "false"}})
		return strings.TrimSpace(strings.Join(out, "\n")), err
	}
	show := func(out string) {
		if out != "" {
			for l := range strings.SplitSeq(out, "\n") {
				logf("  %s", l)
			}
		}
	}

	if f.Hold != "" {
		held := false
		for _, n := range nodes {
			out, err := run(n, f.Hold)
			if err != nil {
				show(out)
				return fmt.Errorf("nakijken op %s of de app mag starten: %w", n.Hostname, err)
			}
			if out != "" {
				held = true
				logf("%s: %s", n.Hostname, out)
			}
		}
		if held {
			logf("De app is niet vanzelf gestart. Doe eerst wat hierboven staat.")
			return nil
		}
	}

	n := nodes[0]
	out, err := run(n, f.Run)
	show(out)
	if err != nil {
		return fmt.Errorf("de app starten op %s: %w", n.Hostname, err)
	}
	within := time.Duration(f.WithinMinutes) * time.Minute
	logf("wachten tot de app antwoordt, hoogstens %d minuten", f.WithinMinutes)
	flush()
	start := time.Now()
	last := ""
	for {
		out, err := run(n, f.Ready)
		if err == nil {
			show(out)
			logf("de app antwoordt na %s", time.Since(start).Round(time.Second))
			return nil
		}
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		if out == "" {
			out = err.Error()
		}
		if out != last {
			show(out)
			flush()
			last = out
		}
		if time.Since(start) >= within {
			return fmt.Errorf("de app antwoordt niet binnen %d minuten: %s", f.WithinMinutes, out)
		}
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-time.After(poll):
		}
	}
}
