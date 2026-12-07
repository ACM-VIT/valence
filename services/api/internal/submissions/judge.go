package submissions

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ACM-VIT/valence/gen/go/db"
	v1 "github.com/ACM-VIT/valence/gen/go/valence/v1"
	"github.com/ACM-VIT/valence/gen/go/valence/v1/valencev1connect"
)

type judgeService struct {
	store *Store
	q     *db.Queries
}

// NewJudgeHandler returns the bearer-authenticated worker RPC handler.
func NewJudgeHandler(pool *pgxpool.Pool, secret string) (string, http.Handler) {
	path, handler := valencev1connect.NewJudgeServiceHandler(&judgeService{
		store: NewStore(pool),
		q:     db.New(pool),
	})
	expected := sha256.Sum256([]byte("Bearer " + secret))
	writer := connect.NewErrorWriter()
	return path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		provided := sha256.Sum256([]byte(r.Header.Get("Authorization")))
		if secret == "" || subtle.ConstantTimeCompare(provided[:], expected[:]) != 1 {
			err := connect.NewError(connect.CodeUnauthenticated, errors.New("invalid judge authorization"))
			_ = writer.Write(w, r, err)
			return
		}
		handler.ServeHTTP(w, r)
	})
}

type workerAttempt interface {
	GetSubmissionId() int64
	GetAttempt() int32
	GetLeaseToken() string
}

func workerAttemptKey(in workerAttempt) (db.GetAttemptParams, error) {
	if in.GetSubmissionId() <= 0 || in.GetAttempt() <= 0 {
		return db.GetAttemptParams{}, invalidJudgeRequest("positive submission_id and attempt required")
	}
	token := in.GetLeaseToken()
	if token == "" || strings.ContainsRune(token, '\x00') {
		return db.GetAttemptParams{}, invalidJudgeRequest("valid lease_token required")
	}
	return db.GetAttemptParams{SubmissionID: in.GetSubmissionId(), Attempt: in.GetAttempt()}, nil
}

func (s *judgeService) ClaimAttempt(ctx context.Context, req *connect.Request[v1.ClaimAttemptRequest]) (*connect.Response[v1.ClaimAttemptResponse], error) {
	in := req.Msg
	key, err := workerAttemptKey(in)
	if err != nil {
		return nil, err
	}
	if in.LeaseGeneration <= 0 {
		return nil, invalidJudgeRequest("positive lease_generation required")
	}
	attempt, err := s.q.GetAttempt(ctx, key)
	if err != nil {
		return nil, judgeRPCError(ctx, err)
	}
	err = s.store.Claim(ctx, key.SubmissionID, key.Attempt, in.LeaseToken, in.LeaseGeneration, attempt.Status)
	if err != nil {
		return nil, judgeRPCError(ctx, err)
	}
	return connect.NewResponse(&v1.ClaimAttemptResponse{}), nil
}

func (s *judgeService) ReportProgress(ctx context.Context, req *connect.Request[v1.ReportProgressRequest]) (*connect.Response[v1.ReportProgressResponse], error) {
	in := req.Msg
	key, err := workerAttemptKey(in)
	if err != nil {
		return nil, err
	}
	if in.CurrentTest != nil && *in.CurrentTest <= 0 {
		return nil, invalidJudgeRequest("current_test must be positive when provided")
	}
	if in.ProgressSequence <= 0 {
		return nil, invalidJudgeRequest("positive progress_sequence required")
	}
	attempt, err := s.q.GetAttempt(ctx, key)
	if err != nil {
		return nil, judgeRPCError(ctx, err)
	}
	err = s.store.SetStatus(ctx, key.SubmissionID, key.Attempt, in.LeaseToken, in.ProgressSequence,
		attempt.Status, db.SubmissionStatus(in.Status), in.CurrentTest)
	if err != nil {
		return nil, judgeRPCError(ctx, err)
	}
	return connect.NewResponse(&v1.ReportProgressResponse{}), nil
}

