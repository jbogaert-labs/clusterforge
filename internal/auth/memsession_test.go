package auth

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pquerna/otp/totp"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// memEnv is a service whose database can be switched to read-only.
type memEnv struct {
	t        *testing.T
	s        *Service
	pool     *pgxpool.Pool
	rw, ro   *store.Queries
	password string
}

func newMemEnv(t *testing.T) *memEnv {
	pool := storetest.DB(t)
	cfg, err := pgxpool.ParseConfig(os.Getenv("CF_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["default_transaction_read_only"] = "on"
	roPool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(roPool.Close)
	e := &memEnv{t: t, pool: pool, rw: store.New(pool), ro: store.New(roPool), password: "een-lang-wachtwoord"}
	e.s, err = NewService(e.rw, events.NewWriter(e.rw, slog.New(slog.DiscardHandler)), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *memEnv) user(name string, role store.UserRole) store.User {
	e.t.Helper()
	u, err := e.s.CreateUser(context.Background(), events.System(), name, e.password, role)
	if err != nil {
		e.t.Fatal(err)
	}
	return u
}

func (e *memEnv) login(name, code string) (Session, error) {
	return e.s.Login(context.Background(), LoginInput{Username: name, Password: e.password, TOTPCode: code, IP: "192.0.2.7", UserAgent: "test"})
}

// memLogin signs in while the database is read-only and makes it writable
// again.
func (e *memEnv) memLogin(name string) Session {
	e.t.Helper()
	e.s.q = e.ro
	defer func() { e.s.q = e.rw }()
	sess, err := e.login(name, "")
	if err != nil {
		e.t.Fatalf("sign-in on a read-only database: %v", err)
	}
	if p, err := e.s.Authenticate(context.Background(), sess.Token); err != nil || p.User.Username != name {
		e.t.Fatalf("session on a read-only database: %+v %v", p.User, err)
	}
	if n := e.rows(); n != 0 {
		e.t.Fatalf("%d sessions in a read-only database", n)
	}
	// The next attempt to store it may come at once.
	for _, id := range e.s.mem.ids() {
		m, _ := e.s.mem.get(id)
		m.retry = time.Time{}
		e.s.mem.set(id, m)
	}
	return sess
}

func (e *memEnv) rows() (n int) {
	e.t.Helper()
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM sessions`).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *memEnv) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), sql, args...); err != nil {
		e.t.Fatal(err)
	}
}

// refused checks that the session is over and leaves nothing behind.
func (e *memEnv) refused(what string, sess Session) {
	e.t.Helper()
	for range 2 {
		if p, err := e.s.Authenticate(context.Background(), sess.Token); !errors.Is(err, ErrNoSession) {
			e.t.Errorf("%s: session still works (role %s, error %v)", what, p.User.Role, err)
		}
	}
	if len(e.s.mem.ids()) != 0 || e.rows() != 0 {
		e.t.Errorf("%s: session is still kept", what)
	}
}

// A sign-in on a read-only database lives in memory. Whatever ends the
// sessions of an account afterwards ends that one too.
func TestMemSessionFollowsAccount(t *testing.T) {
	ctx := context.Background()
	e := newMemEnv(t)
	for what, change := range map[string]func(e *memEnv, u store.User){
		"disabled": func(e *memEnv, u store.User) { e.exec(`UPDATE users SET disabled_at = now() WHERE id = $1`, u.ID) },
		"removed":  func(e *memEnv, u store.User) { e.exec(`DELETE FROM users WHERE id = $1`, u.ID) },
		"other password": func(e *memEnv, u store.User) {
			e.exec(`UPDATE users SET password_hash = 'x' WHERE id = $1`, u.ID)
		},
		"second factor": func(e *memEnv, u store.User) {
			e.exec(`UPDATE users SET totp_secret = 'x', totp_enabled_at = now() WHERE id = $1`, u.ID)
		},
		"unlinked": func(e *memEnv, u store.User) { e.exec(`UPDATE users SET oidc_subject = NULL WHERE id = $1`, u.ID) },
		"other sessions ended": func(e *memEnv, u store.User) {
			if n, err := e.s.EndOtherSessions(ctx, Principal{User: u, SessionID: []byte("another")}); err != nil || n != 1 {
				e.t.Fatalf("EndOtherSessions: %d %v", n, err)
			}
		},
		"stored, then ended": func(e *memEnv, u store.User) {
			e.s.StoreMemSessions(ctx)
			if e.rows() != 1 {
				e.t.Fatal("session was not stored")
			}
			e.exec(`DELETE FROM sessions WHERE user_id = $1`, u.ID)
		},
	} {
		t.Run(what, func(t *testing.T) {
			e.t = t
			e.exec(`DELETE FROM users`)
			u := e.user("morgan", store.UserRoleAdmin)
			e.exec(`UPDATE users SET oidc_issuer = 'https://sso.example.com', oidc_subject = 's-morgan' WHERE id = $1`, u.ID)
			sess := e.memLogin("morgan")
			change(e, u)
			e.refused(what, sess)
		})
	}
}

// Once the database can write again the session is one like any other, with
// the role the account has now.
func TestMemSessionMovesToDatabase(t *testing.T) {
	ctx := context.Background()
	e := newMemEnv(t)
	u := e.user("morgan", store.UserRoleAdmin)
	sess := e.memLogin("morgan")
	e.exec(`UPDATE users SET role = 'viewer' WHERE id = $1`, u.ID)

	// A page asks several things at once; none of them may be refused.
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if p, err := e.s.Authenticate(ctx, sess.Token); err != nil || p.User.Role != store.UserRoleViewer || !p.CheckCSRF(sess.CSRFToken) {
				t.Errorf("after the database came back: role %s, %v", p.User.Role, err)
			}
		})
	}
	wg.Wait()
	p, err := e.s.Authenticate(ctx, sess.Token)
	if err != nil {
		t.Fatal(err)
	}
	list, err := e.s.Sessions(ctx, p)
	if err != nil || len(list) != 1 || !list[0].Current || list[0].IP != "192.0.2.7" || list[0].UserAgent != "test" {
		t.Fatalf("sessions: %+v %v", list, err)
	}
	// Signing out ends the row as well.
	if err := e.s.Logout(ctx, p); err != nil {
		t.Fatal(err)
	}
	e.refused("signed out", sess)
}

// Looking a session up again for a connection that stays open follows the
// account and does not extend the session.
func TestCurrent(t *testing.T) {
	ctx := context.Background()
	e := newMemEnv(t)
	u := e.user("morgan", store.UserRoleAdmin)
	inMemory := e.memLogin("morgan")
	stored, err := e.login("morgan", "")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	for name, sess := range map[string]Session{"memory": inMemory, "database": stored} {
		e.s.now = time.Now
		p, err := e.s.Authenticate(ctx, sess.Token)
		if err != nil {
			t.Fatal(err)
		}
		e.s.now = func() time.Time { return start.Add(50 * time.Minute) }
		cur, err := e.s.Current(ctx, p)
		if err != nil || cur.User.Role != store.UserRoleAdmin || cur.Refreshed || !cur.ExpiresAt.Equal(p.ExpiresAt) || !cur.CheckCSRF(sess.CSRFToken) {
			t.Errorf("%s, before the end: %+v %v", name, cur, err)
		}
		e.s.now = func() time.Time { return start.Add(61 * time.Minute) }
		if _, err := e.s.Current(ctx, p); !errors.Is(err, ErrNoSession) {
			t.Errorf("%s, after the end: %v", name, err)
		}
	}

	e.s.now = time.Now
	p, err := e.s.Authenticate(ctx, stored.Token)
	if err != nil {
		t.Fatal(err)
	}
	e.exec(`UPDATE users SET role = 'viewer' WHERE id = $1`, u.ID)
	if cur, err := e.s.Current(ctx, p); err != nil || cur.User.Role != store.UserRoleViewer {
		t.Errorf("other role: %s %v", cur.User.Role, err)
	}
	e.exec(`UPDATE users SET disabled_at = now() WHERE id = $1`, u.ID)
	if _, err := e.s.Current(ctx, p); !errors.Is(err, ErrNoSession) {
		t.Errorf("disabled: %v", err)
	}
}

// A session in memory cannot start setting up a second factor over one that
// was turned on meanwhile, and a code used on a read-only database does not
// work again after it.
func TestMemSessionTOTP(t *testing.T) {
	ctx := context.Background()
	e := newMemEnv(t)
	u := e.user("morgan", store.UserRoleAdmin)
	key, err := newTOTPKey("morgan")
	if err != nil {
		t.Fatal(err)
	}
	e.exec(`UPDATE users SET totp_secret = $2, totp_enabled_at = now() WHERE id = $1`, u.ID, key.Secret())
	code, err := totp.GenerateCode(key.Secret(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	e.s.q = e.ro
	if _, err := e.login("morgan", code); err != nil {
		t.Fatalf("sign-in on a read-only database: %v", err)
	}
	e.s.q = e.rw
	if _, err := e.login("morgan", code); !errors.Is(err, ErrInvalidTOTP) {
		t.Fatalf("the same code a second time: %v", err)
	}
	if err := e.s.Confirm(ctx, Principal{User: u}, "", code, "test"); !errors.Is(err, ErrInvalidTOTP) {
		t.Fatalf("the same code to confirm: %v", err)
	}
}
