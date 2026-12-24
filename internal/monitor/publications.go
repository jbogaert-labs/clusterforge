package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// A website check for every publication (plugin publicatiecheck). What
// ClusterForge publishes through NPM is what visitors use, and no check asked
// those sites whether they answer unless someone added one by hand for each.
// With the plugin on, the engine keeps the checks in step with the
// publications:
//
//   - Every name of a proxy host that ClusterForge manages gets a host with
//     the template ClusterForge website, as adding a device with a website
//     check makes it: does the site answer, how fast, and how long is its
//     certificate still valid.
//   - A publication that goes off in NPM, or that ClusterForge no longer
//     publishes, has its check switched off, and on again when the
//     publication is back. A host is never removed.
//   - The check follows a publication that gets or loses its certificate or
//     its access list, so neither raises an alarm about a site that works.
//   - What an administrator decides stays. A check that was removed does not
//     come back, a host that was switched by hand is not switched back, an
//     address or codes that were set by hand are kept, and a site that
//     already had a website check keeps only that one.

// PublicationPlugin is the plugin that gives every name ClusterForge
// publishes through NPM a website check.
const PublicationPlugin = "publicatiecheck"

// Events of the plugin.
const (
	EventPublicationCheckAdded = "monitor.site_check_added"
	// EventPublicationCheckSwitched records the plugin switching one of its
	// own checks off (the publication went off or away) or on again.
	EventPublicationCheckSwitched = "monitor.site_check_switched"
)

// publicationEvery is how often the engine compares the checks with the
// publications. With the round of the engine on top, a new publication has
// its check within two minutes.
const publicationEvery = time.Minute

// publicationGuardedOK are the HTTP codes that are fine for a publication
// behind an access list of NPM. The check has no login and may come from an
// address the list does not allow, so 401 and 403 say that NPM answers and
// guards the site.
const publicationGuardedOK = "200-399,401,403"

// publicationTag marks the hosts ClusterForge made for a publication, for
// alert actions and services that are about the published sites.
var publicationTag = Tag{Tag: "source", Value: "publication"}

// publicationActor is who the plugin acts as in the audit log.
var publicationActor = events.Actor{Type: "system", ID: "publication-checks"}

// Publication is one name that ClusterForge publishes through NPM.
type Publication struct {
	// Domain is the name, in lower case.
	Domain string
	// HTTPS says the publication has a certificate, Guarded that an access
	// list of NPM stands before it.
	HTTPS, Guarded bool
	// Known says NPM listed the publication when ClusterForge last read it,
	// and On that it was switched on then.
	Known, On bool
}

// url is the address a visitor opens.
func (p Publication) url() string {
	scheme := "http"
	if p.HTTPS {
		scheme = "https"
	}
	return scheme + "://" + p.Domain + "/"
}

// publicationHook is what the plugin needs from outside the monitoring.
type publicationHook struct {
	mu sync.Mutex
	// on says whether the plugin is on; nil is off.
	on func() bool
	// list gives the names ClusterForge publishes.
	list func(context.Context) ([]Publication, error)
	// at is when the engine last looked.
	at time.Time
}

// SetPublications sets whether the plugin is on, and how to read what
// ClusterForge publishes.
func (s *Service) SetPublications(on func() bool, list func(context.Context) ([]Publication, error)) {
	s.pubs.mu.Lock()
	defer s.pubs.mu.Unlock()
	s.pubs.on, s.pubs.list = on, list
}

// publicationStep compares the checks with the publications, at most once
// every publicationEvery, while the plugin is on.
func (s *Service) publicationStep(ctx context.Context, now time.Time) error {
	s.pubs.mu.Lock()
	on, list := s.pubs.on, s.pubs.list
	// A clock that was set back does not make the engine wait for it.
	since := now.Sub(s.pubs.at)
	due := on != nil && list != nil && on() && (since >= publicationEvery || since < 0)
	if due {
		s.pubs.at = now
	}
	s.pubs.mu.Unlock()
	if !due {
		return nil
	}
	pubs, err := list(ctx)
	if err != nil {
		return err
	}
	_, err = s.SyncPublicationChecks(ctx, pubs)
	return err
}

// PublicationSync is what one comparison of the checks with the publications
// changed, by name of the publication.
type PublicationSync struct {
	// Added got a check. Left are left alone from now on: their site had a
	// website check already, or their name cannot be a host.
	Added, Left []string
	// SwitchedOff and SwitchedOn had their check switched. Moved had the
	// address of its check follow the certificate of the publication, Tuned
	// its codes follow the access list.
	SwitchedOff, SwitchedOn, Moved, Tuned []string
}

