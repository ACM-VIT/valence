// Package worker runs one queue lease at a time in a dedicated sandbox.
package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"connectrpc.com/connect"

	"github.com/ACM-VIT/valence/gen/go/db"
	v1 "github.com/ACM-VIT/valence/gen/go/valence/v1"
	"github.com/ACM-VIT/valence/gen/go/valence/v1/valencev1connect"
	"github.com/ACM-VIT/valence/pkg/judge"
	"github.com/ACM-VIT/valence/pkg/queue"
)

type jobLoader interface {
	Load(context.Context, int64, int32) (judge.Job, error)
	Attempt(context.Context, int64, int32) (db.SubmissionAttempt, error)
}

type judgeFunc func(context.Context, judge.Job, func(judge.Progress)) (judge.Result, error)

type Worker struct {
	jobs   queue.Queue
	client valencev1connect.JudgeServiceClient
	loader jobLoader
	judge  judgeFunc
	ttl    time.Duration
}

func New(jobs queue.Queue, client valencev1connect.JudgeServiceClient, loader jobLoader, run judgeFunc) *Worker {
	return &Worker{jobs: jobs, client: client, loader: loader, judge: run, ttl: 30 * time.Second}
}

func (w *Worker) Run(ctx context.Context) {
	for ctx.Err() == nil {
		lease, err := w.jobs.Lease(ctx, []string{"judge"}, w.ttl)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			slog.ErrorContext(ctx, "lease judge job", "err", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
				continue
			}
		}
		if err := w.handle(ctx, lease); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "judge job", "job", lease.Job.ID, "generation", lease.Attempt, "err", err)
		}
	}
}

func (w *Worker) handle(ctx context.Context, lease queue.Lease) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	// Renew during the claim, reads, execution and final RPC. Join the
	// heartbeat before settling the lease so it cannot race Ack or Nack.
	renewCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		period := w.ttl / 3
		ticker := time.NewTicker(period)
		defer ticker.Stop()
		for {
			select {
			case <-renewCtx.Done():
				return
			case <-ticker.C:
				beatCtx, end := context.WithTimeout(renewCtx, period)
				_, err := w.jobs.Heartbeat(beatCtx, lease, w.ttl)
				end()
				if err != nil {
					if renewCtx.Err() == nil {
						cancel(fmt.Errorf("renew lease: %w", err))
					}
					return
				}
			}
		}
	}()

	err := w.process(ctx, lease)
	stop()
	<-done
	if cause := context.Cause(ctx); cause != nil {
		// Shutdown or uncertain ownership. Let the lease expire.
		return cause
	}
	settleCtx, finish := context.WithTimeout(ctx, w.ttl/3)
	defer finish()
	if err != nil {
		return errors.Join(err, w.jobs.Nack(settleCtx, lease, 5*time.Second))
	}
	return w.jobs.Ack(settleCtx, lease)
}

func (w *Worker) process(ctx context.Context, lease queue.Lease) error {
	// SubmitSolution enqueues only submission_id for the first attempt.
	// A redelivery increments the lease generation, never the attempt.
	payload := struct {
		ID      int64 `json:"submission_id"`
		Attempt int32 `json:"attempt"`
	}{Attempt: 1}
	if err := json.Unmarshal(lease.Job.Payload, &payload); err != nil || payload.ID <= 0 || payload.Attempt <= 0 {
		return errors.New("invalid judge job payload")
	}
	id, attempt := payload.ID, payload.Attempt
	_, err := w.client.ClaimAttempt(ctx, connect.NewRequest(&v1.ClaimAttemptRequest{
		SubmissionId: id, Attempt: attempt, LeaseToken: lease.Token, LeaseGeneration: int32(lease.Attempt),
	}))
	if connect.CodeOf(err) == connect.CodeFailedPrecondition {
		// A crash between ReportResult and Ack leaves an already finalized
		// attempt in the queue. Only a confirmed final result permits Ack.
		state, checkErr := w.loader.Attempt(ctx, id, attempt)
		if checkErr != nil {
			return checkErr
		}
		if state.Status == db.SubmissionStatusFinalized {
			return nil
		}
	}
	if err != nil {
		return fmt.Errorf("claim attempt: %w", err)
	}

	var sequence int64
	progress := func(stage string, test int) error {
		sequence++
		msg := &v1.ReportProgressRequest{
			SubmissionId: id, Attempt: attempt, LeaseToken: lease.Token,
			Status: stage, ProgressSequence: sequence,
		}
		if test > 0 {
			msg.CurrentTest = new(int32(test))
		}
		_, err := w.client.ReportProgress(ctx, connect.NewRequest(msg))
		return err
	}

	job, err := w.loader.Load(ctx, id, attempt)
	var result judge.Result
	switch {
	case errors.Is(err, ErrRevisionUnavailable):
		// Imports replace the previous test set. Never judge a submission
		// against tests from a different revision.
		result.Verdict = judge.InternalError
		err = nil
	case err == nil:
		runCtx, cancel := context.WithCancelCause(ctx)
		defer cancel(nil)
		result, err = w.judge(runCtx, job, func(p judge.Progress) {
			if runCtx.Err() != nil {
				return
			}
			if err := progress(string(p.Stage), p.Test); err != nil {
				cancel(fmt.Errorf("report progress: %w", err))
			}
		})
		if cause := context.Cause(runCtx); cause != nil {
			return cause
		}
	}
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if err != nil {
		// Count reported execution failures separately from queue deliveries.
		// A worker restart or a lost RPC must not exhaust the retry budget.
		const maxInfraRetries = 2
		state, checkErr := w.loader.Attempt(ctx, id, attempt)
		if checkErr != nil {
			return errors.Join(err, checkErr)
		}
		if state.InfraRetries < maxInfraRetries {
			return errors.Join(err, progress(string(db.SubmissionStatusRetryableError), 0))
		}
		slog.ErrorContext(ctx, "judge retries exhausted", "submission", id, "attempt", attempt, "err", err)
		result = judge.Result{Verdict: judge.InternalError}
	}
	_, err = w.client.ReportResult(ctx, connect.NewRequest(resultMessage(id, attempt, lease.Token, result)))
	if err != nil {
		return fmt.Errorf("report result: %w", err)
	}
	return nil
}

func resultMessage(id int64, attempt int32, token string, result judge.Result) *v1.ReportResultRequest {
	msg := &v1.ReportResultRequest{
		SubmissionId: id, Attempt: attempt, LeaseToken: token, Verdict: string(result.Verdict),
	}
	if result.CompileOutput != "" {
		msg.CompileOutput = &result.CompileOutput
	}
	if len(result.Tests) > 0 {
		msg.TimeMs = new(int32(result.MaxTime.Milliseconds()))
		msg.MemoryKib = new(int32(result.MaxMemoryKiB))
	}
	for _, test := range result.Tests {
		msg.Tests = append(msg.Tests, &v1.JudgeTestResult{
			Ordinal: int32(test.Ordinal), Verdict: string(test.Verdict),
			TimeMs: int32(test.Time.Milliseconds()), MemoryKib: int32(test.MemoryKiB),
			CheckerMessage: test.CheckerMessage,
		})
	}
	return msg
}
