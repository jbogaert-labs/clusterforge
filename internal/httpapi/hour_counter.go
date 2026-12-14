package httpapi

import (
	"sync"
	"time"

	"github.com/google/uuid"
)

// hourCounter telt gebeurtenissen per sleutel in emmers van een uur, voor
// de laatste 24 uur (backlog 58). Alleen in het geheugen: na een herstart
// begint het opnieuw, en met twee servers telt elk zijn eigen deel.
type hourCounter struct {
	mu sync.Mutex
	m  map[uuid.UUID]*[24]hourBucket
	// total telt sinds de start, voor een Prometheus-counter (backlog 93).
	total map[uuid.UUID]int64
}

type hourBucket struct {
	hour int64
	n    int
}

func newHourCounter() *hourCounter {
	return &hourCounter{m: map[uuid.UUID]*[24]hourBucket{}, total: map[uuid.UUID]int64{}}
}

// add telt één gebeurtenis en zegt of het de eerste van dit uur is
// (backlog 74: dan komt er één regel in het logboek).
func (c *hourCounter) add(id uuid.UUID, now time.Time) bool {
	h := now.Unix() / 3600
	c.mu.Lock()
	defer c.mu.Unlock()
	b, ok := c.m[id]
	if !ok {
		b = &[24]hourBucket{}
		c.m[id] = b
	}
	slot := &b[h%24]
	if slot.hour != h {
		*slot = hourBucket{hour: h}
	}
	slot.n++
	c.total[id]++
	return slot.n == 1
}

// totals is per sleutel het aantal sinds de start van de server.
func (c *hourCounter) totals() map[uuid.UUID]int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[uuid.UUID]int64, len(c.total))
	for k, v := range c.total {
		out[k] = v
	}
	return out
}

func (c *hourCounter) count(id uuid.UUID, now time.Time) int {
	h := now.Unix() / 3600
	c.mu.Lock()
	defer c.mu.Unlock()
	b, ok := c.m[id]
	if !ok {
		return 0
	}
	n := 0
	for _, slot := range b {
		if h-slot.hour < 24 {
			n += slot.n
		}
	}
	return n
}
