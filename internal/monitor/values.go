package monitor

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

// itemValue is one row for mon_item_values: a value, the error reading it,
// or why the item does not apply (na).
type itemValue struct {
	ref   itemRef
	value string
	at    time.Time
	err   string
	na    string
}

// valueBatch collects the values of one round. A commit for each value is
// what the database spent most of its time on with many items.
type valueBatch struct {
	mu sync.Mutex
	// layers are written one after the other; an item is in each at most
	// once. The second is only for an error that came after a value: that
	// keeps the value and its time.
	layers [][]itemValue
	last   map[itemRef][2]int // the layer and place of the last row
}

type valueBatchKey struct{}

// maxValueRows is how many values one statement writes.
const maxValueRows = 2000

// batchValues gives a context in which Record keeps the values for the
// database until save is called. In memory they are there at once.
func (s *Service) batchValues(ctx context.Context) (_ context.Context, save func()) {
	b := &valueBatch{last: map[itemRef][2]int{}}
	return context.WithValue(ctx, valueBatchKey{}, b), func() {
		b.mu.Lock()
		layers := b.layers
		b.layers, b.last = nil, map[itemRef][2]int{}
		b.mu.Unlock()
		// The values were read: a stop of the server does not drop them.
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		for _, l := range layers {
			for len(l) > 0 {
				n := min(len(l), maxValueRows)
				s.writeItemValues(c, l[:n])
				l = l[n:]
			}
		}
	}
}

func (b *valueBatch) add(v itemValue) {
	b.mu.Lock()
	defer b.mu.Unlock()
	layer := 0
	if p, ok := b.last[v.ref]; ok {
		old := &b.layers[p[0]][p[1]]
		if v.err == "" || old.err != "" {
			*old = v
			return
		}
		layer = p[0] + 1
	}
	if layer == len(b.layers) {
		b.layers = append(b.layers, nil)
	}
	b.last[v.ref] = [2]int{layer, len(b.layers[layer])}
	b.layers[layer] = append(b.layers[layer], v)
}

// keepValue writes v, or leaves it to the batch of ctx.
func (s *Service) keepValue(ctx context.Context, v itemValue) {
	if b, ok := ctx.Value(valueBatchKey{}).(*valueBatch); ok {
		b.add(v)
		return
	}
	s.writeItemValues(ctx, []itemValue{v})
}

// writeItemValues writes values in one statement. When the database refuses
// one of them, the others are still written.
func (s *Service) writeItemValues(ctx context.Context, list []itemValue) {
	err := s.saveItemValues(ctx, list)
	if err == nil || errors.Is(ctx.Err(), context.Canceled) {
		return
	}
	var pe *pgconn.PgError
	if len(list) > 1 && errors.As(err, &pe) && (pe.Code[:2] == "22" || pe.Code[:2] == "23" || pe.Code[:2] == "40") {
		for _, v := range list {
			s.writeItemValues(ctx, []itemValue{v})
		}
		return
	}
	s.log.Warn("monitoring: saving values failed", "key", list[0].ref.key, "values", len(list), "err", err)
}

func (s *Service) saveItemValues(ctx context.Context, list []itemValue) error {
	n := len(list)
	hosts, keys, values := make([]uuid.UUID, n), make([]string, n), make([]string, n)
	clocks, errs, nas := make([]time.Time, n), make([]string, n), make([]string, n)
	for i, v := range list {
		hosts[i], keys[i], values[i], clocks[i], errs[i], nas[i] = v.ref.host, v.ref.key, v.value, v.at, v.err, v.na
	}
	// A host can be deleted during the round. The order keeps two writers
	// from waiting for each other.
	_, err := s.pool.Exec(ctx, `INSERT INTO mon_item_values (host_id, key, value, clock, error, not_applicable)
		SELECT v.host_id, v.key, v.value, v.clock, v.error, v.na
		FROM unnest($1::uuid[], $2::text[], $3::text[], $4::timestamptz[], $5::text[], $6::text[]) AS v(host_id, key, value, clock, error, na)
		WHERE EXISTS (SELECT 1 FROM mon_hosts h WHERE h.id = v.host_id)
		ORDER BY v.host_id, v.key
		ON CONFLICT (host_id, key) DO UPDATE SET
			value = CASE WHEN EXCLUDED.error = '' THEN EXCLUDED.value ELSE mon_item_values.value END,
			clock = CASE WHEN EXCLUDED.error = '' AND EXCLUDED.not_applicable = '' THEN EXCLUDED.clock ELSE mon_item_values.clock END,
			error = EXCLUDED.error, not_applicable = EXCLUDED.not_applicable, checked_at = now()`,
		hosts, keys, values, clocks, errs, nas)
	return err
}
