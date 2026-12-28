package checker

import (
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/ACM-VIT/valence/pkg/judge"
)

func TestCheck(t *testing.T) {
	longToken := strings.Repeat("a", 128<<10)
	cases := []struct {
		name     string
		spec     string
		expected string
		actual   string
		message  string
	}{
		{name: "exact match", spec: "exact", expected: "42\n", actual: "42\n"},
		{name: "exact empty", spec: "exact"},
		{name: "exact bytes", spec: "exact", expected: "\x00\xff", actual: "\x00\xff"},
		{name: "exact mismatch", spec: "exact", expected: "42\n", actual: "43\n", message: "output differs at byte 2"},
		{name: "exact added trailing newline", spec: "exact", expected: "42\n", actual: "42\n\n", message: "output differs at byte 4"},
		{name: "exact missing trailing newline", spec: "exact", expected: "42\n", actual: "42", message: "output differs at byte 3"},
		{name: "exact different line endings", spec: "exact", expected: "42\n", actual: "42\r\n", message: "output differs at byte 3"},
		{name: "tokens match", spec: "tokens", expected: "42 alpha\n", actual: "42 alpha\n"},
		{name: "tokens ignore ASCII whitespace", spec: "tokens", expected: "42\nalpha beta", actual: " \t42\r\nalpha\v\fbeta\n "},
		{name: "tokens preserve non-ASCII bytes", spec: "tokens", expected: "alpha beta", actual: "alpha\u00a0beta", message: "token 1 differs"},
		{name: "tokens ignore whitespace-only output", spec: "tokens", actual: " \t\n"},
		{name: "tokens mismatch", spec: "tokens", expected: "42 43", actual: "42 44", message: "token 2 differs"},
		{name: "tokens compare values as text", spec: "tokens", expected: "42", actual: "42.0", message: "token 1 differs"},
		{name: "tokens reordered", spec: "tokens", expected: "42 43", actual: "43 42", message: "token 1 differs"},
		{name: "tokens missing", spec: "tokens", expected: "42 43", actual: "42", message: "output ended before token 2"},
		{name: "tokens extra", spec: "tokens", expected: "42", actual: "42 43", message: "extra output at token 2"},
		{name: "tokens accept large tokens", spec: "tokens", expected: longToken + "\nend", actual: " " + longToken + "\tend"},
		{name: "tokens reject large token mismatch", spec: "tokens", expected: longToken + "a", actual: longToken + "b", message: "token 1 differs"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			checker, err := Parse(tc.spec)
			if err != nil {
				t.Fatal(err)
			}
			result, err := checker.Check(strings.NewReader(tc.expected), strings.NewReader(tc.actual))
			if err != nil {
				t.Fatal(err)
			}
			if result.OK != (tc.message == "") || result.Message != tc.message {
				t.Errorf("Check() = %+v, want message %q", result, tc.message)
			}
		})
	}
}

func TestTokenAtOutputCap(t *testing.T) {
	token := strings.Repeat("a", judge.MaxOutputBytes)
	scanner := newTokenScanner(strings.NewReader(token))
	if !scanner.Scan() || len(scanner.Bytes()) != judge.MaxOutputBytes {
		t.Fatalf("read %d bytes, error %v", len(scanner.Bytes()), scanner.Err())
	}
	if scanner.Scan() || scanner.Err() != nil {
		t.Fatalf("expected EOF after a token at the output cap, error %v", scanner.Err())
	}
}

func TestReadErrors(t *testing.T) {
	failure := errors.New("read failed")
	for _, spec := range []string{"exact", "tokens"} {
		t.Run(spec, func(t *testing.T) {
			checker, err := Parse(spec)
			if err != nil {
				t.Fatal(err)
			}
			errorReader := func() io.Reader {
				return io.MultiReader(strings.NewReader("42\n"), iotest.ErrReader(failure))
			}
			if _, err := checker.Check(errorReader(), strings.NewReader("42\n")); !errors.Is(err, failure) {
				t.Errorf("expected output read error = %v, want %v", err, failure)
			}
			if _, err := checker.Check(strings.NewReader("42\n"), errorReader()); !errors.Is(err, failure) {
				t.Errorf("contestant output read error = %v, want %v", err, failure)
			}
		})
	}
}

func TestParseUnknown(t *testing.T) {
	for _, spec := range []string{"", "custom", "EXACT"} {
		if _, err := Parse(spec); !errors.Is(err, ErrUnknown) {
			t.Errorf("Parse(%q) error = %v, want %v", spec, err, ErrUnknown)
		}
	}
}
