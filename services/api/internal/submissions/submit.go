package submissions

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ACM-VIT/valence/gen/go/db"
	v1 "github.com/ACM-VIT/valence/gen/go/valence/v1"
	"github.com/ACM-VIT/valence/pkg/blob"
	"github.com/ACM-VIT/valence/pkg/lang"
	"github.com/ACM-VIT/valence/pkg/queue"
	"github.com/ACM-VIT/valence/services/api/internal/auth"
)

type enqueueFunc func(context.Context, pgx.Tx, queue.Job) (string, error)

type Service struct {
	pool         *pgxpool.Pool
	blobs        blob.Store
	enqueue      enqueueFunc
	languages    *lang.Registry
	maxCodeBytes int
	limits       SubmitLimits
	cooldown     submitCooldown
}

type SubmitLimits struct {
	Cooldown  time.Duration
	MaxActive int64
}

func NewService(pool *pgxpool.Pool, blobs blob.Store, enqueue enqueueFunc, languages *lang.Registry, maxCodeKiB int, limits SubmitLimits) *Service {
	return &Service{
		pool: pool, blobs: blobs, enqueue: enqueue, languages: languages, maxCodeBytes: maxCodeKiB * 1024,
		limits: limits, cooldown: newSubmitCooldown(limits.Cooldown, time.Now),
	}
}

func (s *Service) SubmitSolution(
	ctx context.Context,
	req *connect.Request[v1.SubmitSolutionRequest],
) (*connect.Response[v1.SubmitSolutionResponse], error) {
	user, ok := auth.UserFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("sign in to submit"))
	}

	in := req.Msg
	if _, ok := s.languages.Get(in.Language); !ok {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("unsupported language"))
	}
	if in.Source == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("source is empty"))
	}
	if len(in.Source) > s.maxCodeBytes {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("source exceeds the size limit"))
	}

	if retry := s.cooldown.Take(user.ID); retry > 0 {
		return nil, submissionLimited("submission cooldown", retry)
	}

	id, err := s.queueSubmission(ctx, user.ID, in)
	if err != nil {
		var rpcErr *connect.Error
		if errors.As(err, &rpcErr) {
			return nil, rpcErr
		}
		slog.ErrorContext(ctx, "submit solution", "err", err)
		return nil, connect.NewError(connect.CodeInternal, errors.New("could not submit solution"))
	}

	return connect.NewResponse(&v1.SubmitSolutionResponse{SubmissionId: id}), nil
}

func (s *Service) queueSubmission(ctx context.Context, userID int64, in *v1.SubmitSolutionRequest) (int64, error) {
	const firstAttempt = 1
	_, roleErr := auth.RequireRole(ctx, "setter")
	params := db.GetProblemForSubmissionParams{
		Slug:           in.ProblemSlug,
		IncludePrivate: roleErr == nil,
	}
	q := db.New(s.pool)
	if err := s.checkActiveSubmissions(ctx, q, userID); err != nil {
		return 0, err
	}
	// Check access before writing the source. The pool query releases its
	// connection and row lock before Put starts.
	if _, err := findProblemForSubmission(ctx, q, params); err != nil {
		return 0, err
	}
	key, _, err := s.blobs.Put(ctx, strings.NewReader(in.Source))
	if err != nil {
		return 0, fmt.Errorf("store source: %w", err)
	}
	hash := string(key)

	var id int64
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		q := db.New(tx)
		if _, err := q.LockSubmissionUser(ctx, userID); err != nil {
			return fmt.Errorf("lock submission user: %w", err)
		}
		if err := s.checkActiveSubmissions(ctx, q, userID); err != nil {
			return err
		}
		// Recheck visibility and hold the current revision through commit.
		problem, err := findProblemForSubmission(ctx, q, params)
		if err != nil {
			return err
		}
		id, err = q.CreateSubmission(ctx, db.CreateSubmissionParams{
			UserID:          userID,
			ProblemID:       problem.ID,
			ProblemRevision: problem.Revision,
			Language:        in.Language,
			SourceHash:      &hash,
		})
		if err != nil {
			return fmt.Errorf("create submission: %w", err)
		}
		if err := q.CreateAttempt(ctx, db.CreateAttemptParams{SubmissionID: id, Attempt: firstAttempt}); err != nil {
			return fmt.Errorf("create attempt: %w", err)
		}
		_, err = s.enqueue(ctx, tx, queue.Job{
			Kind:      "judge",
			DedupeKey: fmt.Sprintf("judge:%d:%d", id, firstAttempt),
			Payload:   fmt.Appendf(nil, `{"submission_id":%d}`, id),
		})
		if err != nil {
			return fmt.Errorf("enqueue judge job: %w", err)
		}
		return nil
	})
	return id, err
}

func findProblemForSubmission(ctx context.Context, q *db.Queries, params db.GetProblemForSubmissionParams) (db.GetProblemForSubmissionRow, error) {
	problem, err := q.GetProblemForSubmission(ctx, params)
	if errors.Is(err, pgx.ErrNoRows) {
		return problem, connect.NewError(connect.CodeNotFound, errors.New("problem not found"))
	}
	if err != nil {
		return problem, fmt.Errorf("lookup problem: %w", err)
	}
	return problem, nil
}
