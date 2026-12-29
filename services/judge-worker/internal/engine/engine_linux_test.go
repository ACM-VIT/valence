package engine

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ACM-VIT/valence/pkg/blob"
	"github.com/ACM-VIT/valence/pkg/judge"
	"github.com/ACM-VIT/valence/pkg/lang"
	"github.com/ACM-VIT/valence/services/judge-worker/internal/sandbox"
	"github.com/ACM-VIT/valence/services/judge-worker/internal/testcache"
)

type sandboxRunFunc func(context.Context, sandbox.Request) (sandbox.Result, error)

func (f sandboxRunFunc) Run(ctx context.Context, req sandbox.Request) (sandbox.Result, error) {
	return f(ctx, req)
}

type judgeFixtureBlobs struct {
	content map[blob.Key]string
	reads   []blob.Key
}

func (b *judgeFixtureBlobs) Get(_ context.Context, key blob.Key) (io.ReadCloser, error) {
	b.reads = append(b.reads, key)
	value, ok := b.content[key]
	if !ok {
		return nil, blob.ErrNotFound
	}
	return io.NopCloser(strings.NewReader(value)), nil
}

func judgeFixture(t *testing.T) (*lang.Registry, *judgeFixtureBlobs, judge.Job) {
	t.Helper()
	languages, err := lang.Default()
	if err != nil {
		t.Fatal(err)
	}
	data := &judgeFixtureBlobs{content: map[blob.Key]string{
		"in1": "1 2\n", "out1": "3\n",
		"in2": "-4 1\n", "out2": "-3\n",
		"in3": "8 2\n", "out3": "10\n",
	}}
	return languages, data, judge.Job{
		Language:       "python3",
		Source:         []byte("print(sum(map(int, input().split())))\n"),
		TimeLimit:      time.Second,
		MemoryLimitKiB: 64 * 1024,
		Checker:        "tokens",
		Tests: []judge.Test{
			{Ordinal: 3, Input: "in3", Output: "out3"},
			{Ordinal: 1, Input: "in1", Output: "out1"},
			{Ordinal: 2, Input: "in2", Output: "out2"},
		},
	}
}

func TestJudgeRunsInOrderAndStopsAtFirstFailure(t *testing.T) {
	for _, tc := range []struct {
		name    string
		outputs []string
		verdict judge.Verdict
	}{
		{"all accepted", []string{"3", " -3\n", "10\n"}, judge.Accepted},
		{"wrong answer on second test", []string{"3", "99"}, judge.WrongAnswer},
	} {
		t.Run(tc.name, func(t *testing.T) {
			languages, data, job := judgeFixture(t)
			wantInputs := []string{"1 2\n", "-4 1\n", "8 2\n"}
			language, _ := languages.Get(job.Language)
			var openedInputs []*os.File
			runner := sandboxRunFunc(func(_ context.Context, req sandbox.Request) (sandbox.Result, error) {
				index := len(openedInputs)
				if index >= len(tc.outputs) {
					t.Fatal("unexpected sandbox invocation after failed test")
				}
				openedInputs = append(openedInputs, req.Stdin)
				if req.Command != language.Run[0] || !slices.Equal(req.Args, language.Run[1:]) {
					t.Fatalf("wrong interpreter command: %s %v", req.Command, req.Args)
				}
				wantLimits := sandbox.Limits{
					CPUTime: job.TimeLimit, WallTime: job.TimeLimit, MemoryKiB: int(job.MemoryLimitKiB),
					Processes: language.RunProcesses, FileSizeKiB: language.RunFileSizeKiB,
				}
				if req.Limits != wantLimits {
					t.Fatalf("sandbox limits = %+v, want %+v", req.Limits, wantLimits)
				}
				root, err := os.OpenRoot(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				defer root.Close()
				if err := req.Prepare(root); err != nil {
					t.Fatal(err)
				}
				staged, err := root.ReadFile(language.Source)
				if err != nil || string(staged) != string(job.Source) {
					t.Fatalf("staged source = %q, %v", staged, err)
				}
				input, err := io.ReadAll(req.Stdin)
				if err != nil || string(input) != wantInputs[index] {
					t.Fatalf("input = %q, %v, want %q", input, err, wantInputs[index])
				}
				if _, err := req.Stdin.WriteAt([]byte("x"), 0); err == nil {
					t.Fatal("sandbox input was writable")
				}
				return sandbox.Result{
					Outcome: sandbox.Exited, Stdout: []byte(tc.outputs[index]),
					CPUTime: time.Millisecond, WallTime: time.Duration(index+2) * time.Millisecond,
					MemoryKiB: int64(300 - index*100),
				}, nil
			})
			var progress []judge.Progress
			result, err := New(runner, languages, data).Judge(t.Context(), job, func(p judge.Progress) {
				progress = append(progress, p)
			})
			if err != nil {
				t.Fatal(err)
			}
			want := judge.Result{
				Verdict: tc.verdict, MaxTime: time.Duration(len(tc.outputs)+1) * time.Millisecond,
				MaxMemoryKiB: 300, Provider: "local-isolate",
			}
			wantProgress := []judge.Progress{{Stage: judge.Compiling}}
			for i := range tc.outputs {
				want.Tests = append(want.Tests, judge.TestResult{
					Ordinal: i + 1, Verdict: judge.Accepted, Time: time.Duration(i+2) * time.Millisecond,
					MemoryKiB: int64(300 - i*100),
				})
				wantProgress = append(wantProgress, judge.Progress{Stage: judge.Running, Test: i + 1},
					judge.Progress{Stage: judge.Checking, Test: i + 1})
			}
			want.Tests[len(want.Tests)-1].Verdict = tc.verdict
			if tc.verdict == judge.WrongAnswer {
				want.Tests[len(want.Tests)-1].CheckerMessage = "token 1 differs"
			}
			if !reflect.DeepEqual(result, want) {
				t.Fatalf("Judge() = %+v, want %+v", result, want)
			}
			if !slices.Equal(progress, wantProgress) ||
				!slices.Equal(data.reads, []blob.Key{"in1", "out1", "in2", "out2", "in3", "out3"}[:2*len(tc.outputs)]) {
				t.Fatalf("unexpected progress %v or blob reads %v", progress, data.reads)
			}
			if job.Tests[0].Ordinal != 3 {
				t.Fatal("Judge() reordered caller's tests")
			}
			for _, input := range openedInputs {
				if _, err := input.Stat(); !errors.Is(err, os.ErrClosed) {
					t.Fatalf("input descriptor still open: %v", err)
				}
				if _, err := os.Stat(input.Name()); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("temporary input still linked: %v", err)
				}
			}
		})
	}
}

