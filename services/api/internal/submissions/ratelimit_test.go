package submissions

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ACM-VIT/valence/gen/go/db"
	v1 "github.com/ACM-VIT/valence/gen/go/valence/v1"
	"github.com/ACM-VIT/valence/pkg/queue/pgqueue"
	"github.com/ACM-VIT/valence/services/api/internal/auth"
)

var defaultTestSubmitLimits = SubmitLimits{Cooldown: 5 * time.Second, MaxActive: 3}

func TestSubmitCooldownBeforeDatabase(t *testing.T) {
	now := time.Unix(0, 0)
	bucket := newSubmitCooldown(5*time.Second, func() time.Time { return now })
	if got := bucket.Take(1); got != 0 {
		t.Fatalf("first request waits %v", got)
	}
	now = now.Add(2500 * time.Millisecond)
	service := NewService(nil, nil, nil, testLanguages(t), 1, defaultTestSubmitLimits)
	service.cooldown = bucket
	ctx := auth.NewContext(t.Context(), auth.User{ID: 1})
	_, err := service.SubmitSolution(ctx, newSubmitRequest("sample"))
	assertSubmissionRetry(t, err, 3)
	if got := bucket.Take(2); got != 0 {
		t.Fatalf("other user waits %v", got)
	}
	now = now.Add(2500 * time.Millisecond)
	if got := bucket.Take(1); got != 0 {
		t.Fatalf("request at boundary waits %v", got)
	}
	if got := bucket.Take(2); got != 2500*time.Millisecond {
		t.Fatalf("other user's cooldown = %v", got)
	}
}

func TestSubmitActiveCapSurvivesNewService(t *testing.T) {
	pool, blobs, ctx, slug := submitFixture(t, "public")
	_, _, otherCtx, otherSlug := submitFixture(t, "public")
	q := db.New(pool)
	user, _ := auth.UserFrom(ctx)
	problem, err := q.GetProblemBySlug(ctx, slug)
	if err != nil {
		t.Fatal(err)
	}
	active := submit(t, q, user.ID, problem.ID)
	jobs := pgqueue.New(pool)
	t.Cleanup(jobs.Close)
	limits := SubmitLimits{Cooldown: 5 * time.Second, MaxActive: 1}
	service := NewService(pool, blobs, jobs.EnqueueTx, testLanguages(t), 1, limits)

	_, err = service.SubmitSolution(ctx, newSubmitRequest(slug))
	assertSubmissionRetry(t, err, 5)

	other, err := service.SubmitSolution(otherCtx, newSubmitRequest(otherSlug))
	if err != nil {
		t.Fatalf("other user was limited: %v", err)
	}
	cleanupQueuedSubmission(t, pool, other.Msg.SubmissionId)

	store := NewStore(pool)
	const token = "test-lease"
	if err := store.Claim(ctx, active, 1, token, 1, db.SubmissionStatusQueued); err != nil {
		t.Fatal(err)
	}
	if saved, err := store.Finalize(ctx, active, 1, token, Result{Verdict: db.VerdictAC}); err != nil || !saved {
		t.Fatalf("finalize saved=%v err=%v", saved, err)
	}
	service = NewService(pool, blobs, jobs.EnqueueTx, testLanguages(t), 1, limits)
	res, err := service.SubmitSolution(ctx, newSubmitRequest(slug))
	if err != nil {
		t.Fatalf("finalized submission occupied capacity: %v", err)
	}
	cleanupQueuedSubmission(t, pool, res.Msg.SubmissionId)
}

func TestSubmitConcurrentRequestsRespectActiveCap(t *testing.T) {
	pool, blobs, ctx, slug := submitFixture(t, "public")
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	jobs := pgqueue.New(pool)
	t.Cleanup(jobs.Close)

	arrived := make(chan struct{}, 2)
	release := make(chan struct{})
	blockingStore := blobStoreAfterPut{Store: blobs, afterPut: func(ctx context.Context) error {
		arrived <- struct{}{}
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
	limits := SubmitLimits{Cooldown: 5 * time.Second, MaxActive: 1}
	type outcome struct {
		res *connect.Response[v1.SubmitSolutionResponse]
		err error
	}
	results := make(chan outcome, 2)
	for range 2 {
		service := NewService(pool, blockingStore, jobs.EnqueueTx, testLanguages(t), 1, limits)
		go func() {
			res, err := service.SubmitSolution(ctx, newSubmitRequest(slug))
			results <- outcome{res: res, err: err}
		}()
	}
	for range 2 {
		select {
		case <-arrived:
		case <-ctx.Done():
			t.Fatal("both requests did not reach the blob write")
		}
	}
	close(release)

	var succeeded int
	for range 2 {
		got := <-results
		if got.err == nil {
			succeeded++
			cleanupQueuedSubmission(t, pool, got.res.Msg.SubmissionId)
		} else {
			assertSubmissionRetry(t, got.err, 5)
		}
	}
	if succeeded != 1 {
		t.Fatalf("accepted %d submissions, want 1", succeeded)
	}
}

func newSubmitRequest(slug string) *connect.Request[v1.SubmitSolutionRequest] {
	return connect.NewRequest(&v1.SubmitSolutionRequest{ProblemSlug: slug, Language: "python3", Source: "print(1)"})
}

func assertSubmissionRetry(t *testing.T, err error, seconds int64) {
	t.Helper()
	var rpcErr *connect.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code() != connect.CodeResourceExhausted || len(rpcErr.Details()) != 1 {
		t.Fatalf("expected ResourceExhausted with a retry hint, got %v", err)
	}
	detail, decodeErr := rpcErr.Details()[0].Value()
	retry, ok := detail.(*v1.SubmissionRetryInfo)
	if decodeErr != nil || !ok || retry.RetryAfterSeconds != seconds {
		t.Fatalf("retry hint = %v, err %v, want %d seconds", detail, decodeErr, seconds)
	}
}

func cleanupQueuedSubmission(t *testing.T, pool *pgxpool.Pool, id int64) {
	t.Helper()
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM jobs WHERE dedupe_key = $1`, fmt.Sprintf("judge:%d:1", id))
	})
}
