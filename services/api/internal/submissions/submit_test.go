package submissions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ACM-VIT/valence/gen/go/db"
	v1 "github.com/ACM-VIT/valence/gen/go/valence/v1"
	"github.com/ACM-VIT/valence/pkg/blob"
	"github.com/ACM-VIT/valence/pkg/lang"
	"github.com/ACM-VIT/valence/pkg/queue"
	"github.com/ACM-VIT/valence/pkg/queue/pgqueue"
	"github.com/ACM-VIT/valence/services/api/internal/auth"
)

func testLanguages(t *testing.T) *lang.Registry {
	t.Helper()
	languages, err := lang.Default()
	if err != nil {
		t.Fatal(err)
	}
	return languages
}

func submitFixture(t *testing.T, visibility string) (*pgxpool.Pool, *blob.Local, context.Context, string) {
	t.Helper()
	pool, userID, problemID := setup(t)
	blobs, err := blob.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := auth.NewContext(t.Context(), auth.User{ID: userID, Role: "contestant"})
	var slug string
	if err := pool.QueryRow(ctx, `UPDATE problems SET visibility = $1 WHERE id = $2 RETURNING slug`, visibility, problemID).Scan(&slug); err != nil {
		t.Fatal(err)
	}
	return pool, blobs, ctx, slug
}

func TestSubmitSolutionValidation(t *testing.T) {
	pool, blobs, ctx, privateSlug := submitFixture(t, "private")
	jobs := pgqueue.New(pool)
	t.Cleanup(jobs.Close)
	for _, tc := range []struct {
		name, slug, language, source string
		ctx                          context.Context
		code                         connect.Code
	}{
		{"signed out", privateSlug, "cpp17", "int main() {}", t.Context(), connect.CodeUnauthenticated},
		{"unknown language", privateSlug, "unknown", "int main() {}", ctx, connect.CodeInvalidArgument},
		{"empty source", privateSlug, "cpp17", "", ctx, connect.CodeInvalidArgument},
		{"source too large in bytes", privateSlug, "python3", strings.Repeat("é", 513), ctx, connect.CodeInvalidArgument},
		{"private problem", privateSlug, "cpp17", "int main() {}", ctx, connect.CodeNotFound},
		{"missing problem", privateSlug + "-missing", "cpp17", "int main() {}", ctx, connect.CodeNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := NewService(pool, blobs, jobs.EnqueueTx, testLanguages(t), 1, defaultTestSubmitLimits)
			_, err := service.SubmitSolution(tc.ctx, connect.NewRequest(&v1.SubmitSolutionRequest{
				ProblemSlug: tc.slug, Language: tc.language, Source: tc.source,
			}))
			if connect.CodeOf(err) != tc.code {
				t.Fatalf("wanted %v, got %v", tc.code, err)
			}
		})
	}
}

func TestSubmitSolutionAcceptsC17(t *testing.T) {
	pool, blobs, ctx, slug := submitFixture(t, "public")
	jobs := pgqueue.New(pool)
	t.Cleanup(jobs.Close)
	service := NewService(pool, blobs, jobs.EnqueueTx, testLanguages(t), 1, defaultTestSubmitLimits)
	res, err := service.SubmitSolution(ctx, connect.NewRequest(&v1.SubmitSolutionRequest{
		ProblemSlug: slug, Language: "c17", Source: "int main(void) { return 0; }",
	}))
	if err != nil {
		t.Fatal(err)
	}
	cleanupQueuedSubmission(t, pool, res.Msg.SubmissionId)
	submission, err := db.New(pool).GetSubmission(ctx, res.Msg.SubmissionId)
	if err != nil || submission.Language != "c17" {
		t.Fatalf("submitted language = %q, err %v", submission.Language, err)
	}
}

func TestSubmitSolutionQueuesJob(t *testing.T) {
	pool, blobs, ctx, slug := submitFixture(t, "public")
	jobs := pgqueue.New(pool)
	t.Cleanup(jobs.Close)
	service := NewService(pool, blobs, jobs.EnqueueTx, testLanguages(t), 1, defaultTestSubmitLimits)
	const source = "print(\"é\")\n"
	res, err := service.SubmitSolution(ctx, connect.NewRequest(&v1.SubmitSolutionRequest{ProblemSlug: slug, Language: "python3", Source: source}))
	if err != nil {
		t.Fatal(err)
	}
	id := res.Msg.GetSubmissionId()
	key := fmt.Sprintf("judge:%d:1", id)
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM jobs WHERE dedupe_key = $1`, key) })
	q := db.New(pool)
	submission, err := q.GetSubmission(ctx, id)
	user, _ := auth.UserFrom(ctx)
	if err != nil || submission.UserID != user.ID || submission.Language != "python3" || submission.ProblemRevision != 1 ||
		submission.Attempt != 1 || submission.Status != db.SubmissionStatusQueued || submission.Source != "" || submission.SourceHash == nil {
		t.Fatalf("unexpected submission %+v, err %v", submission, err)
	}
	var submissions, attempts int
	err = pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM submissions WHERE user_id = $1),
		(SELECT count(*) FROM submission_attempts WHERE submission_id = $2)`, user.ID, id).Scan(&submissions, &attempts)
	if err != nil || submissions != 1 || attempts != 1 {
		t.Fatalf("submission count %d, attempt count %d, err %v", submissions, attempts, err)
	}
	attempt, err := q.GetAttempt(ctx, db.GetAttemptParams{SubmissionID: id, Attempt: 1})
	if err != nil || attempt.Status != db.SubmissionStatusQueued {
		t.Fatalf("unexpected attempt %+v, err %v", attempt, err)
	}
	var kind string
	var payload []byte
	err = pool.QueryRow(ctx, `SELECT kind, payload FROM jobs WHERE dedupe_key = $1`, key).Scan(&kind, &payload)
	if err != nil || kind != "judge" || string(payload) != fmt.Sprintf(`{"submission_id":%d}`, id) {
		t.Fatalf("unexpected job %q %s, err %v", kind, payload, err)
	}
	reader, err := blobs.Get(ctx, blob.Key(*submission.SourceHash))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	body, err := io.ReadAll(reader)
	if err != nil || string(body) != source {
		t.Fatalf("unexpected blob %q, err %v", body, err)
	}
}