// publicationCheck is what ClusterForge keeps about the check of one name.
type publicationCheck struct {
	domain string
	// host is the host of the check; nil when an administrator removed it,
	// or when the name was left alone.
	host *uuid.UUID
	// url is the address ClusterForge gave the check.
	url string
	// guarded: the publication stood behind an access list the last time.
	guarded bool
	// published: the publication was on the last time; off: ClusterForge
	// switched the host off and nobody switched it since.
	published, off bool
}

// SyncPublicationChecks brings the website checks in step with what
// ClusterForge publishes:
//
//   - A name that is published and on, and that ClusterForge has not seen
//     before, gets a host with the template ClusterForge website. A site that
//     a host watches already gets none, and that is remembered too.
//   - A publication that went off in NPM or that is no longer in pubs has its
//     host switched off; one that came back has it switched on again, when
//     ClusterForge was the one that switched it off. This happens when the
//     publication changes, not while it stays as it is, so a host that an
//     administrator switches in between keeps the state it was given.
//   - A check whose address is still the one ClusterForge gave it follows a
//     publication that gets or loses its certificate, and one whose codes
//     are still the ones it was given follows the access list.
//
// A publication that NPM did not list (Known is false) keeps its check as it
// is: when NPM lost its proxy hosts, the check is what says so. New checks
// wait until a monitoring proxy is alive, because a check that nothing
// measures only reports a site as unreachable.
func (s *Service) SyncPublicationChecks(ctx context.Context, pubs []Publication) (PublicationSync, error) {
	var out PublicationSync
	checks, err := s.publicationChecks(ctx)
	if err != nil {
		return out, err
	}
	published := map[string]bool{}
	var fresh []Publication
	for _, p := range pubs {
		if p.Domain == "" || published[p.Domain] {
			continue
		}
		published[p.Domain] = true
		c, seen := checks[p.Domain]
		switch {
		case !seen:
			// A publication that is off has nothing to ask yet.
			if p.Known && p.On {
				fresh = append(fresh, p)
			}
		case c.host == nil || !p.Known:
			// Without a host the administrator decided, and what NPM does
			// not list keeps its check as it is.
		default:
			if err := s.followPublication(ctx, c, p.On, &out); err != nil {
				return out, err
			}
			if !p.On {
				continue
			}
			if err := s.movePublicationCheck(ctx, c, p.url(), &out); err != nil {
				return out, err
			}
			if err := s.tunePublicationCheck(ctx, c, p.Guarded, &out); err != nil {
				return out, err
			}
		}
	}
	gone := make([]string, 0, len(checks))
	for domain := range checks {
		if !published[domain] {
			gone = append(gone, domain)
		}
	}
	sort.Strings(gone)
	for _, domain := range gone {
		c := checks[domain]
		if c.host == nil {
			// Nothing is left of it: when the name is published again later,
			// it starts anew.
			if _, err := s.pool.Exec(ctx, `DELETE FROM mon_publication_checks WHERE domain = $1 AND host_id IS NULL`, domain); err != nil {
				return out, err
			}
			continue
		}
		if err := s.followPublication(ctx, c, false, &out); err != nil {
			return out, err
		}
	}
	if len(fresh) == 0 {
		return out, nil
	}
	return out, s.addPublicationChecks(ctx, fresh, &out)
}

// publicationChecks reads what ClusterForge keeps about the checks, by name.
func (s *Service) publicationChecks(ctx context.Context) (map[string]publicationCheck, error) {
	rows, err := s.pool.Query(ctx, `SELECT domain, host_id, url, guarded, published, switched_off FROM mon_publication_checks`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]publicationCheck{}
	for rows.Next() {
		var c publicationCheck
		if err := rows.Scan(&c.domain, &c.host, &c.url, &c.guarded, &c.published, &c.off); err != nil {
			return nil, err
		}
		out[c.domain] = c
	}
	return out, rows.Err()
}

