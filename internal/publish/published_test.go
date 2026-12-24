package publish

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// The names ClusterForge publishes, for the website checks of the
// monitoring: only the proxy hosts it manages, with what NPM said about
// them the last time it was read.
func TestPublishedNames(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	s := NewService(pool, events.NewWriter(store.New(pool), log), log, nil, nil, nil)
	names := func() []PublishedName {
		t.Helper()
		got, err := s.PublishedNames(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	same := func(what string, got, want []PublishedName) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n got  %+v\n want %+v", what, got, want)
		}
	}
	manage := func(id int, domain, desired string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO publish_hosts (npm_host_id, domain, desired) VALUES ($1, $2, $3)`, id, domain, desired); err != nil {
			t.Fatal(err)
		}
	}
	off := npmBool(false)
	npm := NPMRead{Hosts: []NPMHost{
		{ID: 7, DomainNames: []string{"App.example.com", "www.app.example.com"}, CertificateID: json.RawMessage("3")},
		{ID: 8, DomainNames: []string{"intern.example.com"}, CertificateID: json.RawMessage("0"), AccessListID: 2, Enabled: &off},
		{ID: 10, DomainNames: []string{"*.example.com", "shop.example.com", " "}, CertificateID: json.RawMessage("4")},
		// A proxy host that ClusterForge does not manage is somebody else's.
		{ID: 11, DomainNames: []string{"vreemd.example.com"}, CertificateID: json.RawMessage("3")},
		// A name that two proxy hosts carry is given once, from the first.
		{ID: 12, DomainNames: []string{"shop.example.com"}},
	}}

	// Nothing managed: nothing published, whatever NPM lists.
	s.saveRead(ctx, "npm", npm, nil)
	same("nothing managed", names(), []PublishedName{})

	manage(7, "app.example.com", `{"domain_names": ["app.example.com", "www.app.example.com"], "certificate_id": 3}`)
	manage(8, "intern.example.com", `{"domain_names": ["intern.example.com"], "certificate_id": 0, "access_list_id": 2}`)
	manage(9, "weg.example.com", `{"domain_names": ["weg.example.com", "oud.example.com"], "certificate_id": 5, "access_list_id": 1}`)
	manage(10, "shop.example.com", `{"domain_names": ["*.example.com", "shop.example.com"], "certificate_id": 4}`)
	manage(12, "shop.example.com", `{"domain_names": ["shop.example.com"]}`)
	// What ClusterForge keeps without a list of names has the one name.
	manage(13, "kaal.example.com", `{}`)
	want := []PublishedName{
		{Domain: "app.example.com", HTTPS: true, Known: true, On: true},
		{Domain: "intern.example.com", Guarded: true, Known: true},
		// NPM does not list these two proxy hosts: what ClusterForge wants
		// them to be, and nothing about whether they are on.
		{Domain: "kaal.example.com"},
		{Domain: "oud.example.com", HTTPS: true, Guarded: true},
		{Domain: "shop.example.com", HTTPS: true, Known: true, On: true},
		{Domain: "weg.example.com", HTTPS: true, Guarded: true},
		{Domain: "www.app.example.com", HTTPS: true, Known: true, On: true},
	}
	same("managed", names(), want)

	// A read that fails keeps what the last good one said.
	s.saveRead(ctx, "npm", nil, errors.New("NPM: 502"))
	same("after a failed read", names(), want)

	// NPM was never read: every name is given, none is known.
	if _, err := pool.Exec(ctx, `DELETE FROM publish_reads`); err != nil {
		t.Fatal(err)
	}
	for i := range want {
		want[i].Known, want[i].On = false, false
	}
	// The two proxy hosts that want shop.example.com: the lower id gives it.
	same("NPM never read", names(), want)
}
