package recap

import (
	"crypto/rand"
	"encoding/base64"
	"sync"
	"time"
)

const OAuthStateTTL = 10 * time.Minute

type OAuthStateStore struct {
	mu      sync.Mutex
	entries map[string]time.Time
	now     func() time.Time
}

func NewOAuthStateStore(now func() time.Time) *OAuthStateStore {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &OAuthStateStore{
		entries: make(map[string]time.Time),
		now:     now,
	}
}

func (s *OAuthStateStore) Issue() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	state := base64.RawURLEncoding.EncodeToString(buf)
	now := s.now()

	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(now)
	s.entries[state] = now.Add(OAuthStateTTL)
	return state, nil
}

func (s *OAuthStateStore) Consume(state string) bool {
	if state == "" {
		return false
	}
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(now)
	exp, ok := s.entries[state]
	if !ok {
		return false
	}
	delete(s.entries, state)
	return !now.After(exp)
}

func (s *OAuthStateStore) pruneLocked(now time.Time) {
	for k, exp := range s.entries {
		if now.After(exp) {
			delete(s.entries, k)
		}
	}
}
