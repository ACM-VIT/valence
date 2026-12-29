package worker

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"

	"github.com/ACM-VIT/valence/gen/go/db"
	v1 "github.com/ACM-VIT/valence/gen/go/valence/v1"
	"github.com/ACM-VIT/valence/pkg/judge"
	"github.com/ACM-VIT/valence/pkg/queue"
	"github.com/ACM-VIT/valence/pkg/queue/memqueue"
)

type recorder struct {
	claim                                     *v1.ClaimAttemptRequest
	progress                                  []*v1.ReportProgressRequest
	result                                    *v1.ReportResultRequest
	claimErr, progressErr, resultErr, loadErr error
	state                                     db.SubmissionAttempt
}

func (r *recorder) ClaimAttempt(_ context.Context, req *connect.Request[v1.ClaimAttemptRequest]) (*connect.Response[v1.ClaimAttemptResponse], error) {
	r.claim = req.Msg
	return nil, r.claimErr
}

func (r *recorder) ReportProgress(_ context.Context, req *connect.Request[v1.ReportProgressRequest]) (*connect.Response[v1.ReportProgressResponse], error) {
	r.progress = append(r.progress, req.Msg)
	return nil, r.progressErr
}

func (r *recorder) ReportResult(_ context.Context, req *connect.Request[v1.ReportResultRequest]) (*connect.Response[v1.ReportResultResponse], error) {
	r.result = req.Msg
	return nil, r.resultErr
}

func (r *recorder) Load(_ context.Context, id int64, attempt int32) (judge.Job, error) {
	return judge.Job{SubmissionID: id, Attempt: int(attempt)}, r.loadErr
}

func (r *recorder) Attempt(context.Context, int64, int32) (db.SubmissionAttempt, error) {
	return r.state, nil
}

func enqueue(t *testing.T, jobs queue.Queue) {
	t.Helper()
	_, err := jobs.Enqueue(t.Context(), queue.Job{Kind: "judge", Payload: []byte(`{"submission_id":42}`)})
	if err != nil {
		t.Fatal(err)
	}
}

func leaseJob(t *testing.T, w *Worker) queue.Lease {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	lease, err := w.jobs.Lease(ctx, []string{"judge"}, w.ttl)
	if err != nil {
		t.Fatal(err)
	}
	return lease
}

func TestRunRenewsAndReportsBeforeAck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		r := &recorder{}
		q := &observedQueue{Queue: memqueue.New()}
		enqueue(t, q)
		q.onAck = func(lease queue.Lease) {
			if r.result == nil || r.result.LeaseToken != lease.Token {
				t.Error("acknowledged before reporting the result for this lease")
			}
			cancel()
		}
		w := New(q, r, r, func(_ context.Context, job judge.Job, report func(judge.Progress)) (judge.Result, error) {
			if r.claim == nil || job.SubmissionID != 42 || job.Attempt != 1 {
				t.Fatal("judged before claim or wrong job")
			}
			report(judge.Progress{Stage: judge.Compiling})
			time.Sleep(65 * time.Second)
			other, stop := context.WithTimeout(ctx, time.Second)
			defer stop()
			if _, err := q.Lease(other, []string{"judge"}, time.Minute); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("lost lease during long run: %v", err)
			}
			report(judge.Progress{Stage: judge.Running, Test: 1})
			report(judge.Progress{Stage: judge.Checking, Test: 1})
			return judge.Result{Verdict: judge.WrongAnswer, MaxTime: 12 * time.Millisecond, MaxMemoryKiB: 456,
				Tests: []judge.TestResult{{Ordinal: 1, Verdict: judge.WrongAnswer, Time: 12 * time.Millisecond, MemoryKiB: 456, CheckerMessage: "token 1 differs"}}}, nil
		})
		w.Run(ctx)
		if r.claim.SubmissionId != 42 || r.claim.Attempt != 1 || r.claim.LeaseGeneration != 1 || r.claim.LeaseToken == "" {
			t.Fatalf("claim: %v", r.claim)
		}
		if len(r.progress) != 3 {
			t.Fatalf("progress: %v", r.progress)
		}
		for i, p := range r.progress {
			if p.LeaseToken != r.claim.LeaseToken || p.ProgressSequence != int64(i+1) ||
				p.Status != []string{"compiling", "running", "checking"}[i] || p.GetCurrentTest() != min(1, int32(i)) {
				t.Fatalf("progress %d: %v", i, p)
			}
		}
		m := r.result
		if m.Verdict != "WA" || m.GetTimeMs() != 12 || m.GetMemoryKib() != 456 || len(m.Tests) != 1 ||
			m.Tests[0].CheckerMessage != "token 1 differs" || m.Tests[0].TimeMs != 12 || m.Tests[0].MemoryKib != 456 {
			t.Fatalf("result: %v", m)
		}
	})
}

type observedQueue struct {
	queue.Queue
	onAck func(queue.Lease)
}

func (q *observedQueue) Ack(ctx context.Context, l queue.Lease) error {
	if err := q.Queue.Ack(ctx, l); err != nil {
		return err
	}
	q.onAck(l)
	return nil
}

