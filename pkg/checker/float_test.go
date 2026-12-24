package checker

import (
	"errors"
	"strings"
	"testing"
)

func TestFloatChecker(t *testing.T) {
	cases := []struct {
		name     string
		epsilon  string
		expected string
		actual   string
		ok       bool
	}{
		{name: "absolute tolerance at zero", epsilon: "1e-6", expected: "0", actual: "0.0000005", ok: true},
		{name: "outside absolute tolerance at zero", epsilon: "1e-6", expected: "0", actual: "0.000002"},
		{name: "absolute tolerance boundary", epsilon: "0.125", expected: "0", actual: "0.125", ok: true},
		{name: "relative tolerance boundary", epsilon: "1E-2", expected: "-1000", actual: "-1010", ok: true},
		{name: "outside relative tolerance", epsilon: "1e-2", expected: "1000", actual: "1010.1"},
		{name: "relative tolerance uses expected", epsilon: "0.1", expected: "100", actual: "111"},
		{name: "circle area rounded", epsilon: "1e-6", expected: "3.141592653589793", actual: "3.141593", ok: true},
		{name: "text and numeric tokens", epsilon: "1e-6", expected: "area 3.14159265", actual: "\tarea\n3.141593\t", ok: true},
		{name: "text mismatch", epsilon: "1e-6", expected: "area 3.14159265", actual: "radius 3.141593"},
		{name: "extra token", epsilon: "1e-6", expected: "3.14159265", actual: "3.141593 extra"},
		{name: "zero tolerance still compares numbers", epsilon: "0", expected: "1e0", actual: "1.0", ok: true},
		{name: "zero tolerance rejects difference", epsilon: "0", expected: "1.0", actual: "1.0000000000000002"},
		{name: "nonfinite tokens match as text", epsilon: "1e-6", expected: "NaN +Inf -Inf", actual: "NaN +Inf -Inf", ok: true},
		{name: "nonfinite tokens require matching text", epsilon: "1e-6", expected: "Inf", actual: "+Inf"},
		{name: "finite values and infinity differ", epsilon: "1e308", expected: "1", actual: "Inf"},
		{name: "difference overflows outside tolerance", epsilon: "1.9", expected: "1e308", actual: "-1e308"},
		{name: "difference overflows within tolerance", epsilon: "2e+0", expected: "1e308", actual: "-1e308", ok: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			checker, err := Parse("float:" + tc.epsilon)
			if err != nil {
				t.Fatal(err)
			}
			result, err := checker.Check(strings.NewReader(tc.expected), strings.NewReader(tc.actual))
			if err != nil {
				t.Fatal(err)
			}
			if result.OK != tc.ok || (result.Message == "") != tc.ok {
				t.Errorf("Check() = %+v, want OK = %v", result, tc.ok)
			}
		})
	}
}

func TestParseInvalidFloatEpsilon(t *testing.T) {
	for _, epsilon := range []string{"", "NaN", "Inf", "+1", "-1e-6", ".001", "1.", "1_0", "0x1p0", "1e-", "1e999", "1e-999", "1\n"} {
		spec := "float:" + epsilon
		if _, err := Parse(spec); !errors.Is(err, ErrUnknown) {
			t.Errorf("Parse(%q) error = %v, want %v", spec, err, ErrUnknown)
		}
	}
}