type blobStoreAfterPut struct {
	blob.Store
	afterPut func(context.Context) error
}

func (s blobStoreAfterPut) Put(ctx context.Context, source io.Reader) (blob.Key, int64, error) {
	key, size, err := s.Store.Put(ctx, source)
	if err != nil {
		return key, size, err
	}
	return key, size, s.afterPut(ctx)
}

func TestSubmitSolutionRechecksProblemAfterSourceWrite(t *testing.T) {
	for _, tc := range []struct {
		name       string
		visibility string
	}{
		{"uses the latest revision", "public"},
		{"rejects a problem that became private", "private"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pool, blobs, ctx, slug := submitFixture(t, "public")
			jobs := pgqueue.New(pool)
			t.Cleanup(jobs.Close)

			writeCompleted := false
			store := blobStoreAfterPut{Store: blobs, afterPut: func(ctx context.Context) error {
				// The problem edit must be able to commit before Put returns.
				editCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
				defer cancel()
				_, err := pool.Exec(editCtx,
					`UPDATE problems SET visibility = $1, revision = revision + 1 WHERE slug = $2`,
					tc.visibility, slug)
				writeCompleted = err == nil
				return err
			}}
			service := NewService(pool, store, jobs.EnqueueTx, testLanguages(t), 1, defaultTestSubmitLimits)
			res, err := service.SubmitSolution(ctx, connect.NewRequest(&v1.SubmitSolutionRequest{
				ProblemSlug: slug, Language: "python3", Source: "print(1)",
			}))
			if !writeCompleted {
				t.Fatalf("problem edit could not commit during Put: %v", err)
			}
			if tc.visibility == "private" {
				if connect.CodeOf(err) != connect.CodeNotFound {
					t.Fatalf("wanted NotFound, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			id := res.Msg.GetSubmissionId()
			t.Cleanup(func() {
				_, _ = pool.Exec(context.Background(), `DELETE FROM jobs WHERE dedupe_key = $1`, fmt.Sprintf("judge:%d:1", id))
			})
			submission, err := db.New(pool).GetSubmission(ctx, id)
			if err != nil || submission.ProblemRevision != 2 {
				t.Fatalf("wanted problem revision 2, got %d, err %v", submission.ProblemRevision, err)
			}
		})
	}
}

func TestSubmitSolutionRollsBackWhenEnqueueFails(t *testing.T) {
	pool, blobs, ctx, slug := submitFixture(t, "public")
	jobs := pgqueue.New(pool)
	t.Cleanup(jobs.Close)
	var key string
	var payload struct {
		SubmissionID int64 `json:"submission_id"`
	}
	service := NewService(pool, blobs, func(ctx context.Context, tx pgx.Tx, job queue.Job) (string, error) {
		if err := json.Unmarshal(job.Payload, &payload); err != nil {
			return "", err
		}
		if _, err := jobs.EnqueueTx(ctx, tx, job); err != nil {
			return "", err
		}
		key = job.DedupeKey
		return "", errors.New("forced enqueue failure")
	}, testLanguages(t), 1, defaultTestSubmitLimits)
	_, err := service.SubmitSolution(ctx, connect.NewRequest(&v1.SubmitSolutionRequest{ProblemSlug: slug, Language: "cpp17", Source: "int main() {}"}))
	if connect.CodeOf(err) != connect.CodeInternal || key == "" {
		t.Fatalf("expected the forced enqueue failure, got %v", err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM jobs WHERE dedupe_key = $1`, key) })
	var rows int
	err = pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM submissions WHERE id = $1) +
		(SELECT count(*) FROM submission_attempts WHERE submission_id = $1) +
		(SELECT count(*) FROM jobs WHERE dedupe_key = $2)`, payload.SubmissionID, key).Scan(&rows)
	if err != nil || rows != 0 {
		t.Fatalf("rollback left %d rows, err %v", rows, err)
	}
}
