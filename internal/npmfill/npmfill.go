// Package npmfill keeps the lists of trusted proxies of apps up to date
// with the nodes of Nginx Proxy Manager.
//
// A template parameter with fill: npm_nodes is such a list. When Nginx
// Proxy Manager is set up under Publishing, ClusterForge adds the address of
// every NPM node and the shared address of the NPM cluster to it, and
// removes an address it added itself once that node is gone or has another
// address. An address someone typed always stays. The change is a new spec
// revision that waits for Apply, so the plan shows it like any other change.
package npmfill

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/deploy"
	"github.com/Jonasz1996/clusterforge/internal/templates"
)

// Interval is how often the lists are compared with the NPM nodes.
const Interval = 5 * time.Minute

// Writer writes a spec revision with new parameter values without applying
// it (gitops.Service.AutoParams).
type Writer interface {
	AutoParams(ctx context.Context, clusterID uuid.UUID, params map[string]any) (int32, error)
}

// Service compares the lists with the NPM nodes.
type Service struct {
	pool      *pgxpool.Pool
	templates *templates.Registry
	write     Writer
	log       *slog.Logger
	// Enabled says whether publishing is on; nil is always.
	Enabled func() bool
}

func New(pool *pgxpool.Pool, reg *templates.Registry, w Writer, log *slog.Logger) *Service {
	return &Service{pool: pool, templates: reg, write: w, log: log}
}

// Run compares the lists at the start and then every Interval.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(Interval)
	defer t.Stop()
	for {
		if err := s.Sync(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("lijst met vertrouwde proxy's niet bijgewerkt", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Addresses are the IPv4 addresses of Nginx Proxy Manager from the
// publishing settings: every node of the NPM cluster (standbys too) or the
// one NPM node, plus the shared address (vip) of the NPM cluster. Nil when
// Nginx Proxy Manager is not set up or no address is known yet.
func (s *Service) Addresses(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT host(n.primary_ip)
		FROM publish_settings p
		JOIN nodes n ON n.cluster_id = p.npm_cluster_id OR n.id = p.npm_node_id
		WHERE n.primary_ip IS NOT NULL AND n.lifecycle <> 'decommissioned'
		UNION
		SELECT c.spec->'params'->>'vip'
		FROM publish_settings p JOIN clusters c ON c.id = p.npm_cluster_id
		WHERE coalesce(c.spec->'params'->>'vip', '') <> ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return nil, err
		}
		if ip, err := netip.ParseAddr(a); err == nil && ip.Is4() && !slices.Contains(out, ip.String()) {
			out = append(out, ip.String())
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b string) int { return netip.MustParseAddr(a).Compare(netip.MustParseAddr(b)) })
	return out, nil
}

// Sync brings every list up to date. Without a known NPM address it
// changes nothing: an empty list never widens access.
func (s *Service) Sync(ctx context.Context) error {
	if s.Enabled != nil && !s.Enabled() {
		return nil
	}
	npm, err := s.Addresses(ctx)
	if err != nil || len(npm) == 0 {
		return err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT c.id, c.name, c.spec
		FROM clusters c
		WHERE c.spec IS NOT NULL AND c.git_repo_id IS NULL
		ORDER BY c.name`)
	if err != nil {
		return err
	}
	type cluster struct {
		id   uuid.UUID
		name string
		spec deploy.Spec
	}
	var list []cluster
	for rows.Next() {
		var c cluster
		var raw []byte
		if err := rows.Scan(&c.id, &c.name, &raw); err != nil {
			rows.Close()
			return err
		}
		if json.Unmarshal(raw, &c.spec) == nil {
			list = append(list, c)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var errs []error
	for _, c := range list {
		if err := s.syncCluster(ctx, c.id, c.spec, npm); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", c.name, err))
		}
	}
	return errors.Join(errs...)
}

func (s *Service) syncCluster(ctx context.Context, id uuid.UUID, spec deploy.Spec, npm []string) error {
	tpl, ok := s.templates.Get(spec.Template.Name, spec.Template.Version)
	if !ok {
		return nil
	}
	changed := map[string]any{}
	added := map[string][]string{}
	for _, p := range tpl.Params {
		if p.Fill != templates.FillNPMNodes {
			continue
		}
		cur := strings.TrimSpace(fmt.Sprint(spec.Params[p.Name]))
		if spec.Params[p.Name] == nil {
			cur = ""
		}
		if cur == "" && !p.FillEmpty {
			continue
		}
		var prev []string
		err := s.pool.QueryRow(ctx, `SELECT added FROM param_fills WHERE cluster_id = $1 AND param = $2`, id, p.Name).Scan(&prev)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		next, mine := Merge(cur, prev, npm)
		added[p.Name] = mine
		if next != cur {
			changed[p.Name] = next
		}
	}
	if len(added) == 0 {
		return nil
	}
	if len(changed) > 0 {
		rev, err := s.write.AutoParams(ctx, id, changed)
		if err != nil {
			return err
		}
		s.log.Info("lijst met vertrouwde proxy's bijgewerkt; wacht op Toepassen", "cluster", id, "revision", rev, "params", changed)
	}
	for name, mine := range added {
		if _, err := s.pool.Exec(ctx, `
			INSERT INTO param_fills (cluster_id, param, added) VALUES ($1, $2, $3)
			ON CONFLICT (cluster_id, param) DO UPDATE SET added = EXCLUDED.added, updated_at = now()
			WHERE param_fills.added IS DISTINCT FROM EXCLUDED.added`, id, name, mine); err != nil {
			return err
		}
	}
	return nil
}

// Merge brings a comma-separated list up to date with the NPM addresses.
// prev are the addresses ClusterForge added earlier. An entry stays when it
// is still an NPM address or someone typed it (it is not in prev); the NPM
// addresses that are missing are added at the end. It returns the new list
// and the addresses ClusterForge added: those that were not in the list
// before ClusterForge first filled it. A list that already holds every NPM
// address and nothing ClusterForge has to remove comes back unchanged.
func Merge(cur string, prev, npm []string) (string, []string) {
	items := split(cur)
	var keep []string
	for _, it := range items {
		if slices.Contains(npm, it) || !slices.Contains(prev, it) {
			keep = append(keep, it)
		}
	}
	mine := []string{}
	for _, a := range npm {
		// Typed by someone (in the list, and not added by ClusterForge):
		// stays theirs, so it is never removed.
		if slices.Contains(items, a) && !slices.Contains(prev, a) {
			continue
		}
		mine = append(mine, a)
		if !slices.Contains(keep, a) {
			keep = append(keep, a)
		}
	}
	if slices.Equal(keep, items) {
		return cur, mine
	}
	return strings.Join(keep, ","), mine
}

func split(s string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' }) {
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}
