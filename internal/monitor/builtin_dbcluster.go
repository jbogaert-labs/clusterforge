package monitor

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Items about the database of a cluster as a whole: whether its VIP is on
// the leader, and whether its nightly dumps succeed. Every database node
// gives the same dump values, so a cluster trigger raises one problem.

// DBDump is the state of the dumps of one database (internal/components,
// via main).
type DBDump struct {
	ClusterID uuid.UUID
	Database  string
	// Off: the nightly dumps are turned off.
	Off bool
	// Latest is the start of the newest good dump, nil when there is none.
	Latest *time.Time
	// Stale: the newest good dump is too old. Failed: a later attempt
	// failed or gave a suspect dump.
	Stale, Failed bool
}

// SetDBDumps gives the reader of the database dumps.
func (s *Service) SetDBDumps(f func(ctx context.Context) ([]DBDump, error)) { s.dbDumps = f }

// clusterDumps gives the databases with nightly dumps in the cluster of h.
func (r *builtinRun) clusterDumps(h *engHost) ([]DBDump, error) {
	if h.clusterID == nil {
		return nil, notApplicable("deze host zit in geen cluster")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.dumpsDone {
		r.dumpsDone = true
		if r.s.dbDumps == nil {
			r.errs["dumps"] = errors.New("gegevens van de databasedumps niet beschikbaar")
		} else {
			r.dumps, r.errs["dumps"] = r.s.dbDumps(r.ctx)
		}
	}
	if err := r.errs["dumps"]; err != nil {
		return nil, err
	}
	var out []DBDump
	for _, d := range r.dumps {
		if d.ClusterID == *h.clusterID && !d.Off {
			out = append(out, d)
		}
	}
	if len(out) == 0 {
		return nil, notApplicable("dit cluster heeft geen database met nachtelijke dumps in ClusterForge")
	}
	return out, nil
}

func dumpNames(f func(d DBDump) bool, list []DBDump) []string {
	out := []string{}
	for _, d := range list {
		if f(d) {
			out = append(out, d.Database)
		}
	}
	slices.Sort(out)
	return out
}

func dumpBad(d DBDump) bool     { return d.Failed || d.Stale }
func dumpMissing(d DBDump) bool { return d.Latest == nil && !d.Failed }

// dbVIP gives the VIP that follows the PostgreSQL leader of a cluster.
func (r *builtinRun) dbVIP(cluster uuid.UUID) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.dbVIPs == nil {
		rows, err := r.s.pool.Query(r.ctx, `SELECT cluster_id, coalesce(spec->'vip'->>'address', '') FROM cluster_components WHERE engine = 'postgresql'`)
		if err != nil {
			return "", err
		}
		defer rows.Close()
		m := map[uuid.UUID]string{}
		for rows.Next() {
			var id uuid.UUID
			var a string
			if err := rows.Scan(&id, &a); err != nil {
				return "", err
			}
			m[id] = vipAddr(a)
		}
		if err := rows.Err(); err != nil {
			return "", err
		}
		r.dbVIPs = m
	}
	return r.dbVIPs[cluster], nil
}

// dbVIPMisplaced gives 1 when this node is the leader without the VIP of
// the database, or has the VIP without being the leader.
func dbVIPMisplaced(r *builtinRun, h *engHost, _ []string) (string, error) {
	if h.nodeID == nil {
		return "", errNoAgent
	}
	vip := ""
	if h.clusterID != nil {
		var err error
		if vip, err = r.dbVIP(*h.clusterID); err != nil {
			return "", err
		}
	}
	if vip == "" {
		return "", notApplicable("de PostgreSQL van dit cluster heeft geen VIP dat de leider volgt")
	}
	f, err := r.facts(h)
	if err != nil {
		return "", err
	}
	primary, err := r.value(h, "cf.db.primary[postgresql]")
	if err != nil {
		return "", err
	}
	return boolStr((primary == "1") != slices.Contains(carried(f), vip)), nil
}

func init() {
	const d = "database"
	addBuiltin("cf.db.vip.misplaced", "cf.db.vip.misplaced", d, "1 als het VIP van PostgreSQL niet bij de Patroni-leider staat: deze node is de leider zonder het VIP, of draagt het VIP zonder leider te zijn", "", "unsigned", dbVIPMisplaced)
	count := func(f func(DBDump) bool) builtinFunc {
		return func(r *builtinRun, h *engHost, _ []string) (string, error) {
			list, err := r.clusterDumps(h)
			if err != nil {
				return "", err
			}
			return itoa(len(dumpNames(f, list))), nil
		}
	}
	addBuiltin("cf.db.dump.bad", "cf.db.dump.bad", d, "Aantal databases van het cluster waarvan de laatste nachtelijke dump mislukte of ouder is dan 26 uur", "", "unsigned", count(dumpBad))
	addBuiltin("cf.db.dump.missing", "cf.db.dump.missing", d, "Aantal databases van het cluster zonder goede dump", "", "unsigned", count(dumpMissing))
	addBuiltin("cf.db.dump.age", "cf.db.dump.age", d, "Uren sinds de nieuwste goede dump, van de database waarbij dat het langst is", "h", "float",
		func(r *builtinRun, h *engHost, _ []string) (string, error) {
			list, err := r.clusterDumps(h)
			if err != nil {
				return "", err
			}
			var oldest *time.Time
			for _, x := range list {
				if x.Latest != nil && (oldest == nil || x.Latest.Before(*oldest)) {
					oldest = x.Latest
				}
			}
			if oldest == nil {
				return "-1", nil
			}
			return hoursSince(*oldest, r.now), nil
		})
	addBuiltin("cf.db.dump.list", "cf.db.dump.list", d, "Databases met een mislukte, te oude of ontbrekende dump", "", "text",
		func(r *builtinRun, h *engHost, _ []string) (string, error) {
			list, err := r.clusterDumps(h)
			if err != nil {
				return "", err
			}
			var parts []string
			for _, g := range []struct {
				label string
				f     func(DBDump) bool
			}{
				{"mislukt", func(x DBDump) bool { return x.Failed }},
				{"te oud", func(x DBDump) bool { return x.Stale && !x.Failed }},
				{"geen dump", dumpMissing},
			} {
				if n := dumpNames(g.f, list); len(n) > 0 {
					parts = append(parts, fmt.Sprintf("%s: %s", g.label, strings.Join(n, ", ")))
				}
			}
			return strings.Join(parts, "; "), nil
		})
}
