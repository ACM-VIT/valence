package engine

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/ACM-VIT/valence/pkg/judge"
	"github.com/ACM-VIT/valence/pkg/lang"
	"github.com/ACM-VIT/valence/services/judge-worker/internal/sandbox"
)

const maxCompileOutput = 64 << 10

type Runner interface {
	Run(context.Context, sandbox.Request) (sandbox.Result, error)
}

type Program struct {
	name string
	data []byte
	mode os.FileMode
}

func (p Program) Prepare(root *os.Root) error {
	return root.WriteFile(p.name, p.data, p.mode)
}

type CompileResult struct {
	Program       Program
	Verdict       judge.Verdict
	CompileOutput string
}

func Compile(ctx context.Context, runner Runner, language lang.Language, source []byte) (CompileResult, error) {
	if err := ctx.Err(); err != nil {
		return CompileResult{}, err
	}
	program := Program{name: language.Source, data: source, mode: 0o600}
	if len(language.Compile) == 0 {
		return CompileResult{Program: program}, nil
	}

	limits := language.CompileLimits
	var artifact []byte
	var artifactErr error
	result, err := runner.Run(ctx, sandbox.Request{
		Command: language.Compile[0],
		Args:    language.Compile[1:],
		Limits: sandbox.Limits{
			CPUTime:     time.Duration(limits.CPUTimeMS) * time.Millisecond,
			WallTime:    time.Duration(limits.WallTimeMS) * time.Millisecond,
			MemoryKiB:   limits.MemoryKiB,
			Processes:   limits.Processes,
			FileSizeKiB: limits.FileSizeKiB,
		},
		Prepare: program.Prepare,
		Collect: func(root *os.Root) error {
			artifact, artifactErr = readArtifact(root, language.Artifact, int64(limits.FileSizeKiB)<<10)
			return nil
		},
	})
	if err != nil {
		return CompileResult{}, fmt.Errorf("run %s compiler: %w", language.ID, err)
	}
	switch result.Outcome {
	case sandbox.Exited:
		if result.ExitCode == 0 {
			if artifactErr != nil {
				return CompileResult{}, fmt.Errorf("collect %s compiler artifact: %w", language.ID, artifactErr)
			}
			if len(artifact) == 0 {
				return CompileResult{}, fmt.Errorf("%s compiler returned no artifact", language.ID)
			}
			return CompileResult{Program: Program{name: language.Artifact, data: artifact, mode: 0o700}}, nil
		}
	case sandbox.Signaled, sandbox.TimedOut, sandbox.OutOfMemory, sandbox.OutputLimit:
	default:
		return CompileResult{}, fmt.Errorf("unexpected %s compiler outcome %q", language.ID, result.Outcome)
	}
	return CompileResult{Verdict: judge.CompilationError, CompileOutput: compileOutput(result)}, nil
}

func readArtifact(root *os.Root, name string, limit int64) ([]byte, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o100 == 0 {
		return nil, fmt.Errorf("artifact %q must be a regular executable file", name)
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("artifact %q exceeds %d bytes", name, limit)
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("artifact %q exceeds %d bytes", name, limit)
	}
	return data, nil
}

func compileOutput(result sandbox.Result) string {
	var message string
	switch result.Outcome {
	case sandbox.TimedOut:
		message = "Compilation timed out.\n"
	case sandbox.OutOfMemory:
		message = "Compilation ran out of memory.\n"
	case sandbox.OutputLimit:
		message = "Compilation exceeded the file size limit.\n"
	case sandbox.Signaled:
		message = fmt.Sprintf("Compiler terminated by signal %d.\n", result.Signal)
	case sandbox.Exited:
		message = fmt.Sprintf("Compiler exited with status %d.\n", result.ExitCode)
	}
	output := append([]byte(message), result.Stderr[:min(len(result.Stderr), maxCompileOutput-len(message))]...)
	if len(result.Stderr) > 0 && len(result.Stdout) > 0 && len(output) < maxCompileOutput && output[len(output)-1] != '\n' {
		output = append(output, '\n')
	}
	output = append(output, result.Stdout[:min(len(result.Stdout), maxCompileOutput-len(output))]...)
	diagnostic := strings.ToValidUTF8(strings.ReplaceAll(string(output), "\x00", ""), "\uFFFD")
	if len(diagnostic) > maxCompileOutput {
		end := maxCompileOutput
		for !utf8.RuneStart(diagnostic[end]) {
			end--
		}
		diagnostic = diagnostic[:end]
	}
	return diagnostic
}
