package auth

import (
	"context"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

// dbGuard is loginGuard in de database (backlog 25). Een fout van de
// database blokkeert niemand: inloggen zelf heeft de database toch nodig.
type dbGuard struct {
	q *store.Queries
	// pruned: wanneer oude rijen laatst opgeruimd werden (unix-seconden).
	pruned atomic.Int64
}

func (g *dbGuard) blocked(ctx context.Context, now time.Time, username, ip string) (ErrLoginBlocked, bool) {
	keys := []string{userKey(username)}
	if ip != "" {
		keys = append(keys, ipKey(ip), pairKey(username, ip))
	}
	rows, err := g.q.LoginGuardBlocked(ctx, store.LoginGuardBlockedParams{Keys: keys, Now: now})
	if err != nil {
		slog.WarnContext(ctx, "login-blokkades lezen", "err", err)
		return ErrLoginBlocked{}, false
	}
	var out ErrLoginBlocked
	found := false
	for _, r := range rows {
		// Een blokkade op het adres gaat voor, zoals in het geheugen.
		if strings.HasPrefix(r.Key, "i:") {
			return ErrLoginBlocked{Until: r.BlockedUntil, ByIP: true}, true
		}
		if strings.HasPrefix(r.Key, "p:") || !found {
			out, found = ErrLoginBlocked{Until: r.BlockedUntil, ByPair: strings.HasPrefix(r.Key, "p:")}, true
		}
	}
	return out, found
}

func (g *dbGuard) fail(ctx context.Context, now time.Time, username, ip string) []Block {
	g.prune(ctx, now)
	var started []Block
	count := func(key string, max int, block time.Duration, byIP bool, label string) {
		r, err := g.q.LoginGuardFail(ctx, store.LoginGuardFailParams{Key: key, Now: now, WindowStart: now.Add(-GuardWindow)})
		if err != nil {
			slog.WarnContext(ctx, "login-poging bewaren", "err", err)
			return
		}
		if int(r.Fails) < max || now.Before(r.BlockedUntil) {
			return
		}
		until := now.Add(block)
		n, err := g.q.LoginGuardBlock(ctx, store.LoginGuardBlockParams{Key: key, Until: until, Now: now})
		if err != nil || n == 0 {
			return
		}
		started = append(started, Block{Key: label, ByIP: byIP, Until: until, Fails: int(r.Fails)})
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

func (g *dbGuard) success(ctx context.Context, username string) { g.clear(ctx, userKey(username)) }

func (g *dbGuard) clear(ctx context.Context, key string) {
	if err := g.q.LoginGuardClear(ctx, key); err != nil {
		slog.WarnContext(ctx, "login-teller wissen", "err", err)
	}
}

func (g *dbGuard) active(ctx context.Context, now time.Time) []Block {
	rows, err := g.q.LoginGuardActive(ctx, now)
	if err != nil {
		slog.WarnContext(ctx, "login-blokkades lezen", "err", err)
		return nil
	}
	out := make([]Block, 0, len(rows))
	for _, r := range rows {
		out = append(out, Block{Key: r.Key[2:], ByIP: strings.HasPrefix(r.Key, "i:"), Until: r.BlockedUntil})
	}
	return out
}

// prune ruimt hoogstens één keer per minuut rijen op zonder blokkade en
// zonder poging binnen het venster.
func (g *dbGuard) prune(ctx context.Context, now time.Time) {
	last := g.pruned.Load()
	if now.Unix()-last < 60 || !g.pruned.CompareAndSwap(last, now.Unix()) {
		return
	}
	if err := g.q.LoginGuardPrune(ctx, store.LoginGuardPruneParams{Now: now, WindowStart: now.Add(-GuardWindow)}); err != nil {
		slog.WarnContext(ctx, "login-tellers opruimen", "err", err)
	}
}
