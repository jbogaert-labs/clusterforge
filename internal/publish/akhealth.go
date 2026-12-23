package publish

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Backlog 24: Authentik bewaken. Authentik is de voordeur; een outpost die
// niet meer binnenkomt of een certificaat dat verloopt, merkte de beheerder pas
// bij het inloggen. Bij elke ronde (elke vijf minuten) leest ClusterForge
// de gezondheid van de outposts en de certificaten mee.

const (
	// akOutpostStale: zo lang zonder teken van leven is een outpost dood.
	akOutpostStale = 10 * time.Minute
	// akCertSoon: zo lang vooraf waarschuwt een certificaat.
	akCertSoon = 14 * 24 * time.Hour
)

// AKOutpostHealth is één draaiende instantie van een outpost.
type AKOutpostHealth struct {
	UID             string    `json:"uid"`
	Hostname        string    `json:"hostname"`
	LastSeen        time.Time `json:"last_seen"`
	Version         string    `json:"version"`
	VersionShould   string    `json:"version_should"`
	VersionOutdated bool      `json:"version_outdated"`
}

// AKCert is een certificaat uit Authentik.
type AKCert struct {
	PK         string     `json:"pk"`
	Name       string     `json:"name"`
	Subject    string     `json:"cert_subject"`
	Expiry     *time.Time `json:"cert_expiry"`
	Managed    *string    `json:"managed"`
	HasPrivKey bool       `json:"private_key_available"`
}

// AKHealth is wat de laatste ronde over de gezondheid las.
type AKHealth struct {
	// Outposts: per outpost (pk) de instanties die zich melden.
	Outposts map[string][]AKOutpostHealth `json:"outposts"`
	Certs    []AKCert                     `json:"certs"`
	// Error: de gezondheid was niet te lezen (de rest wel).
	Error string `json:"error,omitempty"`
}

// readAKHealth leest de gezondheid; een fout stopt de gewone ronde niet.
func (s *Service) readAKHealth(ctx context.Context, st Settings, node nodeRow, outposts []AKOutpost) *AKHealth {
	h := &AKHealth{Outposts: map[string][]AKOutpostHealth{}}
	var errs []string
	for _, o := range outposts {
		if len(o.Providers) == 0 {
			continue
		}
		status, data, err := s.akCall(ctx, st, node, http.MethodGet, "/outposts/instances/"+o.PK+"/health/", nil)
		if err != nil {
			errs = append(errs, err.Error())
			break
		}
		if status != http.StatusOK {
			errs = append(errs, "outpost "+o.Name+": "+akMessage(status, data))
			continue
		}
		var list []AKOutpostHealth
		if err := json.Unmarshal(data, &list); err != nil {
			errs = append(errs, "outpost "+o.Name+": "+err.Error())
			continue
		}
		h.Outposts[o.PK] = list
	}
	certs, err := akList[AKCert](ctx, s, st, node, "/crypto/certificatekeypairs/")
	if err != nil {
		errs = append(errs, err.Error())
	}
	h.Certs = certs
	if h.Certs == nil {
		h.Certs = []AKCert{}
	}
	h.Error = strings.Join(errs, "; ")
	return h
}

// DeadOutpost is een outpost met providers die zich niet meer meldt.
type DeadOutpost struct {
	PK       string
	Name     string
	LastSeen time.Time
}

func (d DeadOutpost) lastText() string {
	if d.LastSeen.IsZero() {
		return "nooit gemeld"
	}
	return "laatst gezien " + d.LastSeen.In(time.Local).Format("02/01 15:04")
}

// deadOutposts geeft de outposts met providers zonder teken van leven.
func deadOutposts(ak AKRead, now time.Time) []DeadOutpost {
	if ak.Health == nil {
		return nil
	}
	var out []DeadOutpost
	for _, o := range ak.Outposts {
		list, read := ak.Health.Outposts[o.PK]
		if len(o.Providers) == 0 || !read {
			continue
		}
		d := DeadOutpost{PK: o.PK, Name: o.Name}
		alive := false
		for _, in := range list {
			alive = alive || now.Sub(in.LastSeen) <= akOutpostStale
			if in.LastSeen.After(d.LastSeen) {
				d.LastSeen = in.LastSeen
			}
		}
		if !alive {
			out = append(out, d)
		}
	}
	return out
}

// DeadOutposts geeft de outposts die zich niet meer melden, volgens de
// laatste geslaagde lezing van Authentik (backlog 32: voor Dienst plat).
// Was Authentik zelf niet te lezen, dan niets: daarvoor is er al een
// regel, en een oude lezing zou een outpost onterecht dood verklaren.
func (s *Service) DeadOutposts(ctx context.Context) ([]DeadOutpost, error) {
	st, err := s.Settings(ctx)
	if err != nil || !st.AuthentikLinked() {
		return nil, err
	}
	var ak AKRead
	at, msg, err := s.read(ctx, "authentik", &ak)
	if err != nil || at.IsZero() || msg != "" {
		return nil, err
	}
	return deadOutposts(ak, s.Now()), nil
}

