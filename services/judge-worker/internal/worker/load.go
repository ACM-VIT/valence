package worker

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ACM-VIT/valence/gen/go/db"
	"github.com/ACM-VIT/valence/pkg/blob"
	"github.com/ACM-VIT/valence/pkg/judge"
)

var ErrRevisionUnavailable = errors.New("no tests for submitted problem revision")

type Loader struct {
	q            *db.Queries
	blobs        blob.Store
	maxCodeBytes int
}

func NewLoader(pool *pgxpool.Pool, blobs blob.Store, maxCodeBytes int) *Loader {
	return &Loader{q: db.New(pool), blobs: blobs, maxCodeBytes: maxCodeBytes}
}

func (l *Loader) Load(ctx context.Context, id int64, attempt int32) (judge.Job, error) {
	sub, err := l.q.GetSubmission(ctx, id)
	if err != nil {
		return judge.Job{}, fmt.Errorf("load submission: %w", err)
	}
	rows, err := l.q.ListJudgeTests(ctx, db.ListJudgeTestsParams{ID: sub.ProblemID, Revision: sub.ProblemRevision})
	if err != nil {
		return judge.Job{}, fmt.Errorf("load tests: %w", err)
	}
	if len(rows) == 0 {
		return judge.Job{}, ErrRevisionUnavailable
	}

	source, err := l.source(ctx, sub)
	if err != nil {
		return judge.Job{}, fmt.Errorf("load source: %w", err)
	}
	job := judge.Job{
		SubmissionID:   id,
		Attempt:        int(attempt),
		Language:       sub.Language,
		Source:         source,
		TimeLimit:      time.Duration(rows[0].TimeLimitMs) * time.Millisecond,
		MemoryLimitKiB: int64(rows[0].MemoryLimitKib),
		Checker:        rows[0].Checker,
		Tests:          make([]judge.Test, len(rows)),
	}
	for i, row := range rows {
		job.Tests[i] = judge.Test{Ordinal: int(row.Ordinal), Input: blob.Key(row.InputHash), Output: blob.Key(row.OutputHash)}
	}
	return job, nil
}

func (l *Loader) source(ctx context.Context, sub db.Submission) ([]byte, error) {
	source := []byte(sub.Source)
	if sub.SourceHash != nil {
		r, err := l.blobs.Get(ctx, blob.Key(*sub.SourceHash))
		if err != nil {
			return nil, err
		}
		defer r.Close()
		source, err = io.ReadAll(io.LimitReader(r, int64(l.maxCodeBytes)+1))
		if err != nil {
			return nil, err
		}
	}
	if len(source) == 0 || len(source) > l.maxCodeBytes {
		return nil, errors.New("invalid submission source size")
	}
	if sub.SourceHash != nil && fmt.Sprintf("%x", sha256.Sum256(source)) != *sub.SourceHash {
		return nil, errors.New("submission source digest mismatch")
	}
	return source, nil
}

func (l *Loader) Finalized(ctx context.Context, id int64, attempt int32) (bool, error) {
	row, err := l.q.GetAttempt(ctx, db.GetAttemptParams{SubmissionID: id, Attempt: attempt})
	return row.Status == db.SubmissionStatusFinalized, err
}
