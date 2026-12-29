// Package testcache stores verified test files for the lifetime of a worker.
package testcache

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"

	"github.com/ACM-VIT/valence/pkg/blob"
)

const (
	maxFileBytes = 64 << 20 // The problem package limit applies to inputs and answers alike.
	maxEntries   = 256      // Each retained file also uses a descriptor.
)

type blobReader interface {
	Get(context.Context, blob.Key) (io.ReadCloser, error)
}

type entry struct {
	key  blob.Key
	file *os.File
	size int64
}

type Cache struct {
	source blobReader
	limit  int64

	mu    sync.Mutex
	files map[blob.Key]*list.Element
	lru   list.List
	used  int64
}

// New limits retained files to limitBytes. Zero keeps verification enabled
// but releases each file as soon as its reader closes.
func New(source blobReader, limitBytes int64) (*Cache, error) {
	if limitBytes < 0 {
		return nil, errors.New("test cache byte limit cannot be negative")
	}
	return &Cache{source: source, limit: limitBytes, files: make(map[blob.Key]*list.Element)}, nil
}

func (c *Cache) Get(ctx context.Context, key blob.Key) (io.ReadCloser, error) {
	file, err := c.OpenTestFile(ctx, key)
	if err != nil {
		return nil, err
	}
	return file, nil
}

// OpenTestFile returns a read-only file at offset zero. The caller owns the
// descriptor and can keep reading even if the cache evicts the file.
func (c *Cache) OpenTestFile(ctx context.Context, key blob.Key) (*os.File, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.files == nil {
		return nil, os.ErrClosed
	}
	if hit := c.files[key]; hit != nil {
		c.lru.MoveToFront(hit)
		return reopen(hit.Value.(entry).file)
	}

	file, size, err := c.fetch(ctx, key)
	if err != nil {
		return nil, err
	}
	if c.limit == 0 || size > c.limit {
		return file, nil
	}

	for c.used > c.limit-size || c.lru.Len() >= maxEntries {
		if err := c.evict(); err != nil {
			file.Close()
			return nil, err
		}
	}
	c.files[key] = c.lru.PushFront(entry{key, file, size})
	c.used += size
	return reopen(file)
}

func (c *Cache) evict() error {
	old := c.lru.Remove(c.lru.Back()).(entry)
	delete(c.files, old.key)
	c.used -= old.size
	return old.file.Close()
}

func (c *Cache) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	var err error
	for c.lru.Len() > 0 {
		err = errors.Join(err, c.evict())
	}
	c.files = nil
	return err
}

func (c *Cache) fetch(ctx context.Context, key blob.Key) (*os.File, int64, error) {
	src, err := c.source.Get(ctx, key)
	if err != nil {
		return nil, 0, err
	}
	defer src.Close()
	tmp, err := os.CreateTemp("", "valence-test-")
	if err != nil {
		return nil, 0, err
	}
	defer tmp.Close()
	// Unlink before writing so a crash or a failed verification leaves no file.
	if err := os.Remove(tmp.Name()); err != nil {
		return nil, 0, err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(cancelReader{ctx, src}, maxFileBytes+1))
	if err != nil {
		return nil, 0, err
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	if n > maxFileBytes {
		return nil, 0, fmt.Errorf("test file exceeds %d bytes", maxFileBytes)
	}
	if hex.EncodeToString(h.Sum(nil)) != string(key) {
		return nil, 0, fmt.Errorf("test file digest mismatch for %q", key)
	}
	file, err := reopen(tmp)
	return file, n, err
}

// Opening through procfs gives each reader an independent offset, unlike dup.
func reopen(file *os.File) (*os.File, error) {
	return os.Open(fmt.Sprintf("/proc/self/fd/%d", file.Fd()))
}

type cancelReader struct {
	ctx context.Context
	io.Reader
}

func (r cancelReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}
