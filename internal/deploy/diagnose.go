package deploy

// Test 19/12 (cssthema): een nieuw cluster dat niet startte, faalde pas na
// 5 minuten met "geen enkele node heeft <VIP>", terwijl cf-cssthema-api op
// node 1 elke 15 s de echte reden logde ("PUBLIC_BASE_URL ontbreekt"). Als
// de controles van de uitrol falen, haalt ClusterForge nu per node de
// laatste foutregel van elke app-dienst die niet draait en zet die bij de
// fout.

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/noderun"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// diagTimeout is hoe lang het ophalen per node hoogstens duurt.
const diagTimeout = time.Minute

// appUnits zijn de units van de diensten van een template, zonder het VIP.
func appUnits(specs []templateService) []string {
	var out []string
	for _, s := range specs {
		if s.Unit != "" && s.Kind != "vip" && !slices.Contains(out, s.Unit) {
			out = append(out, s.Unit)
		}
	}
	return out
}

type templateService struct{ Unit, Kind string }

// diagScript toont per unit die niet draait de laatste regel met een fout.
func diagScript(units []string) string {
	var b strings.Builder
	b.WriteString("#!/bin/sh\nfor u in")
	for _, u := range units {
		b.WriteString(" '" + strings.ReplaceAll(u, "'", "") + "'")
	}
	b.WriteString(`; do
  systemctl is-active --quiet "$u" 2>/dev/null && continue
  l=$(journalctl -u "$u" -n 300 --no-pager -o cat 2>/dev/null | grep -E 'FOUT|ERROR|[Ee]rror|[Ff]atal' | tail -n 1)
  [ -n "$l" ] && echo "$u: $l"
done
exit 0
`)
	return b.String()
}

// memState is de state van een run die niet in de taak hoeft.
type memState struct{ raw []byte }

func (m *memState) State(v any) bool { return len(m.raw) > 0 && json.Unmarshal(m.raw, v) == nil }
func (m *memState) SetState(_ context.Context, v any) error {
	b, err := json.Marshal(v)
	m.raw = b
	return err
}

// lineLog vangt de uitvoer van de run op.
type lineLog struct{ lines []string }

func (l *lineLog) Logf(format string, args ...any) {
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
}
func (l *lineLog) Flush(context.Context) error { return nil }

// diagnose zet de laatste foutregels van de app-diensten in de stap en
// geeft ze terug, per node.
func (r *runCtx) diagnose(ctx context.Context, st *jobs.Step) []string {
	if r.s.Diag == nil || r.tpl == nil {
		return nil
	}
	var specs []templateService
	for _, s := range r.tpl.Services {
		specs = append(specs, templateService{Unit: s.Unit, Kind: s.Kind})
	}
	units := appUnits(specs)
	if len(units) == 0 {
		return nil
	}
	var out []string
	for _, n := range r.p.Nodes {
		dctx, cancel := context.WithTimeout(ctx, diagTimeout)
		ll := &lineLog{}
		res, err := r.s.Diag.DoWith(dctx, ll, &memState{}, n.ID, protocol.RunSpec{
			ID: "diag-" + r.j.ID.String() + "-" + n.ID.String(), Kind: protocol.RunScript,
			Title: "laatste fouten van de diensten", TimeoutSeconds: 30, Script: diagScript(units),
		})
		cancel()
		if err != nil || res.State != protocol.RunOK {
			continue
		}
		for _, l := range ll.lines {
			if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "de agent is") {
				out = append(out, n.Hostname+": "+l)
			}
		}
	}
	for _, l := range out {
		st.Logf("laatste fout op %s", l)
	}
	return out
}

var _ noderun.StepState = (*memState)(nil)
