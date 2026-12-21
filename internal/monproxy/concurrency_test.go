package monproxy

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

// A slow check does not hold up the other checks of the proxy. Before, the
// proxy answered one request at a time, so one slow website made the
// server give up on the checks behind it and their items got no value: a
// false "site unreachable" on hosts that answered fine.
func TestSlowCheckDoesNotBlockOthers(t *testing.T) {
	e := newKeyEnv(t)
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(3 * time.Second)
	}))
	defer slow.Close()
	opt := Options{DatabaseURL: os.Getenv("CF_TEST_DATABASE_URL"), NATSURL: e.url, Name: "px-slow", Version: "test", StateDir: t.TempDir()}
	go func() { _ = Run(e.ctx, opt, e.log) }()
	e.waitAlive(t, "px-slow")

	nc := e.bus.Conn()
	ask := func(key string) (monitor.CheckResult, time.Duration) {
		data, _ := json.Marshal(monitor.CheckRequest{Key: key, Address: "127.0.0.1", Timeout: 5})
		start := time.Now()
		msg, err := nc.Request(monitor.SubjectCheck("px-slow"), data, 15*time.Second)
		if err != nil {
			t.Errorf("%s: %v", key, err)
			return monitor.CheckResult{}, time.Since(start)
		}
		var res monitor.CheckResult
		_ = json.Unmarshal(msg.Data, &res)
		return res, time.Since(start)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() { ask("http.status[" + slow.URL + "]") })
	}
	time.Sleep(200 * time.Millisecond)
	res, took := ask(fmt.Sprintf("net.tcp.port[,%d]", e.bus.Port()))
	if res.Value != "1" || took > 2*time.Second {
		t.Fatalf("fast check behind slow ones: %+v after %s", res, took)
	}
	wg.Wait()
}
