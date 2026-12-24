package monitor

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

type pubWorld struct {
	t     *testing.T
	ctx   context.Context
	s     *Service
	admin events.Actor
}

// newPubWorld is a monitoring with one proxy that is alive.
func newPubWorld(t *testing.T) *pubWorld {
	pool := storetest.DB(t)
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	w := &pubWorld{t: t, ctx: context.Background(), s: NewService(pool, events.NewWriter(store.New(pool), log), log),
		admin: events.Actor{Type: "user", ID: uuid.NewString()}}
	w.exec(`INSERT INTO mon_proxies (name, hostname, address) VALUES ('mon-01', 'mon-01', 'http://192.0.2.9:9428')`)
	return w
}

func (w *pubWorld) exec(q string, args ...any) {
	w.t.Helper()
	if _, err := w.s.pool.Exec(w.ctx, q, args...); err != nil {
		w.t.Fatal(err)
	}
}

// site is a publication with a certificate that NPM lists as on.
func site(domain string) Publication {
	return Publication{Domain: domain, HTTPS: true, Known: true, On: true}
}

func (w *pubWorld) sync(pubs ...Publication) PublicationSync {
	w.t.Helper()
	out, err := w.s.SyncPublicationChecks(w.ctx, pubs)
	if err != nil {
		w.t.Fatal(err)
	}
	return out
}

// did checks what one comparison changed; nil and empty are the same.
func (w *pubWorld) did(what string, got, want PublicationSync) {
	w.t.Helper()
	for _, f := range []struct {
		name      string
		got, want []string
	}{
		{"added", got.Added, want.Added}, {"left", got.Left, want.Left}, {"switched off", got.SwitchedOff, want.SwitchedOff},
		{"switched on", got.SwitchedOn, want.SwitchedOn}, {"moved", got.Moved, want.Moved}, {"tuned", got.Tuned, want.Tuned},
	} {
		if !slices.Equal(f.got, f.want) {
			w.t.Errorf("%s: %s %q, want %q", what, f.name, f.got, f.want)
		}
	}
}

// host gives a host by name.
func (w *pubWorld) host(name string) (Host, bool) {
	w.t.Helper()
	hosts, err := w.s.ListHosts(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	for _, h := range hosts {
		if h.Name == name {
			return h, true
		}
	}
	return Host{}, false
}

func (w *pubWorld) mustHost(name string) Host {
	w.t.Helper()
	h, ok := w.host(name)
	if !ok {
		w.t.Fatalf("no host %q", name)
	}
	return h
}

// hosts are the names of the devices, sorted; on only those that are on.
func (w *pubWorld) hosts(on bool) []string {
	w.t.Helper()
	list, err := w.s.ListHosts(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	out := []string{}
	for _, h := range list {
		if !on || h.Enabled {
			out = append(out, h.Name)
		}
	}
	slices.Sort(out)
	return out
}

func (w *pubWorld) same(what string, got, want []string) {
	w.t.Helper()
	if !slices.Equal(got, want) {
		w.t.Errorf("%s: %q, want %q", what, got, want)
	}
}

func macroOf(h Host, name string) string {
	for _, m := range h.Macros {
		if m.Macro == name {
			return m.Value
		}
	}
	return ""
}

// kept is what ClusterForge remembers about the check of a name: "none"
// without a row, else the name of its host ("-" without), its address, and
// the three flags.
func (w *pubWorld) kept(domain string) string {
	w.t.Helper()
	var host, addr string
	var guarded, published, off bool
	err := w.s.pool.QueryRow(w.ctx, `SELECT coalesce(h.name, '-'), c.url, c.guarded, c.published, c.switched_off
		FROM mon_publication_checks c LEFT JOIN mon_hosts h ON h.id = c.host_id WHERE c.domain = $1`, domain).Scan(&host, &addr, &guarded, &published, &off)
	if err != nil {
		return "none"
	}
	out := host + " " + addr
	if guarded {
		out += " guarded"
	}
	if published {
		out += " published"
	}
	if off {
		out += " off"
	}
	return out
}

// switchHost is an administrator switching a host by hand.
func (w *pubWorld) switchHost(name string, on bool) {
	w.t.Helper()
	h := w.mustHost(name)
	if _, err := w.s.UpdateHost(w.ctx, w.admin, h.ID, HostInput{Name: h.Name, Address: h.Address, Mode: h.Mode, Macros: h.Macros, Tags: h.Tags, Enabled: &on}); err != nil {
		w.t.Fatal(err)
	}
}

// events are the lines the plugin wrote in the audit log, oldest first.
func (w *pubWorld) events() []string {
	w.t.Helper()
	rows, err := w.s.pool.Query(w.ctx, `SELECT action || ' ' || coalesce(payload->>'domain', '') || ' ' || coalesce(payload->>'name', '') || ' ' || coalesce(payload->>'enabled', '')
		FROM events WHERE action LIKE 'monitor.site_check_%' AND actor_type = 'system' AND actor_id = 'publication-checks' ORDER BY id`)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			w.t.Fatal(err)
		}
		out = append(out, line)
	}
	return out
}