// followPublication switches the host of a check when its publication went
// off or away (on is false) or came back.
func (s *Service) followPublication(ctx context.Context, c publicationCheck, on bool, out *PublicationSync) error {
	if c.published == on {
		return nil
	}
	var name string
	var err error
	if on {
		// Only a host that ClusterForge switched off itself, and that nobody
		// switched since.
		err = s.pool.QueryRow(ctx, `UPDATE mon_hosts h SET enabled = true FROM mon_publication_checks c
			WHERE c.domain = $1 AND c.host_id = h.id AND c.switched_off AND NOT h.enabled RETURNING h.name`, c.domain).Scan(&name)
	} else {
		err = s.pool.QueryRow(ctx, `UPDATE mon_hosts h SET enabled = false FROM mon_publication_checks c
			WHERE c.domain = $1 AND c.host_id = h.id AND h.enabled RETURNING h.name`, c.domain).Scan(&name)
	}
	// No row: the host already is what the publication asks, or it is not
	// ClusterForge's to switch.
	switched := !errors.Is(err, pgx.ErrNoRows)
	if switched && err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE mon_publication_checks SET published = $2, switched_off = $3 WHERE domain = $1`,
		c.domain, on, switched && !on); err != nil {
		return err
	}
	if !switched {
		return nil
	}
	if on {
		out.SwitchedOn = append(out.SwitchedOn, c.domain)
	} else {
		out.SwitchedOff = append(out.SwitchedOff, c.domain)
	}
	s.audit(ctx, publicationActor, "mon_host", *c.host, EventPublicationCheckSwitched, map[string]any{"domain": c.domain, "name": name, "enabled": on})
	return nil
}

// movePublicationCheck gives the check of a publication its new address,
// when the host still has the address ClusterForge gave it.
func (s *Service) movePublicationCheck(ctx context.Context, c publicationCheck, want string, out *PublicationSync) error {
	if c.url == want {
		return nil
	}
	var name string
	err := s.pool.QueryRow(ctx, `UPDATE mon_hosts SET macros = (
			SELECT jsonb_agg(CASE WHEN m->>'macro' = '{$WEB.URL}' THEN jsonb_set(m, '{value}', to_jsonb($3::text)) ELSE m END ORDER BY n)
			FROM jsonb_array_elements(macros) WITH ORDINALITY AS e(m, n))
		WHERE id = $1 AND EXISTS (SELECT 1 FROM jsonb_array_elements(macros) m WHERE m->>'macro' = '{$WEB.URL}' AND m->>'value' = $2)
		RETURNING name`, *c.host, c.url, want).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		// The address was changed by hand: it is the administrator's now.
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE mon_publication_checks SET url = $2 WHERE domain = $1`, c.domain, want); err != nil {
		return err
	}
	out.Moved = append(out.Moved, c.domain)
	s.audit(ctx, publicationActor, "mon_host", *c.host, EventHostSaved, map[string]any{"name": name})
	return nil
}

