package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestParseMetadata(t *testing.T) {
	const usage = "time:0.012\ntime-wall:0.023\nmax-rss:1024\ncg-mem:2048\n"
	cases := []struct {
		name    string
		meta    string
		outcome Outcome
		code    int
		signal  int
	}{
		{name: "success", meta: "exitcode:0\n", outcome: Exited},
		{name: "nonzero", meta: "status:RE\nexitcode:7\n", outcome: Exited, code: 7},
		{name: "timeout", meta: "status:TO\n", outcome: TimedOut},
		{name: "signal", meta: "status:SG\nexitsig:15\n", outcome: Signaled, signal: 15},
		{name: "out of memory", meta: "status:SG\nexitsig:9\ncg-oom-killed:1\n", outcome: OutOfMemory, signal: 9},
		{name: "output limit", meta: fmt.Sprintf("status:SG\nexitsig:%d\n", syscall.SIGXFSZ), outcome: OutputLimit, signal: int(syscall.SIGXFSZ)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseMetadata([]byte(usage + tc.meta))
			if err != nil {
				t.Fatal(err)
			}
			if got.Outcome != tc.outcome || got.ExitCode != tc.code || got.Signal != tc.signal ||
				got.MemoryKiB != 2048 || got.CPUTime != 12*time.Millisecond || got.WallTime != 23*time.Millisecond {
				t.Fatalf("unexpected result: %+v", got)
			}
		})
	}

	for _, input := range []string{
		"",
		"exitcode:0\n",
		usage + "status:??\n",
		usage + "status:RE\nexitcode:0\n",
		usage + "status:SG\nexitsig:-1\n",
		usage + "status:XX\nmessage:failed to start\n",
	} {
		if _, err := parseMetadata([]byte(input)); err == nil {
			t.Errorf("parsed invalid metadata %q", input)
		}
	}
}

func testRequest(command string, args ...string) Request {
	return Request{
		Command: command, Args: args,
		Limits: Limits{
			CPUTime: time.Second, WallTime: 3 * time.Second,
			MemoryKiB: 64 * 1024, Processes: 1, FileSizeKiB: 1,
		},
	}
}

func TestRunLifecycle(t *testing.T) {
	box, state := fakeIsolate(t)
	req := testRequest("exit")
	req.Prepare = func(root *os.Root) error {
		return root.WriteFile("source", []byte("staged"), 0o600)
	}
	req.Collect = func(root *os.Root) error {
		content, err := root.ReadFile("source")
		if err == nil && string(content) != "staged" {
			t.Errorf("collected %q", content)
		}
		return err
	}
	got, err := box.Run(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if got.Outcome != Exited || got.ExitCode != 7 || string(got.Stdout) != "output\n" || string(got.Stderr) != "diagnostic\n" {
		t.Fatalf("unexpected result: %+v", got)
	}
	assertBoxRemoved(t, filepath.Join(state, "allocated"))

	if _, err := box.Run(t.Context(), testRequest("failure")); err == nil || !strings.Contains(err.Error(), "setup failed") {
		t.Fatalf("expected isolate setup error, got %v", err)
	}
	assertBoxRemoved(t, filepath.Join(state, "allocated"))

	diagnostic := testRequest("missing-metadata")
	diagnostic.Limits.FileSizeKiB = 8
	_, err = box.Run(t.Context(), diagnostic)
	if !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), "could not open metadata") ||
		!strings.Contains(err.Error(), "[truncated]") || strings.Contains(err.Error(), "beyond the limit") {
		t.Fatalf("expected a bounded isolate diagnostic with the underlying metadata error, got %v", err)
	}
	assertBoxRemoved(t, filepath.Join(state, "allocated"))

	prepareErr := errors.New("cannot stage source")
	req.Prepare = func(*os.Root) error { return prepareErr }
	if _, err := box.Run(t.Context(), req); !errors.Is(err, prepareErr) {
		t.Fatalf("expected staging error, got %v", err)
	}
	assertBoxRemoved(t, filepath.Join(state, "allocated"))

	if _, err := box.Run(t.Context(), testRequest("cleanup-failure")); err == nil || !strings.Contains(err.Error(), "--cleanup") {
		t.Fatalf("expected cleanup error, got %v", err)
	}
}

func TestRunCancellation(t *testing.T) {
	box, state := fakeIsolate(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := box.Run(ctx, testRequest("wait"))
		done <- err
	}()
	for {
		if _, err := os.Stat(filepath.Join(state, "running")); err == nil {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("box stopped before cancellation: %v", err)
		case <-ctx.Done():
			t.Fatal("box did not start")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if _, err := box.Run(ctx, testRequest("exit")); err == nil || !strings.Contains(err.Error(), "already in use") {
		t.Errorf("expected a busy box error, got %v", err)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context cancellation, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(state, "interrupted")); err != nil {
		t.Fatalf("isolate did not receive graceful cancellation: %v", err)
	}
	assertBoxRemoved(t, filepath.Join(state, "allocated"))
}

func assertBoxRemoved(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("box %s still exists or could not be checked: %v", path, err)
	}
}

func fakeIsolate(t *testing.T) (*Isolate, string) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "isolate")
	script := `#!/bin/sh
set -eu
state=${0%/*}
for arg do
    case "$arg" in
        --meta=*) meta=${arg#--meta=} ;;
        --init)
            test "$2" = "--quota=131072,4096"
            mkdir -p "$state/allocated/box"
            printf '%s\n' "$state/allocated"
            exit 0 ;;
        --cleanup)
            if [ -f "$state/cleanup-failure" ]; then
                exit 2
            fi
            rm -r "$state/allocated"
            exit 0 ;;
        --)
            break ;;
    esac
    shift
done
mode=$2
case "$mode" in
    wait)
        trap 'touch "$state/interrupted"; exit 1' TERM
        touch "$state/running"
        while :; do sleep 0.02; done ;;
    failure)
        printf 'status:XX\nmessage:setup failed\n' > "$meta"
        exit 2 ;;
    missing-metadata)
        printf 'could not open metadata: %04200d beyond the limit\n' 0 >&2
        exit 2 ;;
    cleanup-failure)
        touch "$state/cleanup-failure" ;;
esac
printf 'time:0.001\ntime-wall:0.003\ncg-mem:2048\nstatus:RE\nexitcode:7\n' > "$meta"
printf 'output\n'
printf 'diagnostic\n' >&2
exit 1
`
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return &Isolate{bin: bin, boxID: 17}, dir
}

