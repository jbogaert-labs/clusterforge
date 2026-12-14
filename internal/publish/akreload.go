package publish

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Testlijst 3, N32: de ingebouwde outpost van Authentik laadt een nieuwe
// provider soms pas na een herstart van de server. Elke Authentik-node heeft
// zijn eigen Redis, en het bericht "config gewijzigd" komt dan alleen bij de
// outposts van de node waar de worker de taak deed. De controle na "achter
// Authentik" wacht daarom even, en herstart als het nodig is de servers van
// het Authentik-cluster één voor één (de VIP-node als laatste).

const akNotRedirect = "stuurt niet door naar Authentik"

// akReloadScript herstart de Authentik-server op een node en wacht tot hij
// weer gezond is.
const akReloadScript = `set -e
docker restart cf-authentik-server >/dev/null
for i in $(seq 1 90); do
  if curl -fsS -m 4 -o /dev/null http://127.0.0.1:9000/-/health/ready/ 2>/dev/null; then
    echo "Authentik-server weer gezond na $((i * 2)) s"
    exit 0
  fi
  sleep 2
done
echo "Authentik-server niet gezond na 3 minuten" >&2
exit 1
`

// check is verify, met wachten en outposts herladen voor een host achter
// Authentik.
func (s *Service) check(ctx context.Context, step *jobs.Step, st Settings, node nodeRow, hostID int, ph *PlannedHost, protected bool) error {
	err := s.verify(ctx, step, st, node, hostID, ph, protected)
	if !protected {
		return err
	}
	// Bug 13/12 (modlab): vlak na de forward auth geeft de embedded outpost
	// soms even HTTP 500 of nog geen doorsturen, tot hij de nieuwe provider
	// geladen heeft. Eerst 5x om de 3 s opnieuw, pas dan verder.
	short := 3 * time.Second
	if s.SettleTime != nil {
		short = *s.SettleTime
	}
	for i := 0; i < 5 && akTransient(err); i++ {
		step.Logf("· Authentik/outpost nog niet klaar; opnieuw over %s (%d/5)", short, i+1)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(short):
		}
		err = s.verify(ctx, step, st, node, hostID, ph, protected)
	}
	wait := 10 * time.Second
	if s.SettleTime != nil {
		wait = *s.SettleTime
	}
	for i := 0; i < 3 && akTransient(err); i++ {
		step.Logf("· de outpost kent de nieuwe provider misschien nog niet; opnieuw over %s", wait)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		err = s.verify(ctx, step, st, node, hostID, ph, protected)
	}
	if !akTransient(err) || s.Run == nil {
		s.logNPMErrors(ctx, step, node, hostID, err)
		return err
	}
	if rerr := s.reloadOutposts(ctx, step, st); rerr != nil {
		step.Logf("✗ outposts herladen: %v", rerr)
		s.logNPMErrors(ctx, step, node, hostID, err)
		return err
	}
	err = s.verify(ctx, step, st, node, hostID, ph, protected)
	s.logNPMErrors(ctx, step, node, hostID, err)
	return err
}

// npmErrorLogScript toont het einde van de error.log van één proxy host in
// de NPM-container, met een uitleg bij de bekende fouten van forward auth.
const npmErrorLogScript = `set -u
id="{host_id}"
ctr=$(docker ps --format '{{.Names}} {{.Image}}' 2>/dev/null | awk '$2 ~ /nginx-proxy-manager/ {print $1; exit}')
if [ -z "$ctr" ]; then echo "NPM draait niet op deze node; geen error.log"; exit 0; fi
f="/data/logs/proxy-host-${id}_error.log"
out=$(docker exec "$ctr" sh -c "tail -n 12 '$f' 2>/dev/null" || true)
if [ -z "$out" ]; then echo "error.log van host $id is leeg"; exit 0; fi
printf '%s\n' "$out" | cut -c1-400 | sed 's/^/error.log: /'
case "$out" in
  *"auth request unexpected status"*) echo "Uitleg: de outpost gaf geen 2xx/401/403 op /outpost.goauthentik.io/auth/nginx (meestal: kent de provider voor deze naam nog niet, of verkeerde outpost-URL)";;
esac
case "$out" in
  *"outpost.goauthentik.io"*"connect() failed"*|*"connect() failed"*"outpost.goauthentik.io"*) echo "Uitleg: NPM bereikt de outpost niet (firewall/VIP/poort 9000)";;
esac
exit 0
`