// Every name that ClusterForge publishes gets a host with the website
// template, once, and only while something can measure it.
func TestPublicationChecksAreMade(t *testing.T) {
	w := newPubWorld(t)
	app, plain, guarded := site("app.example.com"), site("plain.example.com"), site("guarded.example.com")
	plain.HTTPS = false
	guarded.Guarded = true

	// No proxy that is alive: a check nothing measures would only call the
	// site unreachable. Nothing is made and nothing is remembered.
	w.exec(`UPDATE mon_proxies SET last_seen = now() - interval '1 hour'`)
	w.did("no proxy", w.sync(app), PublicationSync{})
	w.same("no proxy", w.hosts(false), []string{})
	if got := w.kept("app.example.com"); got != "none" {
		t.Errorf("without a proxy the name was remembered: %s", got)
	}
	w.exec(`UPDATE mon_proxies SET last_seen = now()`)

	w.did("first", w.sync(app, plain, guarded), PublicationSync{Added: []string{"app.example.com", "plain.example.com", "guarded.example.com"}})
	w.same("first", w.hosts(true), []string{"app.example.com", "guarded.example.com", "plain.example.com"})
	h := w.mustHost("app.example.com")
	if h.Address != "app.example.com" || h.Mode != "cf" || h.Kind != "device" || !slices.Equal(h.Templates, []string{TemplateWebsite}) ||
		!slices.Equal(h.Tags, []Tag{{Tag: "source", Value: "publication"}}) {
		t.Errorf("the host of a publication: %+v", h)
	}
	if got := macroOf(h, "{$WEB.URL}"); got != "https://app.example.com/" {
		t.Errorf("address of the check: %q", got)
	}
	// The codes of the template hold where nothing stands before the site.
	if got := macroOf(h, "{$WEB.STATUS.OK}"); got != "" {
		t.Errorf("a publication without an access list got its own codes: %q", got)
	}
	if got := w.kept("app.example.com"); got != "app.example.com https://app.example.com/ published" {
		t.Errorf("kept: %s", got)
	}
	// It has its proxy at once: its first check is measured.
	if h.Proxy != "mon-01" {
		t.Errorf("the new host has proxy %q", h.Proxy)
	}
	// Without a certificate the site is asked over http.
	if got := macroOf(w.mustHost("plain.example.com"), "{$WEB.URL}"); got != "http://plain.example.com/" {
		t.Errorf("a publication without a certificate: %q", got)
	}
	// Behind an access list of NPM, 401 and 403 are an answer too.
	if got := macroOf(w.mustHost("guarded.example.com"), "{$WEB.STATUS.OK}"); got != "200-399,401,403" {
		t.Errorf("a publication behind an access list: %q", got)
	}
	if got := w.kept("guarded.example.com"); got != "guarded.example.com https://guarded.example.com/ guarded published" {
		t.Errorf("kept: %s", got)
	}
	w.same("events", w.events(), []string{
		"monitor.site_check_added app.example.com app.example.com ",
		"monitor.site_check_added plain.example.com plain.example.com ",
		"monitor.site_check_added guarded.example.com guarded.example.com ",
	})

	// The same publications again: nothing changes, and a name that is given
	// twice counts once.
	w.did("again", w.sync(app, plain, guarded, app), PublicationSync{})
	w.same("again", w.hosts(false), []string{"app.example.com", "guarded.example.com", "plain.example.com"})

	// A publication that is off, or that NPM does not list, has nothing to
	// ask yet. It gets its check once it is on.
	off, lost := site("off.example.com"), site("lost.example.com")
	off.On, lost.Known = false, false
	w.did("not on", w.sync(app, plain, guarded, off, lost, Publication{Known: true, On: true}), PublicationSync{})
	if got := w.kept("off.example.com") + " " + w.kept("lost.example.com"); got != "none none" {
		t.Errorf("a publication that is not on was remembered: %s", got)
	}
	off.On = true
	w.did("on now", w.sync(app, plain, guarded, off, lost), PublicationSync{Added: []string{"off.example.com"}})
}

