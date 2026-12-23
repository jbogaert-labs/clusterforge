package monitor

import (
	"cmp"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Items without a value. A check that fails gives no value, and a rule on
// an item without a value says nothing: it does not alert, and nobody
// sees that it cannot. The monitoring counts those items and names their
// hosts, so that a blind spot shows as a problem of its own.

// noValueAfter is how long an item is without a value before it counts.
// One failed check is not it, nor a service that restarts.
const noValueAfter = 30 * time.Minute

// noValueHosts and noValueError bound the list: that many hosts, and that
// much of the error of the example.
const (
	noValueHosts = 20
	noValueError = 120
)

// silentItem is an item whose checks keep failing, with the last error.
type silentItem struct {
	key, err string
}

// silentHost is a host with such items, sorted by key.
type silentHost struct {
	name  string
	items []silentItem
}

// itemInterval gives how often an item gets a value: its own interval,
// or that of the item it is made from.
func itemInterval(cfg *engConfig, h *engHost, hi *hostItems, it *engItem) time.Duration {
	for range 5 {
		master := hi.byKey[it.masterKey]
		if it.masterKey == "" || master == nil {
			break
		}
		it = master
	}
	return cfg.delay(h, it.delay)
}

// withoutValue gives the hosts with items that have had no value for a
// while, the host with the most first, for the host that reports them. An
// item counts when its checks still run and fail, and its last value (or
// the first failed check of an item that never had one) is at least half
// an hour and two of its intervals old.
//
// Left out: an item that does not apply, an item that only lacks a value
// because the item it is made from has none, a host in maintenance, and a
// node whose agent does not answer: its own rule says so, and every item
// of it would count.
//
// In a cluster only the node with the main VIP reports, so the problem
// shows once and not on every ClusterForge node.
func (r *builtinRun) withoutValue(h *engHost) ([]silentHost, error) {
	if h.nodeID != nil && h.clusterID != nil {
		if main, err := r.holdsMain(h); err == nil && !main {
			return nil, nil
		}
	}
	if r.s.pool == nil {
		return nil, errors.New("de database is niet beschikbaar")
	}
	cfg := r.cfg
	if cfg == nil {
		var err error
		if cfg, err = r.s.loadConfig(r.ctx); err != nil {
			return nil, err
		}
	}
	maint, err := r.s.activeMaintenances(r.ctx, r.now)
	if err != nil {
		return nil, err
	}
	hosts := map[uuid.UUID]*engHost{}
	for _, x := range cfg.hosts {
		if !x.isCluster {
			hosts[x.id] = x
		}
	}
	// The time since the last check is counted by the database, which
	// wrote it; the time without a value on the clock of the engine,
	// which wrote that.
	rows, err := r.s.pool.Query(r.ctx, `SELECT host_id, key, error, clock, extract(epoch FROM now() - checked_at)::float8
		FROM mon_item_values WHERE error <> '' AND not_applicable = ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	failing := map[uuid.UUID]map[string]string{}
	for rows.Next() {
		var id uuid.UUID
		var key, text string
		var clock time.Time
		var idle float64
		if err := rows.Scan(&id, &key, &text, &clock, &idle); err != nil {
			return nil, err
		}
		x := hosts[id]
		if x == nil {
			continue
		}
		hi := cfg.hostItems(x)
		it := hi.byKey[key]
		if it == nil {
			continue
		}
		every := itemInterval(cfg, x, hi, it)
		if r.now.Sub(clock) < max(noValueAfter, 2*every) {
			continue
		}
		// Nothing checks it any more: a proxy that is away, a window
		// without data collection. That is not for this count.
		if time.Duration(idle*float64(time.Second)) > 2*every+5*time.Minute {
			continue
		}
		if failing[id] == nil {
			failing[id] = map[string]string{}
		}
		failing[id][key] = text
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []silentHost
	for id, keys := range failing {
		x := hosts[id]
		if _, planned := maintenanceFor(maint, x); planned || x.lifecycle == "maintenance" || x.lifecycle == "draining" {
			continue
		}
		if x.nodeID != nil {
			if alive, err := agentPing(r, x, nil); err == nil && alive != "1" {
				continue
			}
		}
		hi := cfg.hostItems(x)
		sh := silentHost{name: x.name}
		for key, text := range keys {
			if _, too := keys[hi.byKey[key].masterKey]; too {
				continue
			}
			sh.items = append(sh.items, silentItem{key: key, err: text})
		}
		if len(sh.items) == 0 {
			continue
		}
		slices.SortFunc(sh.items, func(a, b silentItem) int { return cmp.Compare(a.key, b.key) })
		out = append(out, sh)
	}
	slices.SortFunc(out, func(a, b silentHost) int {
		return cmp.Or(cmp.Compare(len(b.items), len(a.items)), cmp.Compare(a.name, b.name))
	})
	return out, nil
}

// silentCount is the number of items over all hosts.
func silentCount(hosts []silentHost) int {
	n := 0
	for _, h := range hosts {
		n += len(h.items)
	}
	return n
}

// silentList is the list for an item: per host how many items and the
// first of them with its error, at most limit hosts and then how many more.
func silentList(hosts []silentHost, limit int) string {
	var parts []string
	for i, h := range hosts {
		if i == limit {
			break
		}
		first := h.items[0]
		text := []rune(strings.Join(strings.Fields(first.err), " "))
		if len(text) > noValueError {
			text = append(text[:noValueError], '…')
		}
		parts = append(parts, h.name+": "+strconv.Itoa(len(h.items))+" ("+first.key+": "+string(text)+")")
	}
	list := strings.Join(parts, "; ")
	if len(hosts) > limit {
		return list + " en nog " + strconv.Itoa(len(hosts)-limit) + " andere"
	}
	return list
}

func init() {
	const g = "zelfbewaking"
	addBuiltin("cf.mon.items.failing", "cf.mon.items.failing", g, "Aantal items over alle hosts dat al minstens een half uur en twee van zijn intervallen geen waarde geeft omdat de controle mislukt: een regel op zo'n item meldt niets. Telt niet mee: een item dat niet van toepassing is of dat volgt uit een item zonder waarde, een host in onderhoud en een node waarvan de agent zich niet meldt. In een cluster telt alleen de node met de hoofd-VIP; de andere geven 0, zodat het probleem één keer verschijnt", "", "unsigned",
		func(r *builtinRun, h *engHost, _ []string) (string, error) {
			hosts, err := r.withoutValue(h)
			return itoa(silentCount(hosts)), err
		})
	addBuiltin("cf.mon.items.failing.list", "cf.mon.items.failing.list", g, "De hosts met items zonder waarde, die met de meeste eerst: per host het aantal en het eerste item met zijn fout. Hooguit twintig hosts en dan hoeveel er nog zijn", "", "text",
		func(r *builtinRun, h *engHost, _ []string) (string, error) {
			hosts, err := r.withoutValue(h)
			return silentList(hosts, noValueHosts), err
		})
}
