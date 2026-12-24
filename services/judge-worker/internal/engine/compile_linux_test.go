package engine

import (
	"bytes"
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/ACM-VIT/valence/pkg/judge"
	"github.com/ACM-VIT/valence/pkg/lang"
	"github.com/ACM-VIT/valence/services/judge-worker/internal/sandbox"
)

type compileTestRunner func(context.Context, sandbox.Request) (sandbox.Result, error)

func (f compileTestRunner) Run(ctx context.Context, request sandbox.Request) (sandbox.Result, error) {
	return f(ctx, request)
}

func compileTestLanguage(t *testing.T, id string) lang.Language {
	t.Helper()
	registry, err := lang.Default()
	if err != nil {
		t.Fatal(err)
	}
	language, ok := registry.Get(id)
	if !ok {
		t.Fatalf("missing language %q", id)
	}
	return language
}

func compileTestWorkspace(t *testing.T, run func(*os.Root, sandbox.Request) (sandbox.Result, error)) Runner {
	t.Helper()
	return compileTestRunner(func(_ context.Context, req sandbox.Request) (sandbox.Result, error) {
		root, err := os.OpenRoot(t.TempDir())
		if err != nil {
			return sandbox.Result{}, err
		}
		defer root.Close()
		if err := req.Prepare(root); err != nil {
			return sandbox.Result{}, err
		}
		result, err := run(root, req)
		if err != nil {
			return sandbox.Result{}, err
		}
		return result, req.Collect(root)
	})
}

func TestCompileStagesExecutableForRun(t *testing.T) {
	language := compileTestLanguage(t, "cpp17")
	source := []byte("int main() {}")
	executable := []byte("sandbox executable")
	runner := compileTestWorkspace(t, func(root *os.Root, req sandbox.Request) (sandbox.Result, error) {
		if req.Command != language.Compile[0] || !slices.Equal(req.Args, language.Compile[1:]) {
			t.Fatalf("unexpected compile command: %s %v", req.Command, req.Args)
		}
		limits := language.CompileLimits
		want := sandbox.Limits{
			CPUTime: time.Duration(limits.CPUTimeMS) * time.Millisecond, WallTime: time.Duration(limits.WallTimeMS) * time.Millisecond,
			MemoryKiB: limits.MemoryKiB, Processes: limits.Processes, FileSizeKiB: limits.FileSizeKiB,
		}
		if req.Limits != want {
			t.Fatalf("compile limits = %+v, want %+v", req.Limits, want)
		}
		staged, err := root.ReadFile(language.Source)
		if err != nil || !bytes.Equal(staged, source) {
			t.Fatalf("staged compiler source = %q, %v", staged, err)
		}
		return sandbox.Result{Outcome: sandbox.Exited}, root.WriteFile(language.Artifact, executable, 0o755)
	})
	got, err := Compile(t.Context(), runner, language, source)
	if err != nil || got.Verdict != "" || got.CompileOutput != "" {
		t.Fatalf("Compile() = %+v, %v", got, err)
	}
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := got.Program.Prepare(root); err != nil {
		t.Fatal(err)
	}
	staged, err := root.ReadFile(language.Artifact)
	if err != nil || !bytes.Equal(staged, executable) {
		t.Fatalf("staged executable = %q, %v", staged, err)
	}
	info, err := root.Stat(language.Artifact)
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("staged executable mode = %v, %v", info, err)
	}
}

func TestCompileErrorHasBoundedValidDiagnostics(t *testing.T) {
	language := compileTestLanguage(t, "cpp17")
	runner := compileTestWorkspace(t, func(*os.Root, sandbox.Request) (sandbox.Result, error) {
		return sandbox.Result{
			Outcome:  sandbox.Exited,
			ExitCode: 1,
			Stderr:   append([]byte("compiler error:\x00\xff"), bytes.Repeat([]byte("é"), maxCompileOutput)...),
			Stdout:   []byte("other diagnostics"),
		}, nil
	})
	got, err := Compile(t.Context(), runner, language, nil)
	if err != nil || got.Verdict != judge.CompilationError {
		t.Fatalf("Compile() verdict = %q, %v", got.Verdict, err)
	}
	if !strings.Contains(got.CompileOutput, "compiler error:") || len(got.CompileOutput) > maxCompileOutput ||
		!utf8.ValidString(got.CompileOutput) || strings.ContainsRune(got.CompileOutput, 0) {
		t.Fatalf("unexpected compile diagnostic format or size (%d bytes)", len(got.CompileOutput))
	}
}

