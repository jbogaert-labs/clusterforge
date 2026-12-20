package publish

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Bug 13/12 (modlab, taak 33221ca7): de instelling "outpost" wees naar
// een ingebouwde outpost van een ouder Authentik, maar ClusterForge maakt
// nieuwe providers in het Authentik-cluster. Die outpost kende alleen de oude
// providers: bestaande hosts werkten, elke nieuwe gaf HTTP 500 en werd
// teruggedraaid. Vóór de forward auth in NPM gaat, vraagt ClusterForge nu
// vanaf de NPM-node aan elke kandidaat-outpost of hij de nieuwe naam kent,
// en gebruikt de eerste die dat doet. Bestaande hosts blijven ongemoeid.

// outpostCandidates geeft de outposts om te proberen: de instelling, dan
// het VIP van het Authentik-cluster, dan het IP van de Authentik-node.
func (s *Service) outpostCandidates(ctx context.Context, st Settings) []string {
	var out []string
	add := func(u string) {
		u = strings.TrimRight(strings.TrimSpace(u), "/")
		if u != "" && !slices.Contains(out, u) {
			out = append(out, u)
		}
	}
	add(st.AuthentikOutpost)
	if st.AuthentikClusterID != nil {
		if cl, err := s.clusters(ctx); err == nil {
			for _, c := range cl {
				if c.ID == *st.AuthentikClusterID {
					for _, v := range c.VIPs {
						add("http://" + v.Address + ":" + strconv.Itoa(st.AuthentikPort))
					}
				}
			}
		}
	}
	if st.AuthentikNodeID != nil {
		if nodes, err := s.nodes(ctx); err == nil {
			for _, n := range nodes {
				if n.ID == *st.AuthentikNodeID && n.PrimaryIP != "" {
					add("http://" + n.PrimaryIP + ":" + strconv.Itoa(st.AuthentikPort))
				}
			}
		}
	}
	return out
}

// akKnowsScript vraagt vanaf de NPM-node aan elke outpost wat
// /outpost.goauthentik.io/auth/nginx antwoordt voor de naam: 401 (of 2xx/302)
// = de outpost kent de provider; 400/404/5xx = niet.
const akKnowsScript = `set -u
url="{url}"
for o in {outposts}; do
  code=""
  if command -v curl >/dev/null 2>&1; then
    code=$(curl -s -o /dev/null -m 5 -w '%{http_code}' -H "X-Original-URL: $url" "$o/outpost.goauthentik.io/auth/nginx" 2>/dev/null || true)
  elif command -v wget >/dev/null 2>&1; then
    code=$(wget -S -q -O /dev/null -T 5 --header "X-Original-URL: $url" "$o/outpost.goauthentik.io/auth/nginx" 2>&1 | awk '/^  HTTP\//{c=$2} END{print c}')
  fi
  echo "CFAKO $o ${code:-000}"
done
exit 0
`

var akoLine = regexp.MustCompile(`CFAKO (\S+) (\d{3})`)

// outpostKnows: 401/403 en 2xx/3xx betekenen dat de outpost de naam kent.
func outpostKnows(code int) bool {
	return code == 401 || code == 403 || (code >= 200 && code < 400)
}

// pickOutpost kiest de outpost die de provider van domain kent. Zonder
// runner of zonder kandidaten blijft current. Kent geen enkele outpost de
// naam (ook na even wachten), dan ook current: de controle daarna probeert
// dan nog opnieuw en herlaadt de outposts.
func (s *Service) pickOutpost(ctx context.Context, step *jobs.Step, st Settings, node nodeRow, domain, current string) string {
	if s.Run == nil {
		return current
	}
	cands := s.outpostCandidates(ctx, st)
	if current != "" && !slices.Contains(cands, current) {
		cands = append([]string{current}, cands...)
	}
	if len(cands) == 0 {
		return current
	}
	wait := 3 * time.Second
	if s.SettleTime != nil {
		wait = *s.SettleTime
	}
	quoted := make([]string, len(cands))
	for i, c := range cands {
		quoted[i] = "'" + strings.ReplaceAll(c, "'", "") + "'"
	}
	script := strings.NewReplacer("{url}", "https://"+domain+"/", "{outposts}", strings.Join(quoted, " ")).Replace(akKnowsScript)
	for try := 1; try <= 5; try++ {
		lw := &lineCatcher{}
		spec := protocol.RunSpec{ID: "cf-akoutpost-" + uuid.NewString(), Kind: protocol.RunScript, Title: "Outpost kiezen", Script: script, TimeoutSeconds: 60}
		if _, err := s.Run.DoWith(ctx, lw, &memState{}, node.ID, spec); err != nil {
			step.Logf("! outposts nakijken lukte niet (%v); %s blijft", err, current)
			return current
		}
		codes := map[string]int{}
		for _, l := range lw.lines {
			if m := akoLine.FindStringSubmatch(l); m != nil {
				codes[m[1]], _ = strconv.Atoi(m[2])
			}
		}
		for _, c := range cands {
			if outpostKnows(codes[c]) {
				if c != current {
					step.Logf("! de outpost %s kent %s niet (HTTP %d); %s wel (HTTP %d). Deze host gebruikt %s. Zet in Instellingen → Domeinen en publicatie de outpost op %s (of maak het veld leeg).",
						current, domain, codes[current], c, codes[c], c, c)
				} else {
					step.Logf("✓ outpost %s kent %s (HTTP %d)", c, domain, codes[c])
				}
				return c
			}
		}
		parts := make([]string, 0, len(cands))
		for _, c := range cands {
			parts = append(parts, c+" → HTTP "+strconv.Itoa(codes[c]))
		}
		step.Logf("· nog geen outpost kent %s (%s); poging %d/5", domain, strings.Join(parts, ", "), try)
		if try < 5 {
			select {
			case <-ctx.Done():
				return current
			case <-time.After(wait):
			}
		}
	}
	return current
}

// withOutpost zet een andere outpost in een Advanced.
func withOutpost(adv, from, to string) string {
	if from == "" || from == to {
		return adv
	}
	return strings.ReplaceAll(adv, from+"/outpost.goauthentik.io", to+"/outpost.goauthentik.io")
}

// lineCatcher vangt de uitvoer van een run (zonder die in de taak te zetten).
type lineCatcher struct{ lines []string }

func (l *lineCatcher) Logf(format string, args ...any) {
	l.lines = append(l.lines, strings.Split(fmt.Sprintf(format, args...), "\n")...)
}

func (l *lineCatcher) Flush(context.Context) error { return nil }