// A site that a host watches already keeps only that check, and a name that
// another host has does not stop the check.
func TestPublicationChecksLeaveWhatIsThere(t *testing.T) {
	w := newPubWorld(t)
	// A website check made by hand, under a name of its own and on a page
	// of its own.
	if _, err := w.s.AddDevice(w.ctx, w.admin, DeviceInput{Name: "Winkel", Web: &WebCheck{URL: "https://Shop.example.com/kassa"}}); err != nil {
		t.Fatal(err)
	}
	// A device that only answers ping, called as the site is, with capitals
	// of its own: two hosts that differ by a capital would look the same.
	if _, err := w.s.AddDevice(w.ctx, w.admin, DeviceInput{Name: "NAS.example.com", Address: "192.0.2.20", Ping: true}); err != nil {
		t.Fatal(err)
	}
	// And one where the name with the addition is taken too.
	for _, name := range []string{"vol.example.com", "vol.example.com (site)"} {
		if _, err := w.s.AddDevice(w.ctx, w.admin, DeviceInput{Name: name, Address: "192.0.2.21", Ping: true}); err != nil {
			t.Fatal(err)
		}
	}
	before := w.hosts(false)

	pubs := []Publication{site("shop.example.com"), site("nas.example.com"), site("vol.example.com"), site("bad name.example.com"), site("ok.example.com")}
	w.did("first", w.sync(pubs...), PublicationSync{
		Added: []string{"nas.example.com", "ok.example.com"},
		Left:  []string{"shop.example.com", "vol.example.com", "bad name.example.com"},
	})
	w.same("hosts", w.hosts(false), slices.Sorted(slices.Values(append(slices.Clone(before), "nas.example.com (site)", "ok.example.com"))))
	// The check of the site, next to the device with its name.
	h := w.mustHost("nas.example.com (site)")
	if h.Address != "nas.example.com" || macroOf(h, "{$WEB.URL}") != "https://nas.example.com/" {
		t.Errorf("the check next to a host with the name of the site: %+v", h)
	}
	if got := w.kept("nas.example.com"); got != "nas.example.com (site) https://nas.example.com/ published" {
		t.Errorf("kept: %s", got)
	}
	// What is left alone is remembered without a host, so it is not looked
	// at again every minute.
	for _, d := range []string{"shop.example.com", "vol.example.com", "bad name.example.com"} {
		if got := w.kept(d); got != "-  published" {
			t.Errorf("%s: kept %s", d, got)
		}
	}
	w.did("again", w.sync(pubs...), PublicationSync{})

	// The check made by hand goes: the site still gets none by itself.
	w.exec(`DELETE FROM mon_hosts WHERE name = 'Winkel'`)
	w.did("their check gone", w.sync(pubs...), PublicationSync{})
	if _, ok := w.host("shop.example.com"); ok {
		t.Error("a site that was left alone got a check after all")
	}
	// Once the name is no longer published, it is forgotten; published
	// again, it is a new publication.
	w.did("not published", w.sync(pubs[1:]...), PublicationSync{})
	if got := w.kept("shop.example.com"); got != "none" {
		t.Errorf("a name that is no longer published is still kept: %s", got)
	}
	w.did("published again", w.sync(pubs...), PublicationSync{Added: []string{"shop.example.com"}})
}

