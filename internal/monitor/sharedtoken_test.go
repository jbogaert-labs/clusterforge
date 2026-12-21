package monitor

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// TestSharedTokenWindDown: a new installation has no shared proxy token;
// one with proxies from before keeps it until it is turned off, which
// deletes it, and turning it on again makes a different one.
func TestSharedTokenWindDown(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	secret := func() string {
		var v []byte
		_ = pool.QueryRow(ctx, `SELECT value FROM server_secrets WHERE name = $1`, TokenSecret).Scan(&v)
		return string(v)
	}

	// New installation: off, no token, and the decision is kept when a
	// proxy shows up later.
	s := NewService(pool, nil, nil)
	if err := s.LoadProxyToken(ctx); err != nil {
		t.Fatal(err)
	}
	if st, err := s.ProxySecuritySettings(ctx); err != nil || st.SharedToken {
		t.Fatalf("new installation: %+v %v", st, err)
	}
	if secret() != "" || s.ProxyAuth("anything") {
		t.Fatal("token on a new installation")
	}
	if _, err := s.hello(ctx, Hello{Name: "cf-01", Hostname: "cf-01", Version: "test"}); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.ProxySecuritySettings(ctx); st.SharedToken || len(st.WithoutKey) != 1 || st.WithoutKey[0] != "cf-01" {
		t.Fatalf("after a proxy: %+v", st)
	}

	// An installation with proxies from before: on by default.
	if _, err := pool.Exec(ctx, `DELETE FROM mon_settings WHERE key = $1`, proxySecurityKey); err != nil {
		t.Fatal(err)
	}
	s = NewService(pool, nil, nil)
	if err := s.LoadProxyToken(ctx); err != nil {
		t.Fatal(err)
	}
	old := secret()
	if old == "" || !s.ProxyAuth(old) {
		t.Fatal("existing installation lost its token")
	}
	// Off is refused while an alive proxy has no key of its own.
	if _, err := s.SaveProxySecurity(ctx, admin, ProxySecurity{SharedToken: false}); err == nil {
		t.Fatal("turned off with a proxy without key")
	}
	if _, err := pool.Exec(ctx, `UPDATE mon_proxies SET last_seen = now() - interval '1 day'`); err != nil {
		t.Fatal(err)
	}
	st, err := s.SaveProxySecurity(ctx, admin, ProxySecurity{SharedToken: false})
	if err != nil || st.SharedToken || len(st.WithoutKey) != 0 {
		t.Fatalf("turn off: %+v %v", st, err)
	}
	if secret() != "" || s.ProxyAuth(old) {
		t.Fatal("token kept after turning it off")
	}
	// On again: a new token, the old one stays useless.
	if _, err := s.SaveProxySecurity(ctx, admin, ProxySecurity{SharedToken: true}); err != nil {
		t.Fatal(err)
	}
	if n := secret(); n == "" || n == old || s.ProxyAuth(old) || !s.ProxyAuth(n) {
		t.Fatal("token not renewed")
	}
}
