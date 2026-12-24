package checker

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
)

var epsilonPattern = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)?)(?:[eE][-+]?[0-9]+)?$`)

type floatChecker struct {
	epsilon float64
}

func parseFloatChecker(value string) (Checker, error) {
	parts := epsilonPattern.FindStringSubmatch(value)
	if parts == nil {
		return nil, fmt.Errorf("%w: invalid float epsilon %q", ErrUnknown, value)
	}

	epsilon, err := strconv.ParseFloat(value, 64)
	if err != nil || (epsilon == 0 && strings.ContainsAny(parts[1], "123456789")) {
		return nil, fmt.Errorf("%w: float epsilon %q is outside the representable range", ErrUnknown, value)
	}
	return floatChecker{epsilon: epsilon}, nil
}

func (f floatChecker) Check(expected, actual io.Reader) (Result, error) {
	return compareTokens(expected, actual, f.equal)
}

func (f floatChecker) equal(expected, actual []byte) bool {
	if bytes.Equal(expected, actual) {
		return true
	}
	want, wantErr := strconv.ParseFloat(string(expected), 64)
	got, gotErr := strconv.ParseFloat(string(actual), 64)
	if wantErr != nil || gotErr != nil || math.IsNaN(want) || math.IsNaN(got) || math.IsInf(want, 0) || math.IsInf(got, 0) {
		return false
	}

	difference := math.Abs(want - got)
	if difference <= f.epsilon {
		return true
	}
	if want == 0 {
		return false
	}
	if math.IsInf(difference, 1) {
		return math.Abs(want/2-got/2)/math.Abs(want/2) <= f.epsilon
	}
	return difference/math.Abs(want) <= f.epsilon
}
