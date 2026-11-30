package judge

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestFake(t *testing.T) {
	f := Fake{
		Updates: []Progress{{Stage: Compiling}, {Stage: Running, Test: 1}},
		Result:  Result{Verdict: WrongAnswer, Tests: []TestResult{{Ordinal: 1, Verdict: WrongAnswer}}},
	}
	var updates []Progress
	result, err := f.Judge(t.Context(), Job{}, func(p Progress) { updates = append(updates, p) })
	if err != nil || result.Verdict != WrongAnswer || result.Provider != "fake" || !slices.Equal(updates, f.Updates) {
		t.Fatalf("result = %+v, updates = %+v, err = %v", result, updates, err)
	}
	result.Tests[0].Verdict = Accepted
	if f.Result.Tests[0].Verdict != WrongAnswer {
		t.Fatal("caller mutated the configured result")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if _, err := f.Judge(ctx, Job{}, func(Progress) { cancel() }); !errors.Is(err, context.Canceled) {
		t.Fatalf("Judge error = %v", err)
	}
}
