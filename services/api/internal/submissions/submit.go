package submissions

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ACM-VIT/valence/gen/go/db"
	v1 "github.com/ACM-VIT/valence/gen/go/valence/v1"
	"github.com/ACM-VIT/valence/pkg/blob"
	"github.com/ACM-VIT/valence/pkg/queue"
	"github.com/ACM-VIT/valence/services/api/internal/auth"
)

type enqueueFunc func(context.Context, pgx.Tx, queue.Job) (string, error)

type Service struct {
	pool         *pgxpool.Pool
	blobs        blob.Store
	enqueue      enqueueFunc
	maxCodeBytes int
}

func NewService(pool *pgxpool.Pool, blobs blob.Store, enqueue enqueueFunc, maxCodeKiB int) *Service {
	return &Service{pool: pool, blobs: blobs, enqueue: enqueue, maxCodeBytes: maxCodeKiB * 1024}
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
	switch in.Language {
	case "cpp17", "python3":
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("unsupported language"))
	}
	if in.Source == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("source is empty"))
	}
	if len(in.Source) > s.maxCodeBytes {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("source exceeds the size limit"))
	}

	const firstAttempt = 1
	_, roleErr := auth.RequireRole(ctx, "setter")
	var id int64
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		problem, err := q.GetProblemForSubmission(ctx, db.GetProblemForSubmissionParams{
			Slug:           in.ProblemSlug,
			IncludePrivate: roleErr == nil,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return connect.NewError(connect.CodeNotFound, errors.New("problem not found"))
		}
		if err != nil {
			return fmt.Errorf("lookup problem: %w", err)
		}

		key, _, err := s.blobs.Put(ctx, strings.NewReader(in.Source))
		if err != nil {
			return fmt.Errorf("store source: %w", err)
		}
		hash := string(key)
		// New submissions keep their source in the blob store.
		id, err = q.CreateSubmission(ctx, db.CreateSubmissionParams{
			UserID:          user.ID,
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