func TestTransientErrorReleasesJobForNewClaim(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &recorder{}
		q := memqueue.New()
		enqueue(t, q)
		failed := errors.New("isolate unavailable")
		w := New(q, r, r, func(_ context.Context, job judge.Job, report func(judge.Progress)) (judge.Result, error) {
			report(judge.Progress{Stage: judge.Compiling})
			if r.claim.LeaseGeneration == 1 {
				return judge.Result{}, failed
			}
			return judge.Result{Verdict: judge.CompilationError, CompileOutput: "bad syntax"}, nil
		})
		first := leaseJob(t, w)
		if err := w.handle(t.Context(), first); !errors.Is(err, failed) || r.result != nil ||
			len(r.progress) != 2 || r.progress[1].Status != "retryable_error" || r.progress[1].ProgressSequence != 2 {
			t.Fatalf("first run: %v, %v, %v", err, r.progress, r.result)
		}
		second := leaseJob(t, w)
		if time.Now().After(first.Deadline) || second.Attempt != 2 || second.Token == first.Token {
			t.Fatalf("expected a fresh lease before expiry: %+v", second)
		}
		if err := w.handle(t.Context(), second); err != nil {
			t.Fatal(err)
		}
		if r.claim.Attempt != 1 || r.claim.LeaseGeneration != 2 || r.claim.LeaseToken != second.Token ||
			r.progress[2].ProgressSequence != 1 || r.result.GetCompileOutput() != "bad syntax" || r.result.GetVerdict() != "CE" {
			t.Fatalf("retry: %v, %v, %v", r.claim, r.progress, r.result)
		}
	})
}

func TestResultRPCFailureAndRedelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &recorder{resultErr: errors.New("lost response")}
		q := memqueue.New()
		enqueue(t, q)
		runs := 0
		w := New(q, r, r, func(context.Context, judge.Job, func(judge.Progress)) (judge.Result, error) {
			runs++
			return judge.Result{Verdict: judge.Accepted}, nil
		})
		if err := w.handle(t.Context(), leaseJob(t, w)); !errors.Is(err, r.resultErr) {
			t.Fatalf("failed report: %v", err)
		}
		r.claimErr = connect.NewError(connect.CodeFailedPrecondition, errors.New("stale"))
		if err := w.handle(t.Context(), leaseJob(t, w)); err == nil {
			t.Fatal("acked stale claim without a final result")
		}
		r.state.Status = db.SubmissionStatusFinalized
		lease := leaseJob(t, w)
		if err := w.handle(t.Context(), lease); err != nil {
			t.Fatal(err)
		}
		if err := q.Ack(t.Context(), lease); !errors.Is(err, queue.ErrLeaseLost) || runs != 1 {
			t.Fatalf("redelivered finalized job: %v, %d runs", err, runs)
		}
	})
}

func TestLostLeaseOrFailedProgressCancelsExecution(t *testing.T) {
	for _, lost := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			r := &recorder{}
			q := memqueue.New()
			enqueue(t, q)
			w := New(q, r, r, nil)
			lease := leaseJob(t, w)
			want := queue.ErrLeaseLost
			if !lost {
				want = errors.New("progress failed")
				r.progressErr = want
			}
			w.judge = func(ctx context.Context, _ judge.Job, report func(judge.Progress)) (judge.Result, error) {
				report(judge.Progress{Stage: judge.Compiling})
				if lost {
					if err := q.Nack(ctx, lease, 0); err != nil {
						t.Fatal(err)
					}
				}
				<-ctx.Done()
				return judge.Result{Verdict: judge.Accepted}, nil
			}
			if err := w.handle(t.Context(), lease); !errors.Is(err, want) || r.result != nil {
				t.Fatalf("cancelled execution: %v, result %v", err, r.result)
			}
		})
	}
}

func TestMissingRevisionReportsInternalError(t *testing.T) {
	r := &recorder{loadErr: ErrRevisionUnavailable}
	q := memqueue.New()
	enqueue(t, q)
	w := New(q, r, r, nil)
	if err := w.handle(t.Context(), leaseJob(t, w)); err != nil || r.result.GetVerdict() != "IE" {
		t.Fatalf("missing revision: %v, %v", err, r.result)
	}
}

func TestRepeatedInfrastructureFailuresFinalize(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &recorder{loadErr: errors.New("corrupt blob")}
		q := memqueue.New()
		enqueue(t, q)
		w := New(q, r, r, nil)
		// Earlier interrupted deliveries did not report a judging error.
		for range 3 {
			if err := q.Nack(t.Context(), leaseJob(t, w), 0); err != nil {
				t.Fatal(err)
			}
		}
		for range 2 {
			if err := w.handle(t.Context(), leaseJob(t, w)); !errors.Is(err, r.loadErr) || r.result != nil {
				t.Fatalf("retry: %v, result %v", err, r.result)
			}
			r.state.InfraRetries++
		}
		if err := w.handle(t.Context(), leaseJob(t, w)); err != nil || r.result.GetVerdict() != "IE" || len(r.progress) != 2 {
			t.Fatalf("exhausted retries: %v, result %v, progress %v", err, r.result, r.progress)
		}
	})
}
