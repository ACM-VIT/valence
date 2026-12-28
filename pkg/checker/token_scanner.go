package checker

import (
	"bufio"
	"bytes"
	"io"

	"github.com/ACM-VIT/valence/pkg/judge"
)

func newTokenScanner(reader io.Reader) *bufio.Scanner {
	scanner := bufio.NewScanner(reader)
	scanner.Split(splitASCIITokens)
	scanner.Buffer(nil, judge.MaxOutputBytes+1)
	return scanner
}

func splitASCIITokens(data []byte, atEOF bool) (int, []byte, error) {
	const whitespace = " \t\n\r\v\f"
	word := bytes.TrimLeft(data, whitespace)
	leading := len(data) - len(word)
	if len(word) == 0 {
		return leading, nil, nil
	}
	if end := bytes.IndexAny(word, whitespace); end >= 0 {
		return leading + end + 1, word[:end], nil
	}
	if atEOF {
		return len(data), word, nil
	}
	return leading, nil, nil
}