func TestJudgeReusesVerifiedTestFilesAcrossSubmissions(t *testing.T) {
	languages, data, job := judgeFixture(t)
	add := func(content string) blob.Key {
		key := blob.Key(fmt.Sprintf("%x", sha256.Sum256([]byte(content))))
		data.content[key] = content
		return key
	}
	input, output := add("1 2\n"), add("3\n")
	job.Tests = []judge.Test{{Ordinal: 1, Input: input, Output: output}}
	cache, err := testcache.New(data, 64)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()

	var first os.FileInfo
	runner := sandboxRunFunc(func(_ context.Context, req sandbox.Request) (sandbox.Result, error) {
		info, err := req.Stdin.Stat()
		if err != nil {
			t.Fatal(err)
		}
		if first != nil && !os.SameFile(first, info) {
			t.Fatal("cache hit copied input to a new file")
		}
		first = info
		b, err := io.ReadAll(req.Stdin)
		if err != nil || string(b) != "1 2\n" {
			t.Fatalf("sandbox input = %q, %v", b, err)
		}
		return sandbox.Result{Outcome: sandbox.Exited, Stdout: []byte("3\n")}, nil
	})

	e := New(runner, languages, cache)
	for range 2 {
		job.SubmissionID++
		result, err := e.Judge(t.Context(), job, nil)
		if err != nil || result.Verdict != judge.Accepted {
			t.Fatalf("Judge() = %+v, %v", result, err)
		}
	}
	if !slices.Equal(data.reads, []blob.Key{input, output}) {
		t.Fatalf("expected one fetch per test file, got %v", data.reads)
	}
}

func TestJudgeMapsFailedSandboxRunsWithoutCheckingOutput(t *testing.T) {
	for _, tc := range []struct {
		name    string
		outcome sandbox.Outcome
		code    int
		verdict judge.Verdict
	}{
		{"nonzero exit", sandbox.Exited, 1, judge.RuntimeError},
		{"signal", sandbox.Signaled, 0, judge.RuntimeError},
		{"time limit", sandbox.TimedOut, 0, judge.TimeLimitExceeded},
		{"memory limit", sandbox.OutOfMemory, 0, judge.MemoryLimitExceeded},
		{"output limit", sandbox.OutputLimit, 0, judge.OutputLimitExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			languages, data, job := judgeFixture(t)
			runner := sandboxRunFunc(func(_ context.Context, _ sandbox.Request) (sandbox.Result, error) {
				return sandbox.Result{Outcome: tc.outcome, ExitCode: tc.code, WallTime: time.Millisecond, MemoryKiB: 42}, nil
			})
			var progress []judge.Progress
			result, err := New(runner, languages, data).Judge(t.Context(), job, func(p judge.Progress) {
				progress = append(progress, p)
			})
			want := judge.TestResult{Ordinal: 1, Verdict: tc.verdict, Time: time.Millisecond, MemoryKiB: 42}
			if err != nil || result.Verdict != tc.verdict || !slices.Equal(result.Tests, []judge.TestResult{want}) {
				t.Fatalf("Judge() = %+v, %v", result, err)
			}
			if !slices.Equal(data.reads, []blob.Key{"in1"}) ||
				!slices.Equal(progress, []judge.Progress{{Stage: judge.Compiling}, {Stage: judge.Running, Test: 1}}) {
				t.Fatalf("unexpected progress %v or blob reads %v", progress, data.reads)
			}
		})
	}
}

