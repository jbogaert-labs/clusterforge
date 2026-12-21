package auth

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Backlog 13: login beschermen. Naast de snelheidslimiet per IP in de
// handler telt ClusterForge mislukte pogingen per gebruikersnaam en per IP.
// Te veel binnen het venster blokkeert inloggen met wachtwoord een tijd;
// dat komt één keer in het logboek. Inloggen via Authentik blijft werken,
// zodat een aanvaller de echte gebruiker niet volledig buitensluit.
// Onbekende gebruikersnamen tellen net zo, zodat de blokkade niet verraadt
// welke namen bestaan.
//
// Backlog 25: de tellers en blokkades staan in de database (login_guard),
// zodat een herstart of de tweede server van een HA-paar ze kent. Zonder
// database (unit tests) blijven ze in het geheugen.

// Security review CF-10: failures count first per user name and address
// together (GuardPairMax), so someone else's guessing does not lock the
// real user out. The name alone is blocked only at a much higher count
// (GuardUserMax), from many addresses at once.
const (
	GuardWindow    = 15 * time.Minute
	GuardPairMax   = 10
	GuardPairBlock = 15 * time.Minute
	GuardUserMax   = 50
	GuardUserBlock = 15 * time.Minute
	GuardIPMax     = 30
	GuardIPBlock   = time.Hour
	guardMaxKeys   = 10000
)

// ErrLoginBlocked: inloggen met wachtwoord is tijdelijk geblokkeerd.
type ErrLoginBlocked struct {
	Until time.Time
	// ByIP: geblokkeerd voor dit IP-adres, anders voor de gebruikersnaam.
	ByIP bool
	// ByPair: blocked for this user name from this address only.
	ByPair bool
}

func (e ErrLoginBlocked) Error() string {
	what := "dit account"
	if e.ByIP {
		what = "dit adres"
	} else if e.ByPair {
		what = "dit account vanaf dit adres"
	}
	mins := int(time.Until(e.Until).Minutes()) + 1
	return fmt.Sprintf("te veel mislukte inlogpogingen voor %s; probeer het over %d minuten opnieuw of log in via Authentik", what, mins)
}

// IsLoginBlocked geeft de blokkade als err er een is.
func IsLoginBlocked(err error) (ErrLoginBlocked, bool) {
	var b ErrLoginBlocked
	ok := errors.As(err, &b)
	return b, ok
}

type guardEntry struct {
	fails []time.Time
	until time.Time
}

type loginGuard struct {
	mu      sync.Mutex
	entries map[string]*guardEntry
}

// Block is een lopende blokkade, voor Wat moet ik doen.
type Block struct {
	Key   string // gebruikersnaam of IP
	ByIP  bool
	Until time.Time
	Fails int
}

func userKey(name string) string { return "u:" + strings.ToLower(strings.TrimSpace(name)) }
func ipKey(ip string) string     { return "i:" + ip }

// pairKey is the counter of one user name from one address; pairLabel is
// how it shows in the list of blocks ("name|address") and Unblock takes.
func pairKey(name, ip string) string { return "p:" + pairLabel(name, ip) }
func pairLabel(name, ip string) string {
	return strings.ToLower(strings.TrimSpace(name)) + "|" + ip
}

func (g *loginGuard) entry(key string) *guardEntry {
	if g.entries == nil {
		g.entries = map[string]*guardEntry{}
	}
	e := g.entries[key]
	if e == nil {
		e = &guardEntry{}
		g.entries[key] = e
	}
	return e
}

// blocked zegt of de naam of het IP nu geblokkeerd is.
func (g *loginGuard) blocked(_ context.Context, now time.Time, username, ip string) (ErrLoginBlocked, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if e := g.entries[ipKey(ip)]; ip != "" && e != nil && now.Before(e.until) {
		return ErrLoginBlocked{Until: e.until, ByIP: true}, true
	}
	if e := g.entries[pairKey(username, ip)]; ip != "" && e != nil && now.Before(e.until) {
		return ErrLoginBlocked{Until: e.until, ByPair: true}, true
	}
	if e := g.entries[userKey(username)]; e != nil && now.Before(e.until) {
		return ErrLoginBlocked{Until: e.until}, true
	}
	return ErrLoginBlocked{}, false
}