// The check follows its publication off and on, and never against what an
// administrator did.
func TestPublicationChecksFollowThePublication(t *testing.T) {
	w := newPubWorld(t)
	a, b := site("a.example.com"), site("b.example.com")
	w.sync(a, b)
	off := a
	off.On = false

	// Switched off in NPM: the check goes off. Its host stays.
	w.did("off", w.sync(off, b), PublicationSync{SwitchedOff: []string{"a.example.com"}})
	w.same("off", w.hosts(true), []string{"b.example.com"})
	w.same("off, all", w.hosts(false), []string{"a.example.com", "b.example.com"})
	if got := w.kept("a.example.com"); got != "a.example.com https://a.example.com/ off" {
		t.Errorf("kept: %s", got)
	}
	w.did("still off", w.sync(off, b), PublicationSync{})
	// NPM does not list it for a while: nothing is known, nothing changes.
	lost := a
	lost.Known = false
	w.did("not listed", w.sync(lost, b), PublicationSync{})
	w.same("not listed", w.hosts(true), []string{"b.example.com"})
	// Back on: the check too.
	w.did("on", w.sync(a, b), PublicationSync{SwitchedOn: []string{"a.example.com"}})
	w.same("on", w.hosts(true), []string{"a.example.com", "b.example.com"})
	if got := w.kept("a.example.com"); got != "a.example.com https://a.example.com/ published" {
		t.Errorf("kept: %s", got)
	}

	// A publication that NPM does not list while its check is on keeps the
	// check: when NPM lost its proxy hosts, the check is what says so.
	w.did("not listed, on", w.sync(lost, b), PublicationSync{})
	w.same("not listed, on", w.hosts(true), []string{"a.example.com", "b.example.com"})

	// No longer published by ClusterForge: off, and on again when it is back.
	w.did("gone", w.sync(b), PublicationSync{SwitchedOff: []string{"a.example.com"}})
	w.did("still gone", w.sync(b), PublicationSync{})
	w.did("back", w.sync(a, b), PublicationSync{SwitchedOn: []string{"a.example.com"}})
	w.same("events", w.events()[2:], []string{
		"monitor.site_check_switched a.example.com a.example.com false",
		"monitor.site_check_switched a.example.com a.example.com true",
		"monitor.site_check_switched a.example.com a.example.com false",
		"monitor.site_check_switched a.example.com a.example.com true",
	})

	// An administrator switches the host off: when the publication goes
	// off and comes back, the host is still off.
	w.switchHost("a.example.com", false)
	w.did("off by hand", w.sync(a, b), PublicationSync{})
	w.did("off by hand, publication off", w.sync(off, b), PublicationSync{})
	if got := w.kept("a.example.com"); got != "a.example.com https://a.example.com/" {
		t.Errorf("kept: %s", got)
	}
	w.did("off by hand, publication back", w.sync(a, b), PublicationSync{})
	w.same("off by hand", w.hosts(true), []string{"b.example.com"})

	// ClusterForge switched the host off and an administrator switches it
	// on while the publication is off: it stays on, and it is not switched
	// when the publication comes back.
	w.switchHost("a.example.com", true)
	w.did("off again", w.sync(off, b), PublicationSync{SwitchedOff: []string{"a.example.com"}})
	w.switchHost("a.example.com", true)
	w.did("on by hand", w.sync(off, b), PublicationSync{})
	w.same("on by hand", w.hosts(true), []string{"a.example.com", "b.example.com"})
	w.did("on by hand, publication back", w.sync(a, b), PublicationSync{})
	// Switched off by ClusterForge, then on and off again by hand: the last
	// word was the administrator's, so the host is still off when the
	// publication comes back.
	w.did("off a third time", w.sync(off, b), PublicationSync{SwitchedOff: []string{"a.example.com"}})
	w.switchHost("a.example.com", true)
	w.switchHost("a.example.com", false)
	if got := w.kept("a.example.com"); got != "a.example.com https://a.example.com/" {
		t.Errorf("kept after on and off by hand: %s", got)
	}
	w.did("on and off by hand, publication back", w.sync(a, b), PublicationSync{})
	w.same("on and off by hand", w.hosts(true), []string{"b.example.com"})
	// Once an administrator switched the host on again, a publication that
	// goes off is followed as before.
	w.switchHost("a.example.com", true)
	w.did("off once more", w.sync(off, b), PublicationSync{SwitchedOff: []string{"a.example.com"}})
	w.same("off once more", w.hosts(true), []string{"b.example.com"})

	// The host is removed: it does not come back while the name is
	// published, and the name is forgotten once it is not.
	w.exec(`DELETE FROM mon_hosts WHERE name = 'b.example.com'`)
	w.did("removed", w.sync(a, b), PublicationSync{SwitchedOn: []string{"a.example.com"}})
	if _, ok := w.host("b.example.com"); ok {
		t.Error("a check that was removed came back")
	}
	if got := w.kept("b.example.com"); got != "- https://b.example.com/ published" {
		t.Errorf("kept: %s", got)
	}
	bOff := b
	bOff.On = false
	w.did("removed, publication off and on", w.sync(a, bOff), PublicationSync{})
	w.did("removed, publication on", w.sync(a, b), PublicationSync{})
	w.did("removed, not published", w.sync(a), PublicationSync{})
	if got := w.kept("b.example.com"); got != "none" {
		t.Errorf("kept after the name went: %s", got)
	}
	w.did("published anew", w.sync(a, b), PublicationSync{Added: []string{"b.example.com"}})
}

