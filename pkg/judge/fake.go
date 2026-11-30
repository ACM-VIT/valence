package judge

import (
	"context"
	"slices"
)

// Fake returns a predetermined judging result for tests. Its zero value
// returns Accepted. It never executes the supplied job.
type Fake struct {
	Caps     Caps
	Updates  []Progress
	Result   Result
	JudgeErr error
}

var _ Provider = Fake{}

func (Fake) Name() string { return "fake" }

func (f Fake) Capabilities() Caps {
	caps := f.Caps
	caps.Languages = slices.Clone(caps.Languages)
	return caps
}

func (Fake) Health(ctx context.Context) error { return ctx.Err() }

func (f Fake) Judge(ctx context.Context, _ Job, report func(Progress)) (Result, error) {
	if report != nil {
		for _, update := range f.Updates {
			if err := ctx.Err(); err != nil {
				return Result{}, err
			}
			report(update)
		}
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if f.JudgeErr != nil {
		return Result{}, f.JudgeErr
	}
	result := f.Result
	if result.Verdict == "" {
		result.Verdict = Accepted
	}
	if result.Provider == "" {
		result.Provider = f.Name()
	}
	result.Tests = slices.Clone(result.Tests)
	return result, nil
}