// fail telt een mislukte poging en geeft de blokkades die daardoor net
// begonnen.
func (g *loginGuard) fail(_ context.Context, now time.Time, username, ip string) []Block {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.prune(now)
	var started []Block
	count := func(key string, max int, block time.Duration, byIP bool, label string) {
		e := g.entry(key)
		cut := slices.IndexFunc(e.fails, func(t time.Time) bool { return now.Sub(t) < GuardWindow })
		if cut < 0 {
			e.fails = e.fails[:0]
		} else {
			e.fails = e.fails[cut:]
		}
		e.fails = append(e.fails, now)
		if len(e.fails) >= max && !now.Before(e.until) {
			e.until = now.Add(block)
			started = append(started, Block{Key: label, ByIP: byIP, Until: e.until, Fails: len(e.fails)})
			e.fails = e.fails[:0]
		}
	}
	if name := strings.TrimSpace(username); name != "" {
		if ip != "" {
			count(pairKey(name, ip), GuardPairMax, GuardPairBlock, false, pairLabel(name, ip))
		}
		count(userKey(name), GuardUserMax, GuardUserBlock, false, name)
	}
	if ip != "" {
		count(ipKey(ip), GuardIPMax, GuardIPBlock, true, ip)
	}
	return started
}

// success wist de mislukte pogingen voor de gebruikersnaam (niet voor het
// IP: een aanvaller die één eigen account kent, wist zo zijn teller niet).
func (g *loginGuard) success(_ context.Context, username string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.entries, userKey(username))
}

// prune houdt de map klein; alleen aangeroepen met mu vast.
func (g *loginGuard) prune(now time.Time) {
	if len(g.entries) < guardMaxKeys {
		return
	}
	for k, e := range g.entries {
		if !now.Before(e.until) && (len(e.fails) == 0 || now.Sub(e.fails[len(e.fails)-1]) > GuardWindow) {
			delete(g.entries, k)
		}
	}
}

func (g *loginGuard) clear(_ context.Context, key string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.entries, key)
}

func (g *loginGuard) active(_ context.Context, now time.Time) []Block {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []Block
	for k, e := range g.entries {
		if now.Before(e.until) {
			out = append(out, Block{Key: k[2:], ByIP: strings.HasPrefix(k, "i:"), Until: e.until})
		}
	}
	slices.SortFunc(out, func(a, b Block) int { return strings.Compare(a.Key, b.Key) })
	return out
}

// guardBackend bewaart de tellers: in het geheugen of in de database.
type guardBackend interface {
	blocked(ctx context.Context, now time.Time, username, ip string) (ErrLoginBlocked, bool)
	fail(ctx context.Context, now time.Time, username, ip string) []Block
	success(ctx context.Context, username string)
	active(ctx context.Context, now time.Time) []Block
	// clear wist de teller en de blokkade van één sleutel (backlog 29).
	clear(ctx context.Context, key string)
}

// Unblock heft een blokkade met de hand op (backlog 29): de teller en de
// blokkade van die gebruikersnaam of dat adres zijn weg. Het komt in het
// logboek met wie het deed.
func (s *Service) Unblock(ctx context.Context, actor events.Actor, key string, byIP bool) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return errors.New("geen gebruikersnaam of adres")
	}
	k, kind := userKey(key), "user"
	switch {
	case byIP:
		k, kind = ipKey(key), "ip"
	case strings.Contains(key, "|"):
		k, kind = "p:"+key, "pair"
	}
	s.guard.clear(ctx, k)
	return s.ev.Write(ctx, nil, events.Event{
		Actor: actor, SubjectType: "auth", SubjectID: "login", Action: "auth.login_unblocked",
		Payload: map[string]any{"kind": kind, "key": key},
	})
}

// LoginBlocks geeft de blokkades die nu lopen.
func (s *Service) LoginBlocks(ctx context.Context) []Block { return s.guard.active(ctx, s.now()) }

// guardFail telt de poging en schrijft een event per nieuwe blokkade.
func (s *Service) guardFail(ctx context.Context, in LoginInput) {
	for _, b := range s.guard.fail(ctx, s.now(), in.Username, in.IP) {
		kind := "user"
		if b.ByIP {
			kind = "ip"
		}
		_ = s.ev.Write(ctx, nil, events.Event{
			Actor: events.System(), SubjectType: "auth", SubjectID: "login", Action: "auth.login_blocked",
			Payload: map[string]any{"kind": kind, "key": b.Key, "ip": in.IP, "fails": b.Fails, "until": b.Until.UTC().Format(time.RFC3339),
				"minutes": int(b.Until.Sub(s.now()).Round(time.Minute).Minutes())},
		})
	}
}
