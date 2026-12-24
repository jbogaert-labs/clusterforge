package auth

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Sessies in het geheugen (HA 6/12, punt 2): laat de database alleen lezen
// toe, dan kan inloggen geen sessie wegschrijven. De sessie blijft dan in
// het geheugen van deze server, zodat de webinterface leesbaar blijft. Ze
// verdwijnt bij een herstart van de server; de wijzigingen zelf weigert de
// server toch zolang de database alleen lezen toelaat.
//
// Once the database can write again the session moves there. From then on
// only its row counts, so it shows in the list of sessions and ends like any
// other: with the account, a reset or "end other sessions".
type memSessions struct {
	mu   sync.Mutex
	byID map[string]memSession
	// moving is held while a session moves to the database, so that a
	// second request cannot put back one that was ended meanwhile.
	moving sync.Mutex
	// totp is per gebruiker de laatst gebruikte TOTP-stap, zodat een code
	// ook zonder database maar één keer werkt.
	totp map[uuid.UUID]int64
}

type memSession struct {
	user      store.User
	csrf      string
	ip        string
	userAgent string
	created   time.Time
	expires   time.Time
	method    string
	mfa       bool
	// stored: the session is in the database, and only that row counts.
	stored bool
	// retry: not before this moment is storing it tried again.
	retry time.Time
}

// memRetry is how long a session in memory waits for its next attempt to
// move to the database.
const memRetry = 5 * time.Second

func (m *memSessions) put(id []byte, s memSession) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.byID == nil {
		m.byID = map[string]memSession{}
	}
	now := time.Now()
	for k, v := range m.byID {
		if !now.Before(v.expires) {
			delete(m.byID, k)
		}
	}
	m.byID[string(id)] = s
}

func (m *memSessions) get(id []byte) (memSession, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.byID[string(id)]
	return s, ok
}

// ids gives the sessions that are only in memory.
func (m *memSessions) ids() [][]byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out [][]byte
	for id, s := range m.byID {
		if !s.stored {
			out = append(out, []byte(id))
		}
	}
	return out
}

// set changes a session that is still there.
func (m *memSessions) set(id []byte, s memSession) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.byID[string(id)]; ok {
		m.byID[string(id)] = s
	}
}

func (m *memSessions) drop(id []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.byID, string(id))
}

// dropOthers forgets the sessions of a user that are only in memory, except
// one, and says how many there were.
func (m *memSessions) dropOthers(user uuid.UUID, except []byte) (n int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, s := range m.byID {
		if s.user.ID == user && !s.stored && id != string(except) {
			delete(m.byID, id)
			n++
		}
	}
	return n
}

// usedTOTP says whether the user already used step, or a later one, while
// the database was read-only.
func (m *memSessions) usedTOTP(u uuid.UUID, step int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	prev, ok := m.totp[u]
	return ok && step <= prev
}

// useTOTP onthoudt stap voor gebruiker u; false als die stap (of een
// latere) al gebruikt werd.
func (m *memSessions) useTOTP(u uuid.UUID, last *int64, step int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.totp == nil {
		m.totp = map[uuid.UUID]int64{}
	}
	prev, ok := m.totp[u]
	if !ok && last != nil {
		prev, ok = *last, true
	}
	if ok && step <= prev {
		return false
	}
	m.totp[u] = step
	return true
}

// memSession looks a session up that the database does not know. The account
// is read again: whoever was disabled or got another password, second factor
// or Authentik link since the sign-in loses the session, and another role
// counts at once. stored says that the session is in the database by now.
func (s *Service) memSession(ctx context.Context, id []byte) (m memSession, stored bool, err error) {
	m, ok := s.mem.get(id)
	if !ok || !s.now().Before(m.expires) {
		return m, false, ErrNoSession
	}
	if m.stored {
		return m, true, nil
	}
	user, err := s.q.GetUserByID(ctx, m.user.ID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return m, false, err
	}
	if err != nil || user.DisabledAt != nil || !sameLogin(user, m.user) {
		s.mem.drop(id)
		return m, false, ErrNoSession
	}
	m.user = user
	if s.now().Before(m.retry) {
		return m, false, nil
	}
	return m, s.moveMemSession(ctx, id), nil
}

// moveMemSession puts a session from memory into the database and says
// whether it is there.
func (s *Service) moveMemSession(ctx context.Context, id []byte) bool {
	s.mem.moving.Lock()
	defer s.mem.moving.Unlock()
	m, ok := s.mem.get(id)
	if !ok || m.stored {
		return ok
	}
	err := s.q.StoreMemSession(ctx, store.StoreMemSessionParams{
		ID: id, UserID: m.user.ID, CsrfToken: m.csrf, Ip: m.ip, UserAgent: m.userAgent,
		CreatedAt: m.created, ExpiresAt: m.expires, AuthMethod: m.method, Mfa: m.mfa,
	})
	if err != nil {
		if !store.IsReadOnly(err) {
			slog.WarnContext(ctx, "sessie uit het geheugen bewaren", "err", err)
		}
		m.retry = s.now().Add(memRetry)
		s.mem.set(id, m)
		return false
	}
	m.stored = true
	s.mem.set(id, m)
	return true
}

// logoutMem forgets a session in memory and says whether that ends it: one
// that moved to the database still has its row there.
func (s *Service) logoutMem(id []byte) bool {
	s.mem.moving.Lock()
	defer s.mem.moving.Unlock()
	m, ok := s.mem.get(id)
	s.mem.drop(id)
	return ok && !m.stored
}

// StoreMemSessions moves every session in memory to the database. The server
// calls it as soon as the database can write again.
func (s *Service) StoreMemSessions(ctx context.Context) {
	for _, id := range s.mem.ids() {
		if m, ok := s.mem.get(id); ok && !m.retry.IsZero() {
			m.retry = time.Time{}
			s.mem.set(id, m)
		}
		if _, _, err := s.memSession(ctx, id); err != nil && !errors.Is(err, ErrNoSession) {
			slog.WarnContext(ctx, "sessie uit het geheugen bewaren", "err", err)
		}
	}
}

// sameLogin says whether what a sign-in rests on is still the same: the
// password, the second factor and the link with Authentik.
func sameLogin(a, b store.User) bool {
	return a.PasswordHash == b.PasswordHash && deref(a.TotpEnabledAt).Equal(deref(b.TotpEnabledAt)) &&
		deref(a.OidcIssuer) == deref(b.OidcIssuer) && deref(a.OidcSubject) == deref(b.OidcSubject)
}

func deref[T any](p *T) (v T) {
	if p != nil {
		v = *p
	}
	return v
}