// tunePublicationCheck gives the check of a publication the codes that go
// with its access list: 401 and 403 count as an answer while a list stands
// before the site, and no longer when the list is gone. Only a host that
// still has what ClusterForge gave it: the codes of the template without a
// list, publicationGuardedOK with one.
func (s *Service) tunePublicationCheck(ctx context.Context, c publicationCheck, guarded bool, out *PublicationSync) error {
	if c.guarded == guarded {
		return nil
	}
	var name string
	var err error
	if guarded {
		err = s.pool.QueryRow(ctx, `UPDATE mon_hosts SET macros = macros || jsonb_build_array(jsonb_build_object('macro', '{$WEB.STATUS.OK}', 'value', $2::text, 'description', ''))
			WHERE id = $1 AND NOT EXISTS (SELECT 1 FROM jsonb_array_elements(macros) m WHERE m->>'macro' = '{$WEB.STATUS.OK}')
			RETURNING name`, *c.host, publicationGuardedOK).Scan(&name)
	} else {
		err = s.pool.QueryRow(ctx, `UPDATE mon_hosts SET macros = (
				SELECT coalesce(jsonb_agg(m ORDER BY n), '[]'::jsonb) FROM jsonb_array_elements(macros) WITH ORDINALITY AS e(m, n)
				WHERE m->>'macro' <> '{$WEB.STATUS.OK}')
			WHERE id = $1 AND EXISTS (SELECT 1 FROM jsonb_array_elements(macros) m WHERE m->>'macro' = '{$WEB.STATUS.OK}' AND m->>'value' = $2)
			RETURNING name`, *c.host, publicationGuardedOK).Scan(&name)
	}
	// No row: the codes were set by hand and are the administrator's.
	tuned := !errors.Is(err, pgx.ErrNoRows)
	if tuned && err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE mon_publication_checks SET guarded = $2 WHERE domain = $1`, c.domain, guarded); err != nil {
		return err
	}
	if !tuned {
		return nil
	}
	out.Tuned = append(out.Tuned, c.domain)
	s.audit(ctx, publicationActor, "mon_host", *c.host, EventHostSaved, map[string]any{"name": name})
	return nil
}

// addPublicationChecks makes the checks of the publications that have none.
// One that fails does not stop the others; the first failure is returned.
func (s *Service) addPublicationChecks(ctx context.Context, fresh []Publication, out *PublicationSync) error {
	live, err := s.liveProxies(ctx)
	if err != nil || len(live) == 0 {
		return err
	}
	names, sites, err := s.publicationHosts(ctx)
	if err != nil {
		return err
	}
	var first error
	for _, p := range fresh {
		if err := s.addPublicationCheck(ctx, p, names, sites, out); err != nil && first == nil {
			first = err
		}
	}
	if len(out.Added) > 0 {
		// The new hosts get their proxy now, so their first check in the
		// round that follows is measured and does not report "no proxy".
		if _, err := s.Assign(ctx); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// publicationHosts gives the names of the hosts that exist, in lower case,
// and the sites that a host watches already: the name in its {$WEB.URL}.
func (s *Service) publicationHosts(ctx context.Context) (names, sites map[string]bool, err error) {
	rows, err := s.pool.Query(ctx, `SELECT name, macros FROM mon_hosts`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	names, sites = map[string]bool{}, map[string]bool{}
	for rows.Next() {
		var name string
		var raw []byte
		if err := rows.Scan(&name, &raw); err != nil {
			return nil, nil, err
		}
		names[strings.ToLower(name)] = true
		// Only the address of a website check: the secrets among the
		// macros stay sealed.
		var macros []struct{ Macro, Value string }
		_ = json.Unmarshal(raw, &macros)
		for _, m := range macros {
			if m.Macro != "{$WEB.URL}" {
				continue
			}
			if u, err := url.Parse(strings.TrimSpace(m.Value)); err == nil && u.Hostname() != "" {
				sites[strings.ToLower(u.Hostname())] = true
			}
		}
	}
	return names, sites, rows.Err()
}

// addPublicationCheck makes the check of one publication and remembers it.
func (s *Service) addPublicationCheck(ctx context.Context, p Publication, names, sites map[string]bool, out *PublicationSync) error {
	leave := func() error {
		_, err := s.pool.Exec(ctx, `INSERT INTO mon_publication_checks (domain) VALUES ($1) ON CONFLICT (domain) DO NOTHING`, p.Domain)
		if err == nil {
			out.Left = append(out.Left, p.Domain)
		}
		return err
	}
	if sites[p.Domain] {
		// Someone watches this site already: one check, theirs.
		return leave()
	}
	// The host is called after the site. When another host has that name,
	// a node for instance, the check says what it is.
	name := p.Domain
	if names[name] {
		name += " (site)"
	}
	if names[name] {
		return leave()
	}
	in := DeviceInput{Name: name, Web: &WebCheck{URL: p.url()}, Tags: []Tag{publicationTag}}
	if p.Guarded {
		in.Web.StatusOK = publicationGuardedOK
	}
	dev, err := s.AddDevice(ctx, publicationActor, in)
	var bad *ValidationError
	if errors.As(err, &bad) {
		// A name that cannot be a host: asking again every minute does not
		// change that.
		s.log.Warn("monitoring: no website check for a publication", "domain", p.Domain, "err", err)
		return leave()
	}
	if err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `INSERT INTO mon_publication_checks (domain, host_id, url, guarded) VALUES ($1, $2, $3, $4) ON CONFLICT (domain) DO NOTHING`,
		p.Domain, dev.Host.ID, p.url(), p.Guarded)
	if err != nil || tag.RowsAffected() == 0 {
		// Not remembered: without the row the host would be nobody's.
		_ = s.DeleteHost(ctx, publicationActor, dev.Host.ID)
		return err
	}
	names[name], sites[p.Domain] = true, true
	out.Added = append(out.Added, p.Domain)
	s.audit(ctx, publicationActor, "mon_host", dev.Host.ID, EventPublicationCheckAdded, map[string]any{"domain": p.Domain, "name": name, "url": p.url()})
	return nil
}
