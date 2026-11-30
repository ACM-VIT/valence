package session

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"
)

// MemoryStore keeps sessions without a database. It does not model users, so
// the caller is responsible for disabled-account checks. Its zero value is
// ready for use.
type MemoryStore struct {
	mu       sync.Mutex
	sessions map[string]Session
}

var _ Store = (*MemoryStore)(nil)

func (s *MemoryStore) Create(ctx context.Context, sess Session) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	key := string(sess.IDHash)
	if _, exists := s.sessions[key]; exists {
		return errors.New("session: already exists")
	}
	if s.sessions == nil {
		s.sessions = make(map[string]Session)
	}
	sess.CreatedAt = time.Now()
	sess.IDHash = slices.Clone(sess.IDHash)
	s.sessions[key] = sess
	return nil
}

func (s *MemoryStore) Get(ctx context.Context, idHash []byte) (Session, error) {
	if err := ctx.Err(); err != nil {
		return Session{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, ok := s.sessions[string(idHash)]
	if !ok || !sess.ExpiresAt.After(time.Now()) {
		return Session{}, ErrNotFound
	}
	sess.IDHash = slices.Clone(sess.IDHash)
	return sess, nil
}

func (s *MemoryStore) Touch(ctx context.Context, idHash []byte, expiresAt time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	key := string(idHash)
	sess, ok := s.sessions[key]
	if !ok || !sess.ExpiresAt.After(time.Now()) {
		return ErrNotFound
	}
	sess.ExpiresAt = expiresAt
	s.sessions[key] = sess
	return nil
}

func (s *MemoryStore) Delete(ctx context.Context, idHash []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, string(idHash))
	return nil
}

func (s *MemoryStore) DeleteForUser(ctx context.Context, userID int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, sess := range s.sessions {
		if sess.UserID == userID {
			delete(s.sessions, key)
		}
	}
	return nil
}
