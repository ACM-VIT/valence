package submissions

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/ACM-VIT/valence/gen/go/db"
	v1 "github.com/ACM-VIT/valence/gen/go/valence/v1"
	"github.com/ACM-VIT/valence/services/api/internal/auth"
)

func TestGetSubmissionOwnershipAndTestPrivacy(t *testing.T) {
	pool, ownerID, problemID := setup(t)
	_, otherID, _ := setup(t)
	ctx := t.Context()
	svc := NewService(pool, nil, nil, testLanguages(t), 0, defaultTestSubmitLimits)
	id := submit(t, db.New(pool), ownerID, problemID)
	if _, err := pool.Exec(ctx, `
		INSERT INTO tests (problem_id, ordinal, input_hash, input_size, output_hash, output_size, is_sample)
		VALUES ($1, 1, repeat('a', 64), 1, repeat('b', 64), 1, true),
		       ($1, 2, repeat('c', 64), 1, repeat('d', 64), 1, false)`, problemID); err != nil {
		t.Fatal(err)
	}

	store := NewStore(pool)
	if err := store.Claim(ctx, id, 1, "lease", 1, db.SubmissionStatusQueued); err != nil {
		t.Fatal(err)
	}
	result, err := judgeResult(&v1.ReportResultRequest{
		Verdict: "WA", CompileOutput: ptr("compiler warning"), TimeMs: ptr[int32](5), MemoryKib: ptr[int32](64),
		Tests: []*v1.JudgeTestResult{
			{Ordinal: 1, Verdict: "AC", TimeMs: 5, MemoryKib: 32, CheckerMessage: "sample matched"},
			{Ordinal: 2, Verdict: "WA", TimeMs: 0, MemoryKib: 64, CheckerMessage: "hidden diagnostic"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if saved, err := store.Finalize(ctx, id, 1, "lease", result); err != nil || !saved {
		t.Fatalf("finalize: saved %v, err %v", saved, err)
	}

	owner := auth.NewContext(ctx, auth.User{ID: ownerID, Role: "contestant"})
	other := auth.NewContext(ctx, auth.User{ID: otherID, Role: "contestant"})
	setter := auth.NewContext(ctx, auth.User{ID: otherID, Role: "setter"})
	admin := auth.NewContext(ctx, auth.User{ID: otherID, Role: "admin"})
	req := connect.NewRequest(&v1.GetSubmissionRequest{Id: id})
	for _, caller := range []context.Context{other, setter} {
		if _, err := svc.GetSubmission(caller, req); connect.CodeOf(err) != connect.CodeNotFound {
			t.Fatalf("non-owner read: %v", err)
		}
	}
	for _, who := range []struct {
		name string
		ctx  context.Context
	}{
		{"owner", owner},
		{"admin", admin},
	} {
		res, err := svc.GetSubmission(who.ctx, req)
		if err != nil {
			t.Fatalf("%s read: %v", who.name, err)
		}
		got := res.Msg
		if got.Submission.GetStatus() != "finalized" || got.Submission.GetVerdict() != "WA" ||
			got.Submission.GetTimeMs() != 5 || got.Submission.GetMemoryKib() != 64 ||
			got.GetCompileOutput() != "compiler warning" || len(got.Tests) != 2 {
			t.Fatalf("%s read: %v", who.name, got)
		}
		sample := got.Tests[0]
		if sample.GetVerdict() != "AC" || sample.GetTimeMs() != 5 ||
			sample.GetMemoryKib() != 32 || sample.GetCheckerMessage() != "sample matched" {
			t.Fatalf("sample fields: %v", sample)
		}
		checkHiddenResult(t, got.Tests[1])
	}
	_, denied := svc.GetSubmission(other, req)
	_, missing := svc.GetSubmission(setter, connect.NewRequest(&v1.GetSubmissionRequest{Id: math.MaxInt64}))
	if connect.CodeOf(missing) != connect.CodeNotFound || denied.Error() != missing.Error() {
		t.Fatalf("denied and missing should match: %v, %v", denied, missing)
	}
	if _, err := svc.GetSubmission(ctx, req); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("signed-out read: %v", err)
	}

	if _, err := pool.Exec(ctx, `UPDATE problems SET revision = revision + 1 WHERE id = $1`, problemID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE tests SET is_sample = (ordinal = 2) WHERE problem_id = $1`, problemID); err != nil {
		t.Fatal(err)
	}
	res, err := svc.GetSubmission(owner, req)
	if err != nil {
		t.Fatal(err)
	}
	checkHiddenResult(t, res.Msg.Tests[0])
	checkHiddenResult(t, res.Msg.Tests[1])
}

func checkHiddenResult(t *testing.T, result *v1.SubmissionTestResult) {
	t.Helper()
	raw, err := protojson.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if len(fields) != 2 || fields["verdict"] == nil || fields["timeMs"] == nil {
		t.Fatalf("unexpected hidden result fields: %s", raw)
	}
}

func TestListMySubmissionsPagination(t *testing.T) {
	pool, ownerID, problemID := setup(t)
	_, otherID, otherProblemID := setup(t)
	ctx := auth.NewContext(t.Context(), auth.User{ID: ownerID, Role: "admin"})
	svc := NewService(pool, nil, nil, testLanguages(t), 0, defaultTestSubmitLimits)
	q := db.New(pool)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM submissions WHERE user_id = $1 AND problem_id = $2`, ownerID, otherProblemID)
	})

	a := submit(t, q, ownerID, problemID)
	b := submit(t, q, ownerID, problemID)
	submit(t, q, ownerID, otherProblemID)
	c := submit(t, q, ownerID, problemID)
	submit(t, q, otherID, problemID)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM submissions WHERE user_id = $1 AND problem_id = $2`, otherID, problemID)
	})

	var slug string
	if err := pool.QueryRow(ctx, `SELECT slug FROM problems WHERE id = $1`, problemID).Scan(&slug); err != nil {
		t.Fatal(err)
	}
	page := func(token string, want []int64) string {
		t.Helper()
		res, err := svc.ListMySubmissions(ctx, connect.NewRequest(&v1.ListMySubmissionsRequest{
			ProblemSlug: slug, PageSize: 2, PageToken: token,
		}))
		if err != nil {
			t.Fatal(err)
		}
		var got []int64
		for _, sub := range res.Msg.Submissions {
			got = append(got, sub.Id)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("page at %q: got %v, want %v", token, got, want)
		}
		return res.Msg.NextPageToken
	}
	token := page("", []int64{c, b})
	if token == "" {
		t.Fatal("first page has no next token")
	}
	if next := page(token, []int64{a}); next != "" {
		t.Fatalf("last page has a next token: %q", next)
	}
	_, err := svc.ListMySubmissions(ctx, connect.NewRequest(&v1.ListMySubmissionsRequest{PageToken: "garbage"}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("invalid page token: %v", err)
	}
}
