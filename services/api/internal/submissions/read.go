package submissions

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"strconv"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/ACM-VIT/valence/gen/go/db"
	v1 "github.com/ACM-VIT/valence/gen/go/valence/v1"
	"github.com/ACM-VIT/valence/services/api/internal/auth"
)

const (
	defaultPageSize = 50
	maxPageSize     = 100
)

func (s *Service) GetSubmission(ctx context.Context, req *connect.Request[v1.GetSubmissionRequest]) (*connect.Response[v1.GetSubmissionResponse], error) {
	user, ok := auth.UserFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("sign in to read submissions"))
	}
	if req.Msg.Id <= 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("id must be positive"))
	}

	res := &v1.GetSubmissionResponse{}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := db.New(tx)
		sub, err := q.GetSubmission(ctx, req.Msg.Id)
		if err != nil {
			return err
		}
		if sub.UserID != user.ID && user.Role != "admin" {
			return pgx.ErrNoRows
		}

		res.Submission = &v1.SubmissionSummary{
			Id: sub.ID, ProblemId: sub.ProblemID, Language: sub.Language, Status: string(sub.Status),
			Verdict: publicVerdict(sub.Verdict), TimeMs: sub.TimeMs, MemoryKib: sub.MemoryKib,
			CreatedAt: timestamppb.New(sub.CreatedAt),
		}
		key := db.GetAttemptParams{SubmissionID: sub.ID, Attempt: sub.Attempt}
		attempt, err := q.GetAttempt(ctx, key)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		res.CompileOutput = attempt.CompileOutput
		tests, err := q.ListTestResults(ctx, db.ListTestResultsParams(key))
		if err != nil {
			return err
		}
		for _, row := range tests {
			test := &v1.SubmissionTestResult{Verdict: string(row.Verdict), TimeMs: &row.TimeMs}
			if row.IsSample {
				test.MemoryKib = &row.MemoryKib
				test.CheckerMessage = row.CheckerMessage
			}
			res.Tests = append(res.Tests, test)
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("submission not found"))
	}
	if err != nil {
		return nil, readError(ctx, err)
	}
	return connect.NewResponse(res), nil
}

func (s *Service) ListMySubmissions(ctx context.Context, req *connect.Request[v1.ListMySubmissionsRequest]) (*connect.Response[v1.ListMySubmissionsResponse], error) {
	user, ok := auth.UserFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("sign in to read submissions"))
	}

	size := req.Msg.PageSize
	switch {
	case size < 0:
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("page_size must not be negative"))
	case size == 0:
		size = defaultPageSize
	case size > maxPageSize:
		size = maxPageSize
	}

	before := int64(math.MaxInt64)
	if token := req.Msg.PageToken; token != "" {
		var err error
		before, err = strconv.ParseInt(token, 10, 64)
		if err != nil || before <= 0 {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid page_token"))
		}
	}

	q := db.New(s.pool)
	res := &v1.ListMySubmissionsResponse{}
	params := db.ListUserSubmissionsParams{UserID: user.ID, BeforeID: before, PageSize: size + 1}
	if slug := req.Msg.ProblemSlug; slug != "" {
		problem, err := q.GetProblemBySlug(ctx, slug)
		if errors.Is(err, pgx.ErrNoRows) {
			return connect.NewResponse(res), nil
		}
		if err != nil {
			return nil, readError(ctx, err)
		}
		params.ProblemID = &problem.ID
	}

	rows, err := q.ListUserSubmissions(ctx, params)
	if err != nil {
		return nil, readError(ctx, err)
	}
	if len(rows) > int(size) {
		rows = rows[:size]
		res.NextPageToken = strconv.FormatInt(rows[len(rows)-1].ID, 10)
	}
	for _, row := range rows {
		res.Submissions = append(res.Submissions, &v1.SubmissionSummary{
			Id: row.ID, ProblemId: row.ProblemID, Language: row.Language, Status: string(row.Status),
			Verdict: publicVerdict(row.Verdict), TimeMs: row.TimeMs, MemoryKib: row.MemoryKib,
			CreatedAt: timestamppb.New(row.CreatedAt),
		})
	}
	return connect.NewResponse(res), nil
}

func publicVerdict(verdict db.NullVerdict) *string {
	if !verdict.Valid {
		return nil
	}
	value := string(verdict.Verdict)
	return &value
}

func readError(ctx context.Context, err error) error {
	slog.ErrorContext(ctx, "read submissions", "err", err)
	return connect.NewError(connect.CodeInternal, errors.New("could not read submissions"))
}