func TestJudgeSeparatesInfrastructureFailures(t *testing.T) {
	sandboxErr := errors.New("sandbox unavailable")
	for _, tc := range []struct {
		name          string
		runError      error
		missingOutput bool
		wantError     error
	}{
		{"sandbox failed", sandboxErr, false, sandboxErr},
		{"missing expected output", nil, true, blob.ErrNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			languages, data, job := judgeFixture(t)
			if tc.missingOutput {
				delete(data.content, "out1")
			}
			var input *os.File
			runner := sandboxRunFunc(func(_ context.Context, req sandbox.Request) (sandbox.Result, error) {
				input = req.Stdin
				return sandbox.Result{Outcome: sandbox.Exited}, tc.runError
			})
			result, err := New(runner, languages, data).Judge(t.Context(), job, nil)
			if !errors.Is(err, tc.wantError) || !strings.Contains(err.Error(), "test 1") ||
				result.Verdict != "" || len(result.Tests) != 0 {
				t.Fatalf("Judge() returned contestant result or lost error: %+v, %v", result, err)
			}
			if _, err := input.Stat(); !errors.Is(err, os.ErrClosed) {
				t.Fatalf("input descriptor still open: %v", err)
			}
		})
	}
}

func TestJudgeReturnsCompilationErrorBeforeRunningTests(t *testing.T) {
	languages, data, job := judgeFixture(t)
	job.Language = "cpp17"
	runner := sandboxRunFunc(func(_ context.Context, req sandbox.Request) (sandbox.Result, error) {
		if req.Command != "/usr/bin/g++" {
			t.Fatal("sandbox tried to run a test after compile failure")
		}
		return sandbox.Result{Outcome: sandbox.Exited, ExitCode: 1, Stderr: []byte("invalid C++")}, nil
	})
	result, err := New(runner, languages, data).Judge(t.Context(), job, nil)
	if err != nil || result.Verdict != judge.CompilationError || !strings.Contains(result.CompileOutput, "invalid C++") ||
		len(result.Tests) != 0 || len(data.reads) != 0 {
		t.Fatalf("Judge() = %+v, %v, blob reads %v", result, err, data.reads)
	}
}

func TestJudgeInIsolate(t *testing.T) {
	if os.Getenv("VALENCE_TEST_ISOLATE") != "1" {
		t.Skip("requires the Valence judge worker image")
	}
	runner, err := sandbox.NewIsolate(19)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		language  string
		source    string
		verdict   judge.Verdict
		testCount int
	}{
		{"C++ accepted", "cpp17", "#include <iostream>\nint main() { int a, b; std::cin >> a >> b; std::cout << a+b << '\\n'; }", judge.Accepted, 3},
		{"Python wrong answer", "python3", "print(3)\n", judge.WrongAnswer, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			languages, data, job := judgeFixture(t)
			job.Language, job.Source = tc.language, []byte(tc.source)
			result, err := New(runner, languages, data).Judge(t.Context(), job, nil)
			if err != nil || result.Verdict != tc.verdict || len(result.Tests) != tc.testCount ||
				result.Tests[tc.testCount-1].Ordinal != tc.testCount || result.MaxMemoryKiB <= 0 {
				t.Fatalf("Judge() = %+v, %v", result, err)
			}
			if tc.verdict == judge.WrongAnswer && result.Tests[tc.testCount-1].CheckerMessage != "token 1 differs" {
				t.Fatalf("missing checker message: %+v", result.Tests[tc.testCount-1])
			}
		})
	}

	t.Run("Python output limit", func(t *testing.T) {
		languages, data, job := judgeFixture(t)
		job.Source = []byte("print('x' * 1024)\n")
		limited := sandboxRunFunc(func(ctx context.Context, req sandbox.Request) (sandbox.Result, error) {
			req.Limits.FileSizeKiB = 1
			return runner.Run(ctx, req)
		})
		result, err := New(limited, languages, data).Judge(t.Context(), job, nil)
		if err != nil || result.Verdict != judge.OutputLimitExceeded || len(result.Tests) != 1 ||
			result.Tests[0].Ordinal != 1 || result.Tests[0].Verdict != judge.OutputLimitExceeded {
			t.Fatalf("Judge() = %+v, %v; want an output limit on test 1", result, err)
		}
	})
}
