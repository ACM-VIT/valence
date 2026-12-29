package testcache

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/ACM-VIT/valence/pkg/blob"
)

type store struct {
	values map[blob.Key]string
	reads  map[blob.Key]int
	next   io.Reader
}

func (s *store) put(value string) blob.Key {
	key := blob.Key(fmt.Sprintf("%x", sha256.Sum256([]byte(value))))
	s.values[key] = value
	return key
}

func (s *store) Get(_ context.Context, key blob.Key) (io.ReadCloser, error) {
	s.reads[key]++
	if s.next != nil {
		r := s.next
		s.next = nil
		return io.NopCloser(r), nil
	}
	value, ok := s.values[key]
	if !ok {
		return nil, blob.ErrNotFound
	}
	return io.NopCloser(strings.NewReader(value)), nil
}

func setup(t *testing.T, limit int64) (*Cache, *store) {
	t.Helper()
	s := &store{values: make(map[blob.Key]string), reads: make(map[blob.Key]int)}
	c, err := New(s, limit)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c, s
}

func readFile(t *testing.T, c *Cache, key blob.Key, want string) {
	t.Helper()
	r, err := c.Get(t.Context(), key)
	if err != nil {
		t.Error(err)
		return
	}
	defer r.Close()
	b, err := io.ReadAll(r)
	if err != nil || string(b) != want {
		t.Errorf("read = %q, %v, want %q", b, err, want)
	}
}

func TestFailedFetchDoesNotPopulateCache(t *testing.T) {
	if _, err := New(nil, -1); err == nil {
		t.Fatal("negative limit accepted")
	}
	for _, limit := range []int64{0, 2, 16} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("TMPDIR", dir)
			c, s := setup(t, limit)
			key := s.put("good")
			delete(s.values, key)
			if _, err := c.Get(t.Context(), key); !errors.Is(err, blob.ErrNotFound) {
				t.Fatalf("missing blob: %v", err)
			}
			s.values[key] = "bad"
			if f, err := c.Get(t.Context(), key); f != nil || err == nil || !strings.Contains(err.Error(), "digest mismatch") {
				t.Fatalf("corrupt blob: %v, %v", f, err)
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) != 0 || len(c.files) != 0 {
				t.Fatalf("failed fetch left files: %v, %v", files, err)
			}
			s.put("good")
			readFile(t, c, key, "good")
			readFile(t, c, key, "good")
			want := 3
			if limit < 4 {
				want = 4
			}
			if s.reads[key] != want || c.used > limit {
				t.Fatalf("reads = %d, want %d, used = %d, limit %d", s.reads[key], want, c.used, limit)
			}
		})
	}
}

type readFunc func([]byte) (int, error)

func (f readFunc) Read(p []byte) (int, error) { return f(p) }

func failedStreamAndRetry(t *testing.T, ctx context.Context, stream io.Reader) error {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	c, s := setup(t, maxFileBytes+1)
	key := s.put("good")
	s.next = stream
	f, err := c.Get(ctx, key)
	if f != nil || err == nil {
		t.Fatalf("failed stream returned %v, %v", f, err)
	}
	if len(c.files) != 0 || c.lru.Len() != 0 || c.used != 0 {
		t.Fatalf("failed stream retained %d files, %d bytes", len(c.files), c.used)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatalf("failed stream left temporary files: %v, %v", files, err)
	}
	readFile(t, c, key, "good")
	readFile(t, c, key, "good")
	if s.reads[key] != 2 {
		t.Fatalf("expected one failed fetch and one successful retry, got %d fetches", s.reads[key])
	}
	return err
}

func TestCancellationDuringFetch(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stream := readFunc(func(p []byte) (int, error) {
		if ctx.Err() != nil {
			t.Fatal("read continued after cancellation")
		}
		cancel()
		return copy(p, "go"), nil
	})
	if err := failedStreamAndRetry(t, ctx, stream); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled fetch: %v", err)
	}
}

func TestFetchStopsAtFileSizeLimit(t *testing.T) {
	n := 0
	stream := readFunc(func(p []byte) (int, error) {
		if n > maxFileBytes {
			t.Fatal("read continued past the size limit")
		}
		clear(p)
		n += len(p)
		return len(p), nil
	})
	err := failedStreamAndRetry(t, t.Context(), stream)
	if n != maxFileBytes+1 || !strings.Contains(err.Error(), "test file exceeds") {
		t.Fatalf("oversized fetch read %d bytes: %v", n, err)
	}
}

func TestLRUEvictionAndOpenReaders(t *testing.T) {
	c, s := setup(t, 5)
	a, b, d := s.put("abc"), s.put("xy"), s.put("12")
	first, err := c.OpenTestFile(t.Context(), a)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if _, err := first.Write([]byte("z")); err == nil {
		t.Fatal("sandbox file is writable")
	}
	readFile(t, c, b, "xy")
	victim := c.files[b].Value.(entry).file
	readFile(t, c, a, "abc")
	readFile(t, c, d, "12") // evicts b, since a was just read
	if _, err := victim.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("evicted descriptor still open: %v", err)
	}
	readFile(t, c, a, "abc")
	readFile(t, c, b, "xy")
	if s.reads[a] != 1 || s.reads[b] != 2 || c.used != 5 {
		t.Fatalf("reads = %v, retained %d bytes", s.reads, c.used)
	}
	readFile(t, c, s.put("12345"), "12345")
	if c.used != 5 || len(c.files) != 1 {
		t.Fatalf("retained %d bytes, %d entries", c.used, len(c.files))
	}
	c.Close()
	if _, err := c.Get(t.Context(), a); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("read after close: %v", err)
	}
	if data, err := io.ReadAll(first); err != nil || string(data) != "abc" {
		t.Fatalf("reader shared offset or lost file on eviction: %q, %v", data, err)
	}
}

func TestDescriptorLimit(t *testing.T) {
	c, s := setup(t, 1<<20)
	for i := range maxEntries + 1 {
		value := fmt.Sprint(i)
		readFile(t, c, s.put(value), value)
	}
	if len(c.files) != maxEntries {
		t.Fatalf("retained %d files, want %d", len(c.files), maxEntries)
	}
}

func TestConcurrentReaders(t *testing.T) {
	c, s := setup(t, 16)
	key := s.put("answer")
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() { readFile(t, c, key, "answer") })
	}
	wg.Wait()
	if s.reads[key] != 1 {
		t.Fatalf("fetched %d times", s.reads[key])
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.Get(ctx, key); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled hit: %v", err)
	}
}