// akHealthNotices maakt de meldingen voor Wat moet ik doen.
func akHealthNotices(ak AKRead, now time.Time) []Notice {
	if ak.Health == nil {
		return nil
	}
	href := "/publicatie/authentik"
	var dead, old, expired, soon []string
	for _, o := range ak.Outposts {
		for _, in := range ak.Health.Outposts[o.PK] {
			if len(o.Providers) > 0 && in.VersionOutdated && in.VersionShould != "" {
				old = append(old, fmt.Sprintf("%s (%s, hoort %s)", o.Name, in.Version, in.VersionShould))
			}
		}
	}
	for _, d := range deadOutposts(ak, now) {
		dead = append(dead, d.Name+" ("+d.lastText()+")")
	}
	for _, c := range ak.Health.Certs {
		// Beheerde certificaten (zoals dat van de JWT's) vernieuwt Authentik
		// zelf; een certificaat zonder datum is alleen een sleutel.
		if c.Expiry == nil || (c.Managed != nil && *c.Managed != "") {
			continue
		}
		switch {
		case c.Expiry.Before(now):
			expired = append(expired, c.Name+" (verlopen op "+c.Expiry.In(time.Local).Format("02/01/2006")+")")
		case c.Expiry.Before(now.Add(akCertSoon)):
			days := int(c.Expiry.Sub(now).Hours() / 24)
			soon = append(soon, fmt.Sprintf("%s (nog %d %s)", c.Name, days, map[bool]string{true: "dag", false: "dagen"}[days == 1]))
		}
	}
	sort.Strings(dead)
	sort.Strings(old)
	sort.Strings(expired)
	sort.Strings(soon)
	var out []Notice
	if ak.Health.Error != "" {
		out = append(out, Notice{ID: "publish-ak-health", Title: "Gezondheid van Authentik niet te lezen (outposts of certificaten)",
			Detail: ak.Health.Error + ". Het API-token heeft beheerrechten nodig.", Href: href, Count: 1})
	}
	if len(dead) > 0 {
		out = append(out, Notice{ID: "publish-ak-outpost", Red: true, Title: "Authentik-outpost meldt zich niet meer: inloggen via die outpost werkt niet",
			Names: dead, Href: href, Count: len(dead)})
	}
	if len(expired) > 0 {
		out = append(out, Notice{ID: "publish-ak-cert-expired", Red: true, Title: "Certificaat in Authentik verlopen", Names: expired, Href: href, Count: len(expired)})
	}
	if len(soon) > 0 {
		out = append(out, Notice{ID: "publish-ak-cert-soon", Title: "Certificaat in Authentik verloopt binnen 14 dagen", Names: soon, Href: href, Count: len(soon)})
	}
	if len(old) > 0 {
		out = append(out, Notice{ID: "publish-ak-outpost-old", Title: "Authentik-outpost op een andere versie dan de server", Names: old, Href: href, Count: len(old)})
	}
	return out
}

// AKHealthView is de gezondheid voor de pagina Authentik.
type AKHealthView struct {
	Outposts []AKOutpostView `json:"outposts"`
	Certs    []AKCertView    `json:"certs"`
	Error    string          `json:"error,omitempty"`
}

// AKOutpostView is één outpost met providers.
type AKOutpostView struct {
	Name      string     `json:"name"`
	Alive     bool       `json:"alive"`
	Instances int        `json:"instances"`
	LastSeen  *time.Time `json:"last_seen,omitempty"`
	Version   string     `json:"version,omitempty"`
	Outdated  bool       `json:"outdated"`
}

// AKCertView is één certificaat: ok, binnenkort of verlopen.
type AKCertView struct {
	Name    string    `json:"name"`
	Expiry  time.Time `json:"expiry"`
	State   string    `json:"state"`
	Managed bool      `json:"managed"`
}

func akHealthView(ak AKRead, now time.Time) *AKHealthView {
	if ak.Health == nil {
		return nil
	}
	v := &AKHealthView{Outposts: []AKOutpostView{}, Certs: []AKCertView{}, Error: ak.Health.Error}
	for _, o := range ak.Outposts {
		list, read := ak.Health.Outposts[o.PK]
		if len(o.Providers) == 0 || !read {
			continue
		}
		ov := AKOutpostView{Name: o.Name, Instances: len(list)}
		for _, in := range list {
			if ov.LastSeen == nil || in.LastSeen.After(*ov.LastSeen) {
				t := in.LastSeen
				ov.LastSeen, ov.Version = &t, in.Version
			}
			ov.Alive = ov.Alive || now.Sub(in.LastSeen) <= akOutpostStale
			ov.Outdated = ov.Outdated || in.VersionOutdated
		}
		v.Outposts = append(v.Outposts, ov)
	}
	for _, c := range ak.Health.Certs {
		if c.Expiry == nil {
			continue
		}
		cv := AKCertView{Name: c.Name, Expiry: *c.Expiry, State: "ok", Managed: c.Managed != nil && *c.Managed != ""}
		switch {
		case c.Expiry.Before(now):
			cv.State = "verlopen"
		case c.Expiry.Before(now.Add(akCertSoon)):
			cv.State = "binnenkort"
		}
		v.Certs = append(v.Certs, cv)
	}
	sort.Slice(v.Certs, func(i, j int) bool { return v.Certs[i].Expiry.Before(v.Certs[j].Expiry) })
	return v
}
