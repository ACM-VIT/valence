package sandbox

import (
	"fmt"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func parseMetadata(data []byte) (Result, error) {
	fields := make(map[string]string)
	for _, line := range strings.Split(string(data), "\n") {
		if key, value, ok := strings.Cut(line, ":"); ok {
			if _, exists := fields[key]; exists {
				return Result{}, fmt.Errorf("isolate metadata repeats %q", key)
			}
			fields[key] = value
		}
	}
	status := fields["status"]
	if status == "XX" {
		return Result{}, fmt.Errorf("isolate internal error: %s", fields["message"])
	}

	var result Result
	switch status {
	case "", "RE":
		code, err := strconv.Atoi(fields["exitcode"])
		if err != nil || code < 0 || code > 255 || (code == 0) != (status == "") {
			return Result{}, fmt.Errorf("invalid isolate exitcode %q for status %q", fields["exitcode"], status)
		}
		result.Outcome = Exited
		result.ExitCode = code
	case "SG":
		signal, err := strconv.Atoi(fields["exitsig"])
		if err != nil || signal < 1 {
			return Result{}, fmt.Errorf("invalid isolate exitsig %q", fields["exitsig"])
		}
		result.Outcome = Signaled
		result.Signal = signal
		if signal == int(syscall.SIGXFSZ) {
			result.Outcome = OutputLimit
		}
	case "TO":
		result.Outcome = TimedOut
	default:
		return Result{}, fmt.Errorf("unknown isolate status %q", status)
	}
	if fields["cg-oom-killed"] == "1" {
		result.Outcome = OutOfMemory
	}

	var err error
	result.CPUTime, err = metadataDuration(fields, "time")
	if err != nil {
		return Result{}, err
	}
	result.WallTime, err = metadataDuration(fields, "time-wall")
	if err != nil {
		return Result{}, err
	}
	memory, ok := fields["cg-mem"]
	if !ok {
		memory = fields["max-rss"]
	}
	result.MemoryKiB, err = strconv.ParseInt(memory, 10, 64)
	if err != nil || result.MemoryKiB < 0 {
		return Result{}, fmt.Errorf("invalid isolate memory usage %q", memory)
	}
	return result, nil
}

func metadataDuration(fields map[string]string, key string) (time.Duration, error) {
	value := fields[key]
	duration, err := time.ParseDuration(value + "s")
	if err != nil || duration < 0 {
		return 0, fmt.Errorf("invalid isolate %s %q", key, value)
	}
	return duration, nil
}