func TestIsolateWorkerImage(t *testing.T) {
	if os.Getenv("VALENCE_TEST_ISOLATE") != "1" {
		t.Skip("requires the Valence judge worker image")
	}
	const boxID = 17
	const boxDir = "/var/local/lib/isolate/17"
	box, err := NewIsolate(boxID)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("workspace and exit", func(t *testing.T) {
		req := testRequest("/bin/sh", "-c", `printf '%s\n' "$1"; printf 'diagnostic\n' >&2; printf artifact > build; exit 7`, "sh", "hello world")
		req.Dir = "work"
		req.Prepare = func(root *os.Root) error { return root.Mkdir("work", 0o700) }
		req.Collect = func(root *os.Root) error {
			b, err := root.ReadFile("work/build")
			if err == nil && string(b) != "artifact" {
				t.Errorf("collected %q", b)
			}
			return err
		}
		got, err := box.Run(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		if got.Outcome != Exited || got.ExitCode != 7 || got.MemoryKiB <= 0 ||
			string(got.Stdout) != "hello world\n" || string(got.Stderr) != "diagnostic\n" {
			t.Fatalf("unexpected sandbox result: %+v", got)
		}
		assertBoxRemoved(t, boxDir)
	})

	t.Run("wall timeout", func(t *testing.T) {
		req := testRequest("/bin/sleep", "5")
		req.Limits.WallTime = 100 * time.Millisecond
		got, err := box.Run(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		if got.Outcome != TimedOut || got.WallTime < req.Limits.WallTime {
			t.Fatalf("expected measured timeout, got %+v", got)
		}
		assertBoxRemoved(t, boxDir)
	})

	t.Run("CPU timeout", func(t *testing.T) {
		req := testRequest("/usr/bin/python3", "-c", "sum(range(100_000_000))")
		req.Limits.CPUTime = 100 * time.Millisecond
		got, err := box.Run(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		if got.Outcome != TimedOut || got.CPUTime < req.Limits.CPUTime || got.WallTime >= req.Limits.WallTime {
			t.Fatalf("expected measured CPU timeout, got %+v", got)
		}
		assertBoxRemoved(t, boxDir)
	})

	t.Run("memory limit", func(t *testing.T) {
		req := testRequest("/usr/bin/python3", "-c", "data = bytearray(80 * 1024 * 1024)")
		req.Limits.MemoryKiB = 32 * 1024
		got, err := box.Run(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		if got.Outcome != OutOfMemory || got.MemoryKiB < int64(req.Limits.MemoryKiB)/2 {
			t.Fatalf("expected measured out-of-memory outcome, got %+v", got)
		}
		assertBoxRemoved(t, boxDir)
	})

	t.Run("cancellation", func(t *testing.T) {
		req := testRequest("/bin/sleep", "5")
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		defer cancel()
		if _, err := box.Run(ctx, req); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected deadline error, got %v", err)
		}
		assertBoxRemoved(t, boxDir)
	})

	t.Run("setup failure", func(t *testing.T) {
		req := testRequest("/bin/true")
		req.Dir = "missing"
		if _, err := box.Run(t.Context(), req); err == nil || !strings.Contains(err.Error(), "isolate internal error") {
			t.Fatalf("expected isolate setup error, got %v", err)
		}
		assertBoxRemoved(t, boxDir)
	})

	t.Run("output limit", func(t *testing.T) {
		got, err := box.Run(t.Context(), testRequest("/usr/bin/head", "-c", "8192", "/dev/zero"))
		if err != nil {
			t.Fatal(err)
		}
		if got.Outcome != OutputLimit || len(got.Stdout) != 1024 {
			t.Fatalf("expected 1 KiB output limit, got %s and %d bytes", got.Outcome, len(got.Stdout))
		}
		assertBoxRemoved(t, boxDir)
	})

	t.Run("nonzero exit at exact output limit", func(t *testing.T) {
		req := testRequest("/usr/bin/python3", "-c", "print('x' * 1023); raise SystemExit(1)")
		got, err := box.Run(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		if got.Outcome != Exited || got.ExitCode != 1 || len(got.Stdout) != 1024 {
			t.Fatalf("expected exit 1 with 1 KiB output, got %s, exit %d, and %d bytes", got.Outcome, got.ExitCode, len(got.Stdout))
		}
		assertBoxRemoved(t, boxDir)
	})
}