// The address of the check follows a publication that gets or loses its
// certificate, until an administrator gives the check another address.
func TestPublicationChecksFollowTheCertificate(t *testing.T) {
	w := newPubWorld(t)
	a := site("a.example.com")
	a.HTTPS = false
	w.sync(a)
	// What an administrator set on the host next to the address stays as it
	// is stored, in its place: only the address changes.
	h := w.mustHost("a.example.com")
	macros := append([]Macro{{Macro: "{$WEB.TIME.MAX}", Value: "10", Description: "trage site"}}, h.Macros...)
	macros = append(macros, Macro{Macro: "{$SECRET}", Value: "geheim", Secret: true})
	if _, err := w.s.UpdateHost(w.ctx, w.admin, h.ID, HostInput{Name: h.Name, Address: h.Address, Mode: h.Mode, Macros: macros, Tags: h.Tags}); err != nil {
		t.Fatal(err)
	}
	stored := func() string {
		t.Helper()
		var raw string
		if err := w.s.pool.QueryRow(w.ctx, `SELECT macros::text FROM mon_hosts WHERE id = $1`, h.ID).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		return raw
	}
	before := stored()
	if !strings.Contains(before, `"http://a.example.com/"`) {
		t.Fatalf("stored macros: %s", before)
	}

	a.HTTPS = true
	w.did("certificate", w.sync(a), PublicationSync{Moved: []string{"a.example.com"}})
	if got, want := stored(), strings.Replace(before, `"http://a.example.com/"`, `"https://a.example.com/"`, 1); got != want {
		t.Errorf("stored macros after the move:\n got  %s\n want %s", got, want)
	}
	if got := macroOf(w.mustHost("a.example.com"), "{$WEB.URL}"); got != "https://a.example.com/" {
		t.Errorf("address after the certificate came: %q", got)
	}
	if got := w.kept("a.example.com"); got != "a.example.com https://a.example.com/ published" {
		t.Errorf("kept: %s", got)
	}
	w.did("again", w.sync(a), PublicationSync{})

	// A publication that is off is not followed: its check is off too.
	off := a
	off.On, off.HTTPS = false, false
	w.did("off", w.sync(off), PublicationSync{SwitchedOff: []string{"a.example.com"}})
	if got := macroOf(w.mustHost("a.example.com"), "{$WEB.URL}"); got != "https://a.example.com/" {
		t.Errorf("the address of a check that is off moved: %q", got)
	}
	// Back on without its certificate: on, and over http.
	a.HTTPS = false
	w.did("on, no certificate", w.sync(a), PublicationSync{SwitchedOn: []string{"a.example.com"}, Moved: []string{"a.example.com"}})
	if got := macroOf(w.mustHost("a.example.com"), "{$WEB.URL}"); got != "http://a.example.com/" {
		t.Errorf("address: %q", got)
	}

	// The administrator points the check at the page that matters: it is
	// theirs from then on.
	h = w.mustHost("a.example.com")
	for i := range h.Macros {
		if h.Macros[i].Macro == "{$WEB.URL}" {
			h.Macros[i].Value = "http://a.example.com/login"
		}
	}
	if _, err := w.s.UpdateHost(w.ctx, w.admin, h.ID, HostInput{Name: h.Name, Address: h.Address, Mode: h.Mode, Macros: h.Macros, Tags: h.Tags}); err != nil {
		t.Fatal(err)
	}
	a.HTTPS = true
	w.did("own address", w.sync(a), PublicationSync{})
	if got := macroOf(w.mustHost("a.example.com"), "{$WEB.URL}"); got != "http://a.example.com/login" {
		t.Errorf("an address set by hand was replaced: %q", got)
	}
}

