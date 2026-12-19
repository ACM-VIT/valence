package sandbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	isolateBinary = "/usr/local/bin/isolate"
	// Match num_boxes in the worker image's isolate.conf.
	boxCount       = 1000
	cleanupTimeout = 5 * time.Second
	// isolate takes the workspace quota in 1 KiB blocks and inodes.
	workspaceQuota     = "131072,4096"
	maxDiagnosticBytes = 4096
)

type Limits struct {
	CPUTime     time.Duration
	WallTime    time.Duration
	MemoryKiB   int
	Processes   int
	FileSizeKiB int
}

// Request describes one command. Command and Dir resolve inside the box.
// Dir is relative to /box and defaults to /box. Command is passed to execve
// directly, so use an absolute toolchain path or a path relative to Dir.
type Request struct {
	Command string
	Args    []string
	Dir     string
	Limits  Limits
	Stdin   *os.File // Optional read-only input, owned by the caller.

	// Prepare stages files before execution. Collect retrieves files after
	// execution, including on a nonzero exit, before cleanup. The roots are
	// valid only during the callback. Collected files are untrusted data.
	Prepare func(*os.Root) error
	Collect func(*os.Root) error
}

type Outcome string

const (
	Exited      Outcome = "exited"
	Signaled    Outcome = "signaled"
	TimedOut    Outcome = "timed_out"
	OutOfMemory Outcome = "out_of_memory"
	OutputLimit Outcome = "output_limit"
)

// Result describes a completed sandbox run. ExitCode is meaningful for
// Exited, and Signal is set when isolate reports a terminating signal.
type Result struct {
	Outcome   Outcome
	ExitCode  int
	Signal    int
	CPUTime   time.Duration
	WallTime  time.Duration
	MemoryKiB int64
	Stdout    []byte
	Stderr    []byte
}

// Isolate runs one command at a time in a reserved box from the worker's
// private isolate configuration. Give each concurrent worker slot its own ID.
type Isolate struct {
	bin   string
	boxID int
}

// Isolate only locks individual CLI calls. Protect the entire init/run/cleanup
// lifecycle from another caller in this worker, even across Isolate instances.
var activeBoxes [boxCount]sync.Mutex

func NewIsolate(boxID int) (*Isolate, error) {
	if boxID < 0 || boxID >= boxCount {
		return nil, fmt.Errorf("isolate box ID must be in [0, %d)", boxCount)
	}
	return &Isolate{bin: isolateBinary, boxID: boxID}, nil
}

// Run returns a result for program exits and limits. An error means the run
// was canceled, the requested operation failed, or the box could not be released.
func (s *Isolate) Run(ctx context.Context, req Request) (result Result, err error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if err := req.validate(); err != nil {
		return Result{}, err
	}
	lock := &activeBoxes[s.boxID]
	if !lock.TryLock() {
		return Result{}, fmt.Errorf("isolate box %d is already in use", s.boxID)
	}
	defer lock.Unlock()

	// A failed or interrupted init can leave a partially initialized box.
	// Reserve this ID through cleanup, even if the caller cancels the run.
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
		defer cancel()
		if _, cleanupErr := s.lifecycle(cleanupCtx, "--cleanup"); cleanupErr != nil {
			err = errors.Join(err, cleanupErr)
		}
	}()
	root, err := s.lifecycle(ctx, "--init", "--quota="+workspaceQuota)
	if err != nil {
		return Result{}, err
	}
	if !filepath.IsAbs(root) || strings.ContainsAny(root, "\r\n") {
		return Result{}, fmt.Errorf("isolate --init returned an invalid box path %q", root)
	}
	workspace := filepath.Join(root, "box")
	if err := accessWorkspace(workspace, req.Prepare); err != nil {
		return Result{}, fmt.Errorf("prepare isolate workspace: %w", err)
	}

	result, err = s.run(ctx, req)
	if err != nil {
		return Result{}, err
	}
	if err := accessWorkspace(workspace, req.Collect); err != nil {
		return Result{}, fmt.Errorf("collect isolate workspace: %w", err)
	}
	return result, nil
}

func (r Request) validate() error {
	if r.Command == "" || strings.ContainsRune(r.Command, 0) {
		return errors.New("isolate requires a valid command")
	}
	if r.Dir != "" && !filepath.IsLocal(r.Dir) {
		return errors.New("isolate working directory must be relative to /box")
	}

	l := r.Limits
	const maxTime = time.Duration(math.MaxInt32) * time.Millisecond
	if l.CPUTime < time.Millisecond || l.CPUTime > maxTime ||
		l.WallTime < time.Millisecond || l.WallTime > maxTime {
		return errors.New("isolate CPU and wall limits must fit in positive 32-bit milliseconds")
	}
	if l.MemoryKiB < 1 || l.MemoryKiB > math.MaxInt32 ||
		l.Processes < 1 || l.Processes > math.MaxInt32 {
		return errors.New("isolate memory and process limits must be positive")
	}
	// Captured streams are read into memory and use the same per-file
	// limit as files created by the program.
	if l.FileSizeKiB < 1 || l.FileSizeKiB > 64*1024 {
		return errors.New("isolate file size limit must be within 1 KiB and 64 MiB")
	}
	return nil
}