func TestCompileSkipsInterpretedLanguage(t *testing.T) {
	language := compileTestLanguage(t, "python3")
	source := []byte("print(42)")
	runner := compileTestRunner(func(context.Context, sandbox.Request) (sandbox.Result, error) {
		t.Fatal("interpreted program started a compiler")
		return sandbox.Result{}, nil
	})
	got, err := Compile(t.Context(), runner, language, source)
	if err != nil || got.Verdict != "" {
		t.Fatalf("Compile() = %+v, %v", got, err)
	}
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := got.Program.Prepare(root); err != nil {
		t.Fatal(err)
	}
	staged, err := root.ReadFile(language.Source)
	if err != nil || !bytes.Equal(staged, source) {
		t.Fatalf("staged interpreter source = %q, %v", staged, err)
	}
}

func TestCompileInfrastructureError(t *testing.T) {
	language := compileTestLanguage(t, "cpp17")
	wantErr := errors.New("sandbox unavailable")
	runner := compileTestRunner(func(context.Context, sandbox.Request) (sandbox.Result, error) {
		return sandbox.Result{}, wantErr
	})
	got, err := Compile(t.Context(), runner, language, nil)
	if !errors.Is(err, wantErr) || got.Verdict != "" {
		t.Fatalf("Compile() = %+v, %v", got, err)
	}
}

func TestCompileRejectsInvalidArtifact(t *testing.T) {
	language := compileTestLanguage(t, "cpp17")
	language.CompileLimits.FileSizeKiB = 1
	for _, tc := range []struct {
		name  string
		stage func(*os.Root) error
	}{
		{"missing", func(*os.Root) error { return nil }},
		{"directory", func(root *os.Root) error { return root.Mkdir(language.Artifact, 0o700) }},
		{"not executable", func(root *os.Root) error { return root.WriteFile(language.Artifact, []byte("data"), 0o600) }},
		{"oversized", func(root *os.Root) error { return root.WriteFile(language.Artifact, make([]byte, 1025), 0o700) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := compileTestWorkspace(t, func(root *os.Root, _ sandbox.Request) (sandbox.Result, error) {
				return sandbox.Result{Outcome: sandbox.Exited}, tc.stage(root)
			})
			got, err := Compile(t.Context(), runner, language, nil)
			if err == nil || got.Verdict != "" {
				t.Fatalf("Compile() = %+v, %v", got, err)
			}
		})
	}
}

func TestCompileInIsolate(t *testing.T) {
	if os.Getenv("VALENCE_TEST_ISOLATE") != "1" {
		t.Skip("requires the Valence judge worker image")
	}
	box, err := sandbox.NewIsolate(18)
	if err != nil {
		t.Fatal(err)
	}
	language := compileTestLanguage(t, "cpp17")
	build, err := Compile(t.Context(), box, language, []byte("#include <cstdio>\nint main() { std::puts(\"42\"); }"))
	if err != nil || build.Verdict != "" {
		t.Fatalf("Compile() verdict = %q, output = %q, error = %v", build.Verdict, build.CompileOutput, err)
	}
	result, err := box.Run(t.Context(), sandbox.Request{
		Command: language.Run[0],
		Args:    language.Run[1:],
		Limits: sandbox.Limits{
			CPUTime: time.Second, WallTime: 3 * time.Second, MemoryKiB: 64 * 1024,
			Processes: language.RunProcesses, FileSizeKiB: language.RunFileSizeKiB,
		},
		Prepare: build.Program.Prepare,
	})
	if err != nil || result.Outcome != sandbox.Exited || result.ExitCode != 0 || string(result.Stdout) != "42\n" {
		t.Fatalf("run compiled artifact: %+v, %v", result, err)
	}
	build, err = Compile(t.Context(), box, language, []byte("int main( {"))
	if err != nil || build.Verdict != judge.CompilationError || !strings.Contains(build.CompileOutput, "error:") {
		t.Fatalf("Compile() verdict = %q, output = %q, error = %v", build.Verdict, build.CompileOutput, err)
	}
}
