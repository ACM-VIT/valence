package checker

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
)

type Result struct {
	OK      bool
	Message string
}

type Checker interface {
	Check(expected, actual io.Reader) (Result, error)
}

var ErrUnknown = errors.New("unknown output checker")

func Parse(spec string) (Checker, error) {
	switch spec {
	case "exact":
		return exact{}, nil
	case "tokens":
		return tokens{}, nil
	default:
		if epsilon, ok := strings.CutPrefix(spec, "float:"); ok {
			return parseFloatChecker(epsilon)
		}
		return nil, fmt.Errorf("%w: %q", ErrUnknown, spec)
	}
}

type exact struct{}

func (exact) Check(expected, actual io.Reader) (Result, error) {
	want := bufio.NewReader(expected)
	got := bufio.NewReader(actual)

	for position := int64(1); ; position++ {
		wantByte, wantErr := want.ReadByte()
		if wantErr != nil && wantErr != io.EOF {
			return Result{}, fmt.Errorf("read expected output: %w", wantErr)
		}
		gotByte, gotErr := got.ReadByte()
		if gotErr != nil && gotErr != io.EOF {
			return Result{}, fmt.Errorf("read contestant output: %w", gotErr)
		}
		if wantErr == io.EOF && gotErr == io.EOF {
			return Result{OK: true}, nil
		}
		if wantErr != gotErr || wantByte != gotByte {
			return Result{Message: fmt.Sprintf("output differs at byte %d", position)}, nil
		}
	}
}

type tokens struct{}

func (tokens) Check(expected, actual io.Reader) (Result, error) {
	return compareTokens(expected, actual, bytes.Equal)
}

func compareTokens(expected, actual io.Reader, equal func(expected, actual []byte) bool) (Result, error) {
	want := newTokenScanner(expected)
	got := newTokenScanner(actual)

	for position := 1; ; position++ {
		hasExpected := want.Scan()
		if err := want.Err(); err != nil {
			return Result{}, fmt.Errorf("read expected output: %w", err)
		}
		hasActual := got.Scan()
		if err := got.Err(); err != nil {
			return Result{}, fmt.Errorf("read contestant output: %w", err)
		}

		switch {
		case !hasExpected && !hasActual:
			return Result{OK: true}, nil
		case !hasExpected:
			return Result{Message: fmt.Sprintf("extra output at token %d", position)}, nil
		case !hasActual:
			return Result{Message: fmt.Sprintf("output ended before token %d", position)}, nil
		case !equal(want.Bytes(), got.Bytes()):
			return Result{Message: fmt.Sprintf("token %d differs", position)}, nil
		}
	}
}
