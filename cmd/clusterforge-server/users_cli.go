package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/auth"
	"github.com/Jonasz1996/clusterforge/internal/config"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// cliStore opent de database zoals de andere CLI-commando's.
func cliStore(ctx context.Context) (*store.Queries, *auth.Service, func(), error) {
	cfg, err := config.FromEnv()
	if err != nil {
		return nil, nil, nil, err
	}
	log := newLogger(cfg.LogLevel)
	pool, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := store.Migrate(ctx, pool); err != nil {
		pool.Close()
		return nil, nil, nil, err
	}
	q := store.New(pool)
	authSvc, err := auth.NewService(q, events.NewWriter(q, log), cfg.SessionTTL)
	if err != nil {
		pool.Close()
		return nil, nil, nil, err
	}
	if cfg.MasterKey != nil {
		box, err := secrets.New(cfg.MasterKey)
		if err != nil {
			pool.Close()
			return nil, nil, nil, err
		}
		authSvc.SetBox(box)
	}
	return q, authSvc, pool.Close, nil
}

// userList (backlog 338) toont alle accounts: rol, 2FA, break-glass,
// Authentik, uitgeschakeld en de laatste login. Ook als de webinterface niet
// bereikbaar is.
func userList() error {
	ctx := context.Background()
	q, _, done, err := cliStore(ctx)
	if err != nil {
		return err
	}
	defer done()
	rows, err := q.ListUsersOverview(ctx)
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "USER\tROLE\t2FA\tKIND\tAUTHENTIK\tSTATE\tLAST SIGN-IN\tNOTE")
	yes := func(b bool, y, n string) string {
		if b {
			return y
		}
		return n
	}
	for _, r := range rows {
		last := "never"
		if r.LastLogin.After(time.Unix(0, 0)) {
			last = r.LastLogin.Local().Format("2006-01-02 15:04")
		}
		note := strings.ReplaceAll(r.Note, "\n", " ")
		if r := []rune(note); len(r) > 40 {
			note = string(r[:39]) + "…"
		}
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.Username, r.Role, yes(r.Totp, "yes", "no"),
			yes(r.BreakGlass, "break-glass", "normal"), yes(r.Linked, "linked", "-"), yes(r.Disabled, "disabled", "active"), last, note)
	}
	return w.Flush()
}

// userBreakGlass (backlog 338): `user break-glass <naam> aan|uit`.
func userBreakGlass(args []string) error {
	on := len(args) == 2 && (args[1] == "on" || args[1] == "aan")
	if len(args) != 2 || (!on && args[1] != "off" && args[1] != "uit") {
		return errors.New("usage: clusterforge-server user break-glass <name> on|off")
	}
	ctx := context.Background()
	_, authSvc, done, err := cliStore(ctx)
	if err != nil {
		return err
	}
	defer done()
	u, err := authSvc.SetBreakGlassByCLI(ctx, args[0], on)
	if errors.Is(err, auth.ErrUnknownUser) {
		return fmt.Errorf("user %q does not exist (clusterforge-server user list)", args[0])
	}
	if err != nil {
		return err
	}
	if u.BreakGlass {
		fmt.Printf("%s is now the break-glass account: always admin, never linked to Authentik; every sign-in raises a critical notification.\n", u.Username)
	} else {
		fmt.Printf("%s is no longer the break-glass account.\n", u.Username)
	}
	return nil
}

// userCreate (backlog 349) maakt een lokale gebruiker met een tijdelijk
// wachtwoord, zoals Accounts → Lokale gebruiker toevoegen: bij de eerste
// login stelt de gebruiker verplicht een eigen wachtwoord en 2FA in. Voor
// een tweede account (bv. break-glass) zonder webinterface.
func userCreate(args []string) error {
	fs := flag.NewFlagSet("user create", flag.ContinueOnError)
	role := fs.String("role", "viewer", "role: admin or viewer (read-only)")
	fs.StringVar(role, "rol", "viewer", "same as -role")
	ttl := fs.Duration("valid", 24*time.Hour, "how long the temporary password works (at most 24h)")
	fs.DurationVar(ttl, "geldig", 24*time.Hour, "same as -valid")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: clusterforge-server user create <name> [-role admin|viewer] [-valid 24h]")
		fs.PrintDefaults()
	}
	var name string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		name, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if name == "" && fs.NArg() > 0 {
		name = fs.Arg(0)
	}
	if name == "" {
		fs.Usage()
		return errors.New("give a username")
	}
	if *role != "admin" && *role != "viewer" {
		return errors.New("-role is admin or viewer")
	}
	ctx := context.Background()
	_, authSvc, done, err := cliStore(ctx)
	if err != nil {
		return err
	}
	defer done()
	res, err := authSvc.CreateLocalUserByCLI(ctx, name, store.UserRole(*role), *ttl)
	if err != nil {
		return err
	}
	fmt.Printf("user %s created with role %s\n", res.User.Username, res.User.Role)
	fmt.Printf("temporary password (works once, until %s): %s\n", res.ExpiresAt.Local().Format("2006-01-02 15:04"), res.TempPassword)
	fmt.Println("At the first sign-in, the user sets their own password and two-factor authentication. This password is not stored anywhere.")
	return nil
}

// userUnblock lifts a sign-in block from the command line on the server,
// for when no administrator can sign in any more (security review CF-10).
// "name|address" lifts the block of one name from one address.
func userUnblock(args []string) error {
	byIP := len(args) == 2 && args[0] == "-ip"
	if byIP {
		args = args[1:]
	}
	if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
		return errors.New("usage: clusterforge-server user unblock <name>|<name|address>|-ip <address>")
	}
	ctx := context.Background()
	_, authSvc, done, err := cliStore(ctx)
	if err != nil {
		return err
	}
	defer done()
	if err := authSvc.Unblock(ctx, events.Actor{Type: events.System().Type, ID: "cli"}, args[0], byIP); err != nil {
		return err
	}
	fmt.Printf("block lifted for %s\n", args[0])
	return nil
}
