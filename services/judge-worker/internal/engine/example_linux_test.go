package engine

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/ACM-VIT/valence/pkg/blob"
	"github.com/ACM-VIT/valence/pkg/judge"
	"github.com/ACM-VIT/valence/pkg/lang"
	"github.com/ACM-VIT/valence/services/judge-worker/internal/sandbox"
)

func TestC17APlusBInIsolate(t *testing.T) {
	if os.Getenv("VALENCE_TEST_ISOLATE") != "1" {
		t.Skip("requires the worker image with problems/examples/aplusb mounted at /aplusb")
	}
	runner, err := sandbox.NewIsolate(20)
	if err != nil {
		t.Fatal(err)
	}
	languages, err := lang.Default()
	if err != nil {
		t.Fatal(err)
	}
	data, err := blob.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	put := func(path string) blob.Key {
		t.Helper()
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		key, _, err := data.Put(t.Context(), f)
		if err != nil {
			t.Fatal(err)
		}
		return key
	}

	source, err := os.ReadFile("/aplusb/solutions/ac-main.c")
	if err != nil {
		t.Fatal(err)
	}
	job := judge.Job{
		Language: "c17", Source: source, Checker: "tokens",
		TimeLimit: time.Second, MemoryLimitKiB: 256 * 1024,
	}
	const testCount = 5
	for n := 1; n <= testCount; n++ {
		base := fmt.Sprintf("/aplusb/tests/%02d", n)
		job.Tests = append(job.Tests, judge.Test{Ordinal: n, Input: put(base + ".in"), Output: put(base + ".out")})
	}

	result, err := New(runner, languages, data).Judge(t.Context(), job, nil)
	if err != nil || result.Verdict != judge.Accepted || len(result.Tests) != testCount {
		t.Fatalf("Judge(ac-main.c) = %+v, %v", result, err)
	}
	for i, test := range result.Tests {
		if test.Ordinal != i+1 || test.Verdict != judge.Accepted {
			t.Fatalf("test %d = %+v, want AC", i+1, test)
		}
	}
}
