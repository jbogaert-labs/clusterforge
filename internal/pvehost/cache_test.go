package pvehost

import (
	"encoding/json"
	"testing"
	"time"
)

func TestGetCacheServesStaleListings(t *testing.T) {
	var c getCache
	c.put("k", json.RawMessage(`[1]`))
	now := time.Now()
	if _, fresh, ok := c.lookup("k", now); !fresh || !ok {
		t.Fatal("a new entry must be fresh")
	}
	if v, fresh, ok := c.lookup("k", now.Add(time.Minute)); fresh || !ok || string(v) != "[1]" {
		t.Fatalf("after a minute: %s fresh=%v ok=%v, want stale", v, fresh, ok)
	}
	if _, _, ok := c.lookup("k", now.Add(staleTTL+time.Second)); ok {
		t.Fatal("past staleTTL the entry must be gone")
	}
	if !c.startRefresh("k") || c.startRefresh("k") {
		t.Fatal("only one refresh per key at a time")
	}
	c.doneRefresh("k")
	if !c.startRefresh("k") {
		t.Fatal("a finished refresh frees the key")
	}
}

func TestGetCacheClearWinsOverRunningRefresh(t *testing.T) {
	var c getCache
	gen := c.generation()
	c.clear() // a delete or restore ran while the refresh was under way
	c.putIf(gen, "k", json.RawMessage(`["old"]`))
	if _, _, ok := c.lookup("k", time.Now()); ok {
		t.Fatal("a refresh from before clear must not repopulate the cache")
	}
	c.putIf(c.generation(), "k", json.RawMessage(`["new"]`))
	if v, _, ok := c.lookup("k", time.Now()); !ok || string(v) != `["new"]` {
		t.Fatalf("got %s %v", v, ok)
	}
}

func TestSlowListing(t *testing.T) {
	for path, want := range map[string]bool{
		"/nodes/pve1/storage/pbs/content": true,
		"/nodes/pve1/storage/pbs/status":  false,
		"/cluster/resources":              false,
		"/nodes/pve1/qemu/100/status":     false,
	} {
		if got := slowListing(path); got != want {
			t.Errorf("%s: %v, want %v", path, got, want)
		}
	}
}
