package metrics

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// Een spiegel die niet antwoordt (de node staat uit), houdt het schrijven
// naar de eigen VictoriaMetrics niet op, en krijgt pas na mirrorRetry een
// nieuwe poging (HA 6/12, punt 1).
func TestMirrorDownDoesNotBlock(t *testing.T) {
	var local atomic.Int32
	vm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		local.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer vm.Close()
	release := make(chan struct{})
	var tries atomic.Int32
	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tries.Add(1)
		select {
		case <-release:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer func() { close(release); hang.Close() }()

	i := NewIngester(vm.URL, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	i.SetMirrors(hang.URL)
	for n := range 3 {
		i.queue([]byte("node_load1 1\n"))
		start := time.Now()
		i.Flush(context.Background())
		if d := time.Since(start); d > time.Second {
			t.Fatalf("flush %d duurde %s: de spiegel hield de eigen VictoriaMetrics op", n, d)
		}
	}
	if local.Load() != 3 {
		t.Fatalf("eigen VictoriaMetrics kreeg %d schrijfacties, wil 3", local.Load())
	}
	// Eén schrijver tegelijk per spiegel, ook al hangt hij.
	time.Sleep(100 * time.Millisecond)
	if n := tries.Load(); n != 1 {
		t.Fatalf("spiegel kreeg %d pogingen tegelijk, wil 1", n)
	}
	// Na het mislukken wacht de spiegel; zijn data blijft bewaard.
	deadline := time.Now().Add(mirrorTimeout + 2*time.Second)
	for {
		i.mu.Lock()
		m := *i.mirrors[0]
		i.mu.Unlock()
		if !m.busy && m.failing {
			if m.retryAt.Before(time.Now().Add(mirrorRetry - 5*time.Second)) {
				t.Fatalf("retryAt %s ligt te vroeg", m.retryAt)
			}
			if len(m.pending) != 3*len("node_load1 1\n") {
				t.Fatalf("spiegel bewaart %d bytes, wil %d", len(m.pending), 3*len("node_load1 1\n"))
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("de spiegel werd niet als falend gemarkeerd")
		}
		time.Sleep(50 * time.Millisecond)
	}
	i.queue([]byte("node_load1 2\n"))
	i.Flush(context.Background())
	time.Sleep(100 * time.Millisecond)
	if n := tries.Load(); n != 1 {
		t.Fatalf("spiegel kreeg al een nieuwe poging (%d) binnen mirrorRetry", n)
	}
}
