package worker

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ACM-VIT/valence/gen/go/db"
	"github.com/ACM-VIT/valence/pkg/blob"
	"github.com/ACM-VIT/valence/pkg/judge"
)

func TestLoadJob(t *testing.T) {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)

	blobs, err := blob.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const source = "print(42)\n"
	key, _, err := blobs.Put(ctx, strings.NewReader(source))
	if err != nil {
		t.Fatal(err)
	}
	hash := string(key)
	name := "job-" + strings.ToLower(rand.Text()[:10])
	var userID int64
	if err := tx.QueryRow(ctx, "INSERT INTO users (handle) VALUES ($1) RETURNING id", name).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	q := db.New(tx)
	problemID, err := q.CreateProblem(ctx, db.CreateProblemParams{
		Slug: name, Title: "Worker", TimeLimitMs: 1500, MemoryLimitKib: 65536, Checker: "exact",
	})
	if err != nil {
		t.Fatal(err)
	}
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	if _, err := q.InsertTests(ctx, []db.InsertTestsParams{
		{ProblemID: problemID, Ordinal: 2, InputHash: b, OutputHash: a},
		{ProblemID: problemID, Ordinal: 1, InputHash: a, OutputHash: b, IsSample: true},
	}); err != nil {
		t.Fatal(err)
	}
	id, err := q.CreateSubmission(ctx, db.CreateSubmissionParams{
		UserID: userID, ProblemID: problemID, ProblemRevision: 1, Language: "python3", SourceHash: &hash,
	})
	if err != nil {
		t.Fatal(err)
	}

	loader := Loader{q: q, blobs: blobs, maxCodeBytes: len(source)}
	job, err := loader.Load(ctx, id, 2)
	if err != nil {
		t.Fatal(err)
	}
	want := judge.Job{
		SubmissionID: id, Attempt: 2, Language: "python3", Source: []byte(source),
		TimeLimit: 1500 * time.Millisecond, MemoryLimitKiB: 65536, Checker: "exact",
		Tests: []judge.Test{
			{Ordinal: 1, Input: blob.Key(a), Output: blob.Key(b)},
			{Ordinal: 2, Input: blob.Key(b), Output: blob.Key(a)},
		},
	}
	if !reflect.DeepEqual(job, want) {
		t.Fatalf("job = %+v, want %+v", job, want)
	}

	if _, err := tx.Exec(ctx, "UPDATE problems SET revision = revision + 1 WHERE id = $1", problemID); err != nil {
		t.Fatal(err)
	}
	if _, err := loader.Load(ctx, id, 2); !errors.Is(err, ErrRevisionUnavailable) {
		t.Fatalf("after reimport: got %v, want ErrRevisionUnavailable", err)
	}
}

type sourceStore struct {
	blob.Store
	data string
}

func (s sourceStore) Get(context.Context, blob.Key) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader(s.data)), nil
}

func TestLoaderSource(t *testing.T) {
	loader := Loader{blobs: sourceStore{data: "abc"}, maxCodeBytes: 3}
	if got, err := loader.source(t.Context(), db.Submission{Source: "abc"}); err != nil || string(got) != "abc" {
		t.Fatalf("legacy source = %q, %v", got, err)
	}
	hash := strings.Repeat("0", 64)
	if _, err := loader.source(t.Context(), db.Submission{SourceHash: &hash}); err == nil {
		t.Fatal("accepted corrupt source")
	}
	loader.maxCodeBytes = 2
	for _, sub := range []db.Submission{{Source: "abc"}, {SourceHash: &hash}} {
		if _, err := loader.source(t.Context(), sub); err == nil || !strings.Contains(err.Error(), "size") {
			t.Fatalf("oversize source: got %v, want a size error", err)
		}
	}
}
