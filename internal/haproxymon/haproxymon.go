// Package haproxymon bewaakt de backends van HAProxy (backlog 30). Op de
// databaseclusters stond node3 op L7TOUT zonder dat iemand het zag. Elke
// paar minuten leest ClusterForge op elke node waar haproxy draait de
// status van de servers, alleen lezend: via de stats-socket als die er is,
// anders via de statistiekpagina op 127.0.0.1. Wachtwoorden uit de
// configuratie blijven op de node; alleen de CSV komt terug.
package haproxymon

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/noderun"
	"github.com/Jonasz1996/clusterforge/internal/status"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Every is hoe vaak de backends gelezen worden.
const Every = 2 * time.Minute

// prefix staat voor elke regel die ClusterForge leest.
const prefix = "CFHAP\t"

// script zoekt de stats-socket (socat of nc) of de statistiekpagina
// (curl, met ;csv achter de stats uri) en schrijft de CSV met een prefix.
// Niets wordt gewijzigd.
const script = `cfg=/etc/haproxy/haproxy.cfg
[ -r "$cfg" ] || { printf 'CFHAP\tnone\n'; exit 0; }
out() { sed 's/^/CFHAP\t/'; }
sock=$(awk '$1=="stats" && $2=="socket" {print $3; exit}' "$cfg")
if [ -n "$sock" ] && [ -S "$sock" ]; then
  if command -v socat >/dev/null 2>&1; then echo "show stat" | socat -t 5 stdio "unix-connect:$sock" 2>/dev/null | out; exit 0; fi
  if nc -h 2>&1 | grep -q -- ' -U'; then echo "show stat" | nc -U -w 5 "$sock" 2>/dev/null | out; exit 0; fi
fi
command -v curl >/dev/null 2>&1 || { printf 'CFHAP\tnone\n'; exit 0; }
# De sectie met "stats enable" of "stats uri": poort, uri en login.
awk '
  /^[ \t]*(listen|frontend|backend|defaults|global)([ \t]|$)/ { if (st) exit; port=""; uri=""; auth=""; st=0 }
  $1=="bind" { split($2, a, ":"); port=a[length(a)] }
  $1=="stats" && ($2=="enable" || $2=="uri") { st=1 }
  $1=="stats" && $2=="uri" { uri=$3 }
  $1=="stats" && $2=="auth" && auth=="" { auth=$3 }
  END { if (st && port!="") print port, (uri==""?"/haproxy?stats":uri), auth }
' "$cfg" | { read -r port uri auth || exit 0
  [ -n "$port" ] || { printf 'CFHAP\tnone\n'; exit 0; }
  if [ -n "$auth" ]; then curl -fsS -m 10 -u "$auth" "http://127.0.0.1:$port$uri;csv" 2>/dev/null | out
  else curl -fsS -m 10 "http://127.0.0.1:$port$uri;csv" 2>/dev/null | out; fi; }
exit 0`

// Server is een server in een backend met een probleem.
type Server struct {
	NodeID   uuid.UUID `json:"node_id"`
	Hostname string    `json:"hostname"`
	Backend  string    `json:"backend"`
	Server   string    `json:"server"`
	Status   string    `json:"status"`
	Check    string    `json:"check"`
	// BackendDown: de hele backend ligt plat (geen enkele server UP).
	BackendDown bool `json:"backend_down"`
}

// Runner voert het script uit (noderun.Runner).
type Runner interface {
	DoWith(ctx context.Context, log noderun.Log, ss noderun.StepState, nodeID uuid.UUID, spec protocol.RunSpec) (protocol.RunStatus, error)
}

type Service struct {
	pool *pgxpool.Pool
	run  Runner
	log  *slog.Logger

	mu sync.Mutex
	// problems per node; een node die niet te lezen was, houdt zijn
	// vorige stand.
	problems map[uuid.UUID][]Server
	at       time.Time
}

func NewService(pool *pgxpool.Pool, run Runner, log *slog.Logger) *Service {
	return &Service{pool: pool, run: run, log: log, problems: map[uuid.UUID][]Server{}}
}

// Problems geeft de servers met een probleem, gesorteerd.
func (s *Service) Problems() []Server {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Server
	for _, l := range s.problems {
		out = append(out, l...)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Hostname != b.Hostname {
			return a.Hostname < b.Hostname
		}
		if a.Backend != b.Backend {
			return a.Backend < b.Backend
		}
		return a.Server < b.Server
	})
	return out
}

// Watched is het aantal nodes waarvan HAProxy gelezen werd (met of zonder
// probleem), en wanneer dat laatst gebeurde (backlog 151).
func (s *Service) Watched() (int, time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.problems), s.at
}

// Store bewaart de stand van één node.
func (s *Service) Store(nodeID uuid.UUID, hostname string, probs []Server) {
	for i := range probs {
		probs[i].NodeID, probs[i].Hostname = nodeID, hostname
	}
	s.mu.Lock()
	s.problems[nodeID] = probs
	s.mu.Unlock()
}

