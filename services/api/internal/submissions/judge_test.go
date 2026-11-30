package submissions

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"connectrpc.com/connect"

	"github.com/ACM-VIT/valence/gen/go/db"
	v1 "github.com/ACM-VIT/valence/gen/go/valence/v1"
	"github.com/ACM-VIT/valence/gen/go/valence/v1/valencev1connect"
)

const judgeTestSecret = "test-worker-secret"

func judgeRequest[T any](msg *T, secret string) *connect.Request[T] {
	req := connect.NewRequest(msg)
	if secret != "" {
		req.Header().Set("Authorization", "Bearer "+secret)
	}
	return req
}

func TestJudgeRequiresAuthorization(t *testing.T) {
	mux := http.NewServeMux()
	mux.Handle(NewJudgeHandler(nil, judgeTestSecret))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	client := valencev1connect.NewJudgeServiceClient(srv.Client(), srv.URL)

	for _, secret := range []string{"", "wrong-secret"} {
		_, err := client.ClaimAttempt(t.Context(), judgeRequest(&v1.ClaimAttemptRequest{
			SubmissionId: 1, Attempt: 1, LeaseToken: "lease-a", LeaseGeneration: 1,
		}, secret))
		if connect.CodeOf(err) != connect.CodeUnauthenticated {
			t.Fatalf("want unauthenticated, got %v", err)
		}
	}

	req := httptest.NewRequest(http.MethodPost, valencev1connect.JudgeServiceClaimAttemptProcedure, strings.NewReader("{"))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("invalid body without credentials: want HTTP 401, got %d", rec.Code)
	}
}

func TestJudgeServiceLifecycle(t *testing.T) {
	pool, userID, problemID := setup(t)
	q := db.New(pool)
	id := submit(t, q, userID, problemID)
	mux := http.NewServeMux()
	mux.Handle(NewJudgeHandler(pool, judgeTestSecret))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	client := valencev1connect.NewJudgeServiceClient(srv.Client(), srv.URL)
	ctx := t.Context()

	claim := func(token string, generation int32) error {
		_, err := client.ClaimAttempt(ctx, judgeRequest(&v1.ClaimAttemptRequest{
			SubmissionId: id, Attempt: 1, LeaseToken: token, LeaseGeneration: generation,
		}, judgeTestSecret))
		return err
	}
	progress := func(token, status string) error {
		_, err := client.ReportProgress(ctx, judgeRequest(&v1.ReportProgressRequest{
			SubmissionId: id, Attempt: 1, LeaseToken: token, Status: status,
		}, judgeTestSecret))
		return err
	}
	report := func(token, verdict string) error {
		_, err := client.ReportResult(ctx, judgeRequest(&v1.ReportResultRequest{
			SubmissionId: id, Attempt: 1, LeaseToken: token, Verdict: verdict,
			Tests: []*v1.JudgeTestResult{{Ordinal: 1, Verdict: verdict, TimeMs: 10, MemoryKib: 64}},
		}, judgeTestSecret))
		return err
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	failedPrecondition := func(err error) {
		t.Helper()
		if connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("want failed precondition, got %v", err)
		}
	}

	failedPrecondition(progress("lease-a", "running"))
	must(claim("lease-a", 1))
	must(claim("lease-b", 2)) // Reclaim before the first worker reports progress.
	failedPrecondition(claim("lease-a", 1))
	failedPrecondition(progress("lease-a", "compiling"))
	failedPrecondition(report("lease-a", "AC"))

	must(progress("lease-b", "compiling"))
	must(report("lease-b", "WA"))
	before, err := q.GetSubmission(ctx, id)
	must(err)
	beforeTests, err := q.ListTestResults(ctx, db.ListTestResultsParams{SubmissionID: id, Attempt: 1})
	must(err)
	if before.Status != db.SubmissionStatusFinalized || !before.Verdict.Valid ||
		before.Verdict.Verdict != db.VerdictWA || len(beforeTests) != 1 || beforeTests[0].Verdict != db.VerdictWA {
		t.Fatalf("unexpected final result: %+v, tests %+v", before, beforeTests)
	}

	must(report("lease-b", "WA"))
	must(report("lease-b", "AC")) // The first accepted final report wins.
	failedPrecondition(report("lease-a", "AC"))

	after, err := q.GetSubmission(ctx, id)
	must(err)
	afterTests, err := q.ListTestResults(ctx, db.ListTestResultsParams{SubmissionID: id, Attempt: 1})
	must(err)
	if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(beforeTests, afterTests) {
		t.Fatalf("replays changed the final submission or test rows")
	}
}
