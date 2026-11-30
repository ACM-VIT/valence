package blob

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"sync"
	"time"
)

// Memory is a content-addressed blob store for tests. Its zero value is ready
// for use.
type Memory struct {
	mu    sync.RWMutex
	blobs map[Key][]byte
}

var _ Store = (*Memory)(nil)

func (s *Memory) Put(ctx context.Context, r io.Reader) (Key, int64, error) {
	data, err := io.ReadAll(ctxReader{ctx, r})
	if err != nil {
		return "", 0, err
	}
	sum := sha256.Sum256(data)
	key := Key(hex.EncodeToString(sum[:]))

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	if s.blobs == nil {
		s.blobs = make(map[Key][]byte)
	}
	s.blobs[key] = data
	return key, int64(len(data)), nil
}

func (s *Memory) lookup(ctx context.Context, key Key) ([]byte, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if !keyPattern.MatchString(string(key)) {
		return nil, false, fmt.Errorf("blob: invalid key %q", key)
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	data, ok := s.blobs[key]
	return data, ok, nil
}

func (s *Memory) Get(ctx context.Context, key Key) (io.ReadCloser, error) {
	data, ok, err := s.lookup(ctx, key)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (s *Memory) Exists(ctx context.Context, key Key) (bool, error) {
	_, ok, err := s.lookup(ctx, key)
	return ok, err
}

func (*Memory) PresignGet(context.Context, Key, time.Duration) (string, error) {
	return "", ErrNotSupported
}