// The codes of the check follow the access list of the publication, until an
// administrator gives the check codes of their own.
func TestPublicationChecksFollowTheAccessList(t *testing.T) {
	w := newPubWorld(t)
	a, b := site("a.example.com"), site("b.example.com")
	b.Guarded = true
	w.sync(a, b)
	codes := func(name string) string {
		t.Helper()
		return macroOf(w.mustHost(name), "{$WEB.STATUS.OK}")
	}
	setCodes := func(name, value string) {
		t.Helper()
		h := w.mustHost(name)
		macros := []Macro{}
		for _, m := range h.Macros {
			if m.Macro != "{$WEB.STATUS.OK}" {
				macros = append(macros, m)
			}
		}
		macros = append(macros, Macro{Macro: "{$WEB.STATUS.OK}", Value: value})
		if _, err := w.s.UpdateHost(w.ctx, w.admin, h.ID, HostInput{Name: h.Name, Address: h.Address, Mode: h.Mode, Macros: macros, Tags: h.Tags}); err != nil {
			t.Fatal(err)
		}
	}

	// An access list comes before a: 401 and 403 are an answer from now on.
	a.Guarded = true
	w.did("list added", w.sync(a, b), PublicationSync{Tuned: []string{"a.example.com"}})
	h := w.mustHost("a.example.com")
	if len(h.Macros) != 2 || h.Macros[0].Macro != "{$WEB.URL}" || h.Macros[0].Value != "https://a.example.com/" ||
		h.Macros[1] != (Macro{Macro: "{$WEB.STATUS.OK}", Value: "200-399,401,403"}) {
		t.Errorf("macros after the list came: %+v", h.Macros)
	}
	if got := w.kept("a.example.com"); got != "a.example.com https://a.example.com/ guarded published" {
		t.Errorf("kept: %s", got)
	}
	w.did("again", w.sync(a, b), PublicationSync{})

	// The list of b goes: the codes of the template hold again.
	b.Guarded = false
	w.did("list gone", w.sync(a, b), PublicationSync{Tuned: []string{"b.example.com"}})
	h = w.mustHost("b.example.com")
	if len(h.Macros) != 1 || h.Macros[0].Macro != "{$WEB.URL}" || h.Macros[0].Value != "https://b.example.com/" {
		t.Errorf("macros after the list went: %+v", h.Macros)
	}
	if got := w.kept("b.example.com"); got != "b.example.com https://b.example.com/ published" {
		t.Errorf("kept: %s", got)
	}
	w.did("again", w.sync(a, b), PublicationSync{})

	// A publication that is off is not followed; it is when it is on again.
	off := b
	off.On, off.Guarded = false, true
	w.did("off, list added", w.sync(a, off), PublicationSync{SwitchedOff: []string{"b.example.com"}})
	if got := codes("b.example.com"); got != "" {
		t.Errorf("the codes of a check that is off changed: %q", got)
	}
	b.Guarded = true
	w.did("on, list added", w.sync(a, b), PublicationSync{SwitchedOn: []string{"b.example.com"}, Tuned: []string{"b.example.com"}})
	if got := codes("b.example.com"); got != "200-399,401,403" {
		t.Errorf("codes: %q", got)
	}

	// Codes set by hand stay, whichever way the list goes.
	setCodes("a.example.com", "200-399,401")
	a.Guarded = false
	w.did("own codes, list gone", w.sync(a, b), PublicationSync{})
	if got := codes("a.example.com"); got != "200-399,401" {
		t.Errorf("codes set by hand were removed: %q", got)
	}
	if got := w.kept("a.example.com"); got != "a.example.com https://a.example.com/ published" {
		t.Errorf("kept: %s", got)
	}
	a.Guarded = true
	w.did("own codes, list back", w.sync(a, b), PublicationSync{})
	if got := codes("a.example.com"); got != "200-399,401" {
		t.Errorf("codes set by hand were replaced: %q", got)
	}
	// Seen once, it is not tried again every minute.
	if got := w.kept("a.example.com"); got != "a.example.com https://a.example.com/ guarded published" {
		t.Errorf("kept: %s", got)
	}
	// And the codes ClusterForge gave, changed by hand afterwards, are not
	// taken away when the list goes.
	setCodes("b.example.com", "200-499")
	b.Guarded = false
	w.did("changed codes, list gone", w.sync(a, b), PublicationSync{})
	if got := codes("b.example.com"); got != "200-499" {
		t.Errorf("codes changed by hand were removed: %q", got)
	}
}

