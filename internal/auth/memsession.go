package auth

import (
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Sessies in het geheugen (HA 6/12, punt 2): laat de database alleen lezen
// toe, dan kan inloggen geen sessie wegschrijven. De sessie blijft dan in
// het geheugen van deze server, zodat de webinterface leesbaar blijft. Ze
// verdwijnt bij een herstart van de server; de wijzigingen zelf weigert de
// server toch zolang de database alleen lezen toelaat.
type memSessions struct {
	mu   sync.Mutex
	byID map[string]memSession
	// totp is per gebruiker de laatst gebruikte TOTP-stap, zodat een code
	// ook zonder database maar één keer werkt.
	totp map[uuid.UUID]int64
}

type memSession struct {
	user    store.User
	csrf    string
	created time.Time
	expires time.Time
	method  string
	mfa     bool
}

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

func (m *memSessions) drop(id []byte) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.byID[string(id)]
	delete(m.byID, string(id))
	return ok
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
