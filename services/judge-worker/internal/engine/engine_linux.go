package engine

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"time"

	"github.com/ACM-VIT/valence/pkg/blob"
	"github.com/ACM-VIT/valence/pkg/checker"
	"github.com/ACM-VIT/valence/pkg/judge"
	"github.com/ACM-VIT/valence/pkg/lang"
	"github.com/ACM-VIT/valence/services/judge-worker/internal/sandbox"
)

const maxTestInputBytes = 64 << 20

type blobReader interface {
	Get(context.Context, blob.Key) (io.ReadCloser, error)
}

type Engine struct {
	runner    Runner
	languages *lang.Registry
	data      blobReader
}

func New(runner Runner, languages *lang.Registry, data blobReader) *Engine {
	return &Engine{runner: runner, languages: languages, data: data}
}

func (e *Engine) Judge(ctx context.Context, job judge.Job, report func(judge.Progress)) (judge.Result, error) {
	if err := ctx.Err(); err != nil {
		return judge.Result{}, err
	}
	language, ok := e.languages.Get(job.Language)
	if !ok {
		return judge.Result{}, fmt.Errorf("unknown language %q", job.Language)
	}
	match, err := checker.Parse(job.Checker)
	if err != nil {
		return judge.Result{}, err
	}
	if len(job.Tests) == 0 {
		return judge.Result{}, errors.New("judge job has no tests")
	}
	if job.TimeLimit < time.Millisecond || job.TimeLimit > time.Duration(math.MaxInt32)*time.Millisecond ||
		job.MemoryLimitKiB < 1 || job.MemoryLimitKiB > math.MaxInt32 {
		return judge.Result{}, errors.New("invalid judge time or memory limit")
	}

	tests := slices.Clone(job.Tests)
	slices.SortFunc(tests, func(a, b judge.Test) int { return cmp.Compare(a.Ordinal, b.Ordinal) })
	previous := 0
	for _, test := range tests {
		if test.Ordinal <= previous {
			return judge.Result{}, fmt.Errorf("invalid or duplicate test ordinal %d", test.Ordinal)
		}
		previous = test.Ordinal
	}
	if report == nil {
		report = func(judge.Progress) {}
	}

	report(judge.Progress{Stage: judge.Compiling})
	build, err := Compile(ctx, e.runner, language, job.Source)
	if err != nil {
		return judge.Result{}, err
	}
	result := judge.Result{Verdict: judge.Accepted, Provider: "local-isolate"}
	if build.Verdict == judge.CompilationError {
		result.Verdict = build.Verdict
		result.CompileOutput = build.CompileOutput
		return result, nil
	}

	command := sandbox.Request{
		Command: language.Run[0],
		Args:    language.Run[1:],
		Limits: sandbox.Limits{
			CPUTime:     job.TimeLimit,
			WallTime:    job.TimeLimit,
			MemoryKiB:   int(job.MemoryLimitKiB),
			Processes:   language.RunProcesses,
			FileSizeKiB: language.RunFileSizeKiB,
		},
		Prepare: build.Program.Prepare,
	}
	for _, test := range tests {
		testResult, err := e.runTest(ctx, test, command, match, report)
		if err != nil {
			return judge.Result{}, fmt.Errorf("test %d: %w", test.Ordinal, err)
		}
		result.Tests = append(result.Tests, testResult)
		result.MaxTime = max(result.MaxTime, testResult.Time)
		result.MaxMemoryKiB = max(result.MaxMemoryKiB, testResult.MemoryKiB)
		if testResult.Verdict != judge.Accepted {
			result.Verdict = testResult.Verdict
			break
		}
	}
	return result, nil
}

func (e *Engine) runTest(ctx context.Context, test judge.Test, command sandbox.Request, match checker.Checker, report func(judge.Progress)) (judge.TestResult, error) {
	if err := ctx.Err(); err != nil {
		return judge.TestResult{}, err
	}
	report(judge.Progress{Stage: judge.Running, Test: test.Ordinal})
	input, err := e.openInput(ctx, test.Input)
	if err != nil {
		return judge.TestResult{}, fmt.Errorf("load input: %w", err)
	}
	defer input.Close()
	command.Stdin = input
	run, err := e.runner.Run(ctx, command)
	if err != nil {
		return judge.TestResult{}, fmt.Errorf("run sandbox: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return judge.TestResult{}, err
	}

	result := judge.TestResult{Ordinal: test.Ordinal, Time: run.WallTime, MemoryKiB: run.MemoryKiB}
	switch run.Outcome {
	case sandbox.Exited:
		if run.ExitCode != 0 {
			result.Verdict = judge.RuntimeError
			break
		}
		report(judge.Progress{Stage: judge.Checking, Test: test.Ordinal})
		expected, err := e.data.Get(ctx, test.Output)
		if err != nil {
			return judge.TestResult{}, fmt.Errorf("load expected output: %w", err)
		}
		defer expected.Close()
		checked, err := match.Check(cancelReader{ctx, expected}, bytes.NewReader(run.Stdout))
		if err != nil {
			return judge.TestResult{}, fmt.Errorf("check output: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return judge.TestResult{}, err
		}
		result.Verdict = judge.Accepted
		if !checked.OK {
			result.Verdict = judge.WrongAnswer
			result.CheckerMessage = checked.Message
		}
	case sandbox.Signaled:
		result.Verdict = judge.RuntimeError
	case sandbox.TimedOut:
		result.Verdict = judge.TimeLimitExceeded
	case sandbox.OutOfMemory:
		result.Verdict = judge.MemoryLimitExceeded
	case sandbox.OutputLimit:
		result.Verdict = judge.OutputLimitExceeded
	default:
		return judge.TestResult{}, fmt.Errorf("unknown sandbox outcome %q", run.Outcome)
	}
	return result, nil
}

func (e *Engine) openInput(ctx context.Context, key blob.Key) (_ *os.File, err error) {
	// A test cache already supplies a private, read-only, size-limited file.
	if files, ok := e.data.(interface {
		OpenTestFile(context.Context, blob.Key) (*os.File, error)
	}); ok {
		return files.OpenTestFile(ctx, key)
	}
	source, err := e.data.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	defer source.Close()

	input, err := os.CreateTemp("", "valence-test-input-")
	if err != nil {
		return nil, err
	}
	path := input.Name()
	defer func() {
		if err != nil {
			os.Remove(path)
		}
	}()
	n, copyErr := io.Copy(input, io.LimitReader(cancelReader{ctx, source}, maxTestInputBytes+1))
	if err := errors.Join(copyErr, input.Close()); err != nil {
		return nil, err
	}
	if n > maxTestInputBytes {
		return nil, fmt.Errorf("test input exceeds %d bytes", maxTestInputBytes)
	}
	reader, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if err := os.Remove(path); err != nil {
		reader.Close()
		return nil, err
	}
	return reader, nil
}

type cancelReader struct {
	ctx context.Context
	io.Reader
}

func (r cancelReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}