// logNPMErrors zet bij een mislukte controle achter Authentik de laatste
// regels van de error.log van de host in de taak (bug 13/12, host 133).
func (s *Service) logNPMErrors(ctx context.Context, step *jobs.Step, node nodeRow, hostID int, err error) {
	if err == nil || s.Run == nil || hostID <= 0 {
		return
	}
	step.Logf("· error.log van NPM-host %d (laatste regels):", hostID)
	spec := protocol.RunSpec{ID: "cf-npm-errlog-" + uuid.NewString(), Kind: protocol.RunScript, Title: "NPM error.log",
		Script: strings.ReplaceAll(npmErrorLogScript, "{host_id}", strconv.Itoa(hostID)), TimeoutSeconds: 30}
	if _, rerr := s.Run.DoWith(ctx, step, &memState{}, node.ID, spec); rerr != nil {
		step.Logf("! error.log lezen lukte niet: %v", rerr)
	}
}

// akHTTP5xx herkent de melding van verify voor een 5xx op het adres.
var akHTTP5xx = regexp.MustCompile(`gaf HTTP 5\d\d`)

// akTransient: elke fout van verify is er een die vanzelf kan overgaan
// zodra de outpost de provider kent (geen doorsturen of een 5xx).
func akTransient(err error) bool {
	if err == nil {
		return false
	}
	for _, part := range strings.Split(err.Error(), "; ") {
		if !strings.Contains(part, akNotRedirect) && !akHTTP5xx.MatchString(part) {
			return false
		}
	}
	return true
}

// memState bewaart de state van een run in het geheugen (meerdere runs in
// één stap).
type memState struct{ v []byte }

func (m *memState) State(v any) bool {
	if m.v == nil {
		return false
	}
	return json.Unmarshal(m.v, v) == nil
}

func (m *memState) SetState(_ context.Context, v any) error {
	b, err := json.Marshal(v)
	m.v = b
	return err
}

// reloadOutposts herstart de Authentik-server op elke node van het
// Authentik-cluster, de node met het VIP als laatste.
func (s *Service) reloadOutposts(ctx context.Context, step *jobs.Step, st Settings) error {
	nodes, err := s.nodes(ctx)
	if err != nil {
		return err
	}
	var todo, last []nodeRow
	for _, n := range nodes {
		in := (st.AuthentikNodeID != nil && n.ID == *st.AuthentikNodeID) ||
			(st.AuthentikNodeID == nil && st.AuthentikClusterID != nil && n.ClusterID != nil && *n.ClusterID == *st.AuthentikClusterID)
		if !in || n.Ready() != "" {
			continue
		}
		if len(n.VIPs) > 0 {
			last = append(last, n)
		} else {
			todo = append(todo, n)
		}
	}
	todo = append(todo, last...)
	if len(todo) == 0 {
		return fmt.Errorf("geen Authentik-node bereikbaar")
	}
	step.Logf("Outposts herladen: Authentik-server herstarten op %d node(s), één voor één, de VIP-node als laatste", len(todo))
	for _, n := range todo {
		step.Logf("· %s", n.Hostname)
		res, err := s.Run.DoWith(ctx, step, &memState{}, n.ID, protocol.RunSpec{ID: "cf-akreload-" + uuid.NewString(), Kind: protocol.RunScript, Script: akReloadScript, TimeoutSeconds: 240})
		if err != nil {
			return fmt.Errorf("%s: %w", n.Hostname, err)
		}
		if res.State != protocol.RunOK {
			return fmt.Errorf("%s: herstart niet gelukt (%s)", n.Hostname, res.State)
		}
	}
	return nil
}