func accessWorkspace(path string, fn func(*os.Root) error) error {
	if fn == nil {
		return nil
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer root.Close()
	return fn(root)
}

func (s *Isolate) command(ctx context.Context, args ...string) *exec.Cmd {
	boxArgs := []string{"--cg", "--box-id=" + strconv.Itoa(s.boxID)}
	cmd := exec.CommandContext(ctx, s.bin, append(boxArgs, args...)...)
	// Let the isolate keeper terminate its children and restore ownership
	// before invoking --cleanup. WaitDelay bounds an unresponsive keeper.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

func (s *Isolate) lifecycle(ctx context.Context, action string, args ...string) (string, error) {
	out, err := s.command(ctx, append([]string{action}, args...)...).Output()
	if ctx.Err() != nil {
		return "", fmt.Errorf("isolate %s box %d: %w", action, s.boxID, ctx.Err())
	}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return "", fmt.Errorf("isolate %s box %d: %w: %s", action, s.boxID, err, strings.TrimSpace(string(exitErr.Stderr)))
		}
		return "", fmt.Errorf("isolate %s box %d: %w", action, s.boxID, err)
	}
	return strings.TrimSpace(string(out)), nil
}

func (s *Isolate) run(ctx context.Context, req Request) (Result, error) {
	// Keep metadata and inherited output files outside the sandbox mount.
	dir, err := os.MkdirTemp("", "valence-isolate-")
	if err != nil {
		return Result{}, err
	}
	defer os.RemoveAll(dir)
	meta := filepath.Join(dir, "meta")
	stdout, err := os.OpenFile(filepath.Join(dir, "stdout"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return Result{}, err
	}
	defer stdout.Close()
	stderr, err := os.OpenFile(filepath.Join(dir, "stderr"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return Result{}, err
	}
	defer stderr.Close()

	l := req.Limits
	cmd := s.command(ctx, "--silent", "--meta="+meta,
		"--time="+isolateSeconds(l.CPUTime), "--wall-time="+isolateSeconds(l.WallTime),
		"--cg-mem="+strconv.Itoa(l.MemoryKiB), "--processes="+strconv.Itoa(l.Processes),
		"--fsize="+strconv.Itoa(l.FileSizeKiB), "--chdir="+filepath.Join("/box", req.Dir),
		"--env=PATH=/usr/local/bin:/usr/bin:/bin",
		"--run", "--", req.Command)
	cmd.Args = append(cmd.Args, req.Args...)
	if req.Stdin != nil {
		cmd.Stdin = req.Stdin
	}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	runErr := cmd.Run()
	if ctx.Err() != nil {
		return Result{}, ctx.Err()
	}
	code := 0
	if runErr != nil {
		var exitErr *exec.ExitError
		if !errors.As(runErr, &exitErr) {
			return Result{}, fmt.Errorf("start isolate box %d: %w", s.boxID, runErr)
		}
		code = exitErr.ExitCode()
	}

	metadata, err := os.ReadFile(meta)
	if err != nil {
		return Result{}, withIsolateDiagnostic(fmt.Errorf("read isolate metadata after exit %d: %w", code, err), stderr.Name())
	}
	result, err := parseMetadata(metadata)
	if err != nil {
		return Result{}, withIsolateDiagnostic(err, stderr.Name())
	}
	success := result.Outcome == Exited && result.ExitCode == 0
	if code != 0 && code != 1 || (code == 0) != success && result.Outcome != OutOfMemory {
		return Result{}, fmt.Errorf("isolate exit %d disagrees with sandbox result %s (program exit %d)", code, result.Outcome, result.ExitCode)
	}
	result.Stdout, err = os.ReadFile(stdout.Name())
	if err != nil {
		return Result{}, fmt.Errorf("read sandbox stdout: %w", err)
	}
	result.Stderr, err = os.ReadFile(stderr.Name())
	if err != nil {
		return Result{}, fmt.Errorf("read sandbox stderr: %w", err)
	}
	return result, nil
}

func withIsolateDiagnostic(cause error, stderrPath string) error {
	stderr, err := os.Open(stderrPath)
	if err == nil {
		defer stderr.Close()
		data, _ := io.ReadAll(io.LimitReader(stderr, maxDiagnosticBytes+1))
		truncated := len(data) > maxDiagnosticBytes
		diagnostic := strings.TrimSpace(string(data[:min(len(data), maxDiagnosticBytes)]))
		if truncated {
			diagnostic += " [truncated]"
		}
		if diagnostic != "" {
			return fmt.Errorf("%w (stderr: %q)", cause, diagnostic)
		}
	}
	return cause
}

func isolateSeconds(d time.Duration) string {
	return strconv.FormatFloat(float64(d.Milliseconds())/1000, 'f', 3, 64)
}