func (s *judgeService) ReportResult(ctx context.Context, req *connect.Request[v1.ReportResultRequest]) (*connect.Response[v1.ReportResultResponse], error) {
	in := req.Msg
	key, err := workerAttemptKey(in)
	if err != nil {
		return nil, err
	}
	result, err := judgeResult(in)
	if err != nil {
		return nil, err
	}

	saved, err := s.store.Finalize(ctx, key.SubmissionID, key.Attempt, in.LeaseToken, result)
	if err != nil {
		return nil, judgeRPCError(ctx, err)
	}
	if !saved {
		// Finalize can report a no-op for a retry or for a lost lease.
		attempt, err := s.q.GetAttempt(ctx, key)
		if err != nil {
			return nil, judgeRPCError(ctx, err)
		}
		if attempt.Status != db.SubmissionStatusFinalized ||
			attempt.LeaseToken == nil || *attempt.LeaseToken != in.LeaseToken {
			return nil, judgeRPCError(ctx, ErrStale)
		}
	}
	return connect.NewResponse(&v1.ReportResultResponse{}), nil
}

func judgeResult(in *v1.ReportResultRequest) (Result, error) {
	verdict := db.Verdict(in.Verdict)
	if !validJudgeVerdict(verdict) || in.GetTimeMs() < 0 || in.GetMemoryKib() < 0 {
		return Result{}, invalidJudgeRequest("invalid verdict, time_ms or memory_kib")
	}
	output := in.GetCompileOutput()
	if len(output) > 64*1024 || strings.ContainsRune(output, '\x00') {
		return Result{}, invalidJudgeRequest("invalid compile_output")
	}
	tests := make([]TestResult, 0, len(in.Tests))
	seen := make(map[int32]struct{}, len(in.Tests))
	for _, test := range in.Tests {
		testVerdict := db.Verdict(test.GetVerdict())
		if test.GetOrdinal() <= 0 || !validJudgeVerdict(testVerdict) || test.GetTimeMs() < 0 || test.GetMemoryKib() < 0 {
			return Result{}, invalidJudgeRequest("invalid test result")
		}
		message := test.GetCheckerMessage()
		if len(message) > 4096 || strings.ContainsRune(message, '\x00') {
			return Result{}, invalidJudgeRequest("invalid checker_message")
		}
		if _, duplicate := seen[test.Ordinal]; duplicate {
			return Result{}, invalidJudgeRequest("duplicate test ordinal")
		}
		seen[test.Ordinal] = struct{}{}
		tests = append(tests, TestResult{
			Ordinal: test.Ordinal, Verdict: testVerdict, TimeMS: test.TimeMs, MemoryKiB: test.MemoryKib,
			CheckerMessage: message,
		})
	}
	return Result{
		Verdict: verdict, TimeMS: in.TimeMs, MemoryKiB: in.MemoryKib, CompileOutput: in.CompileOutput, Tests: tests,
	}, nil
}

func validJudgeVerdict(verdict db.Verdict) bool {
	switch verdict {
	case db.VerdictAC, db.VerdictWA, db.VerdictTLE, db.VerdictMLE, db.VerdictRE, db.VerdictOLE, db.VerdictCE, db.VerdictIE:
		return true
	default:
		return false
	}
}

func invalidJudgeRequest(message string) error {
	return connect.NewError(connect.CodeInvalidArgument, errors.New(message))
}

func judgeRPCError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return connect.NewError(connect.CodeNotFound, errors.New("attempt not found"))
	case errors.Is(err, ErrStale), errors.Is(err, ErrBadTransition):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, ErrNoLease):
		return connect.NewError(connect.CodeInvalidArgument, err)
	default:
		slog.ErrorContext(ctx, "judge service", "err", err)
		return connect.NewError(connect.CodeInternal, errors.New("could not update attempt"))
	}
}
