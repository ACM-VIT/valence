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
	want := tokenizer{reader: bufio.NewReader(expected)}
	got := tokenizer{reader: bufio.NewReader(actual)}

	for position := 1; ; position++ {
		wantToken, wantErr := want.next()
		if wantErr != nil && wantErr != io.EOF {
			return Result{}, fmt.Errorf("read expected output: %w", wantErr)
		}
		gotToken, gotErr := got.next()
		if gotErr != nil && gotErr != io.EOF {
			return Result{}, fmt.Errorf("read contestant output: %w", gotErr)
		}

		switch {
		case wantErr == io.EOF && gotErr == io.EOF:
			return Result{OK: true}, nil
		case wantErr == io.EOF:
			return Result{Message: fmt.Sprintf("extra output at token %d", position)}, nil
		case gotErr == io.EOF:
			return Result{Message: fmt.Sprintf("output ended before token %d", position)}, nil
		case !equal(wantToken, gotToken):
			return Result{Message: fmt.Sprintf("token %d differs", position)}, nil
		}
	}
}

type tokenizer struct {
	reader *bufio.Reader
	token  []byte
}

func (t *tokenizer) next() ([]byte, error) {
	t.token = t.token[:0]
	for {
		b, err := t.reader.ReadByte()
		if err != nil {
			if err == io.EOF && len(t.token) != 0 {
				return t.token, nil
			}
			return nil, err
		}
		switch b {
		case ' ', '\t', '\n', '\r', '\v', '\f':
			if len(t.token) != 0 {
				return t.token, nil
			}
		default:
			t.token = append(t.token, b)
		}
	}
}