// Loop leest de backends elke paar minuten.
func (s *Service) Loop(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(time.Minute):
	}
	t := time.NewTicker(Every)
	defer t.Stop()
	for {
		if err := s.Collect(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("reading HAProxy backends failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

type node struct {
	id       uuid.UUID
	hostname string
}

// nodes zijn de nodes online waar de unit haproxy actief is.
func (s *Service) nodes(ctx context.Context) ([]node, error) {
	rows, err := s.pool.Query(ctx, `SELECT n.id, n.hostname FROM nodes n
		JOIN node_facts f ON f.node_id = n.id
		JOIN node_status st ON st.node_id = n.id
		JOIN agents a ON a.node_id = n.id AND a.revoked_at IS NULL
		WHERE EXISTS (SELECT 1 FROM jsonb_array_elements(CASE WHEN jsonb_typeof(f.facts -> 'services') = 'array' THEN f.facts -> 'services' ELSE '[]'::jsonb END) x
		              WHERE x ->> 'name' = 'haproxy' AND x ->> 'active' = 'active')
		  AND n.lifecycle <> 'decommissioned' AND st.heartbeat_at > $1
		ORDER BY n.hostname`, time.Now().Add(-status.HeartbeatLate))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []node
	for rows.Next() {
		var n node
		if err := rows.Scan(&n.id, &n.hostname); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// Collect leest elke node met haproxy één keer.
func (s *Service) Collect(ctx context.Context) error {
	if s.run == nil {
		return nil
	}
	nodes, err := s.nodes(ctx)
	if err != nil {
		return err
	}
	seen := map[uuid.UUID]bool{}
	for _, n := range nodes {
		seen[n.id] = true
		lines, err := s.read(ctx, n.id)
		if err != nil {
			s.log.Warn("reading HAProxy failed", "node", n.hostname, "err", err)
			continue
		}
		probs, ok := Parse(lines)
		if !ok {
			continue
		}
		s.Store(n.id, n.hostname, probs)
	}
	s.mu.Lock()
	for id := range s.problems {
		if !seen[id] {
			delete(s.problems, id)
		}
	}
	s.at = time.Now()
	s.mu.Unlock()
	return nil
}

func (s *Service) read(ctx context.Context, nodeID uuid.UUID) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	c := &capture{}
	spec := protocol.RunSpec{ID: "haproxy-" + uuid.NewString(), Kind: protocol.RunScript, Title: "HAProxy-backends lezen", TimeoutSeconds: 30, Script: script}
	res, err := s.run.DoWith(ctx, c, &memState{}, nodeID, spec)
	if err != nil {
		return nil, err
	}
	if res.State != protocol.RunOK {
		return nil, fmt.Errorf("script eindigde met %s", res.State)
	}
	return c.lines, nil
}

type capture struct{ lines []string }

func (c *capture) Logf(format string, args ...any) {
	for _, l := range strings.Split(strings.TrimRight(fmt.Sprintf(format, args...), "\n"), "\n") {
		if rest, ok := strings.CutPrefix(l, prefix); ok {
			c.lines = append(c.lines, rest)
		}
	}
}

func (c *capture) Flush(context.Context) error { return nil }

type memState struct{ data []byte }

func (m *memState) State(v any) bool { return m.data != nil && json.Unmarshal(m.data, v) == nil }
func (m *memState) SetState(_ context.Context, v any) error {
	b, err := json.Marshal(v)
	m.data = b
	return err
}

// Parse leest de CSV van "show stat" en geeft de servers met een probleem;
// ok is false zonder bruikbare CSV (geen haproxy.cfg, geen socket of
// pagina).
//
// Een server die DOWN is met check L7STS (de check antwoordde, met een
// foute status) telt niet zolang de backend nog een server UP heeft: zo
// werkt een backend die alleen de primary van Patroni doorlaat. Een
// time-out (L7TOUT, L4TOUT) of een geweigerde verbinding (L4CON) telt
// wel. MAINT is met opzet en telt niet.
func Parse(lines []string) ([]Server, bool) {
	var head []string
	type row struct{ px, sv, status, check string }
	var rows []row
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" || l == "none" {
			continue
		}
		if strings.HasPrefix(l, "# ") {
			head = strings.Split(strings.TrimPrefix(l, "# "), ",")
			continue
		}
		if head == nil {
			continue
		}
		f := strings.Split(l, ",")
		get := func(name string) string {
			for i, h := range head {
				if h == name && i < len(f) {
					return f[i]
				}
			}
			return ""
		}
		rows = append(rows, row{get("pxname"), get("svname"), get("status"), get("check_status")})
	}
	if head == nil {
		return nil, false
	}
	up := map[string]bool{}
	for _, r := range rows {
		if r.sv != "FRONTEND" && r.sv != "BACKEND" && strings.HasPrefix(r.status, "UP") {
			up[r.px] = true
		}
	}
	out := []Server{}
	for _, r := range rows {
		if r.sv == "FRONTEND" || r.sv == "BACKEND" || !strings.HasPrefix(r.status, "DOWN") {
			continue
		}
		check := strings.TrimPrefix(r.check, "* ")
		if up[r.px] && strings.HasPrefix(check, "L7STS") {
			continue
		}
		out = append(out, Server{Backend: r.px, Server: r.sv, Status: r.status, Check: check, BackendDown: !up[r.px]})
	}
	return out, true
}