// When NPM goes down, every published site stops answering at once. The rule
// of the website template then fires on all their hosts, and the monitoring
// groups them: one alert that counts the sites, not an alert per site.
func TestPublicationChecksOfOneOutageAlertOnce(t *testing.T) {
	w := newPubWorld(t)
	names := []string{"a.example.com", "b.example.com", "c.example.com", "d.example.com"}
	var pubs []Publication
	for _, n := range names {
		pubs = append(pubs, site(n))
	}
	w.sync(pubs...)
	now := time.Now()
	w.s.eng.started = now.Add(-time.Hour)
	round := func(answers bool) {
		t.Helper()
		now = now.Add(time.Minute)
		if answers {
			for _, n := range names {
				w.s.Record(w.ctx, w.mustHost(n).ID, "http.status[{$WEB.URL}]", now, "200", "")
			}
		}
		if err := w.s.Tick(w.ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	payloads := func(action string) []map[string]any {
		t.Helper()
		rows, err := w.s.pool.Query(w.ctx, `SELECT payload FROM events WHERE action = $1 ORDER BY id`, action)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []map[string]any
		for rows.Next() {
			var p map[string]any
			if err := rows.Scan(&p); err != nil {
				t.Fatal(err)
			}
			out = append(out, p)
		}
		return out
	}
	round(true)
	round(true)
	if open, _ := w.s.ListProblems(w.ctx, false, 0); len(open) != 0 {
		t.Fatalf("problems while every site answers: %+v", open)
	}
	// Nothing answers any more.
	for i := 0; i < 6; i++ {
		round(false)
	}
	open, err := w.s.ListProblems(w.ctx, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(open) != len(names) {
		t.Fatalf("%d problems, want one for each of the %d sites: %+v", len(open), len(names), open)
	}
	for _, p := range open {
		if p.Name != "Site onbereikbaar" || p.Severity != 4 {
			t.Errorf("problem %q of severity %d on %s", p.Name, p.Severity, p.HostName)
		}
	}
	single := 0
	for _, p := range payloads(EventProblemOpened) {
		if p["notify"] == true {
			single++
		}
	}
	grouped := payloads(EventProblemGrouped)
	if single != 0 || len(grouped) != 1 || grouped[0]["name"] != "Site onbereikbaar" || grouped[0]["count"] != float64(len(names)) || grouped[0]["notify"] != true {
		t.Errorf("%d alerts of one site and group alerts %+v, want one group alert for the %d sites", single, grouped, len(names))
	}
}

// The engine looks at the publications once a minute while the plugin is on,
// and a round of the engine does so too.
func TestPublicationStep(t *testing.T) {
	w := newPubWorld(t)
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	step := func() error { return w.s.publicationStep(w.ctx, now) }
	asked := 0
	pubs := []Publication{site("a.example.com")}
	var fail error
	list := func(context.Context) ([]Publication, error) {
		asked++
		return pubs, fail
	}

	if err := step(); err != nil {
		t.Fatal(err)
	}
	on := false
	w.s.SetPublications(func() bool { return on }, list)
	if err := step(); err != nil || asked != 0 {
		t.Fatalf("with the plugin off the publications were read %d times (%v)", asked, err)
	}
	w.same("the plugin off", w.hosts(false), []string{})

	on = true
	if err := step(); err != nil || asked != 1 {
		t.Fatalf("with the plugin on: asked %d times (%v)", asked, err)
	}
	w.same("the plugin on", w.hosts(false), []string{"a.example.com"})
	// It does not look again at once; when the minute is up, it does. The
	// minute is written out: it is what the documentation promises.
	now = now.Add(59 * time.Second)
	if _ = step(); asked != 1 {
		t.Errorf("looked again too soon (%d)", asked)
	}
	now = now.Add(time.Second)
	if _ = step(); asked != 2 {
		t.Errorf("did not look again when the time was up (%d)", asked)
	}
	// A clock that was set back does not keep it waiting.
	now = now.Add(-time.Hour)
	if _ = step(); asked != 3 {
		t.Errorf("did not look after the clock went back (%d)", asked)
	}

	// The publications cannot be read: the step says so and changes nothing.
	fail = errors.New("database weg")
	pubs = nil
	now = now.Add(publicationEvery)
	if err := step(); !errors.Is(err, fail) {
		t.Errorf("a failed read: %v", err)
	}
	w.same("after a failed read", w.hosts(true), []string{"a.example.com"})
	fail = nil

	// A round of the engine looks too, before it reads what applies where:
	// the new host is part of that round.
	pubs = []Publication{site("a.example.com"), site("b.example.com")}
	now = now.Add(publicationEvery)
	if err := w.s.Tick(w.ctx, now); err != nil {
		t.Fatal(err)
	}
	w.same("a round of the engine", w.hosts(true), []string{"a.example.com", "b.example.com"})

	// The plugin off: nothing is read and nothing changes, also not for a
	// publication that went away.
	on = false
	pubs = nil
	now = now.Add(publicationEvery)
	before := asked
	if err := step(); err != nil || asked != before {
		t.Errorf("the plugin off again: asked %d times more (%v)", asked-before, err)
	}
	w.same("the plugin off again", w.hosts(true), []string{"a.example.com", "b.example.com"})
}
