//go:build !linux

package main

import (
	"context"
	"errors"

	"github.com/ACM-VIT/valence/pkg/lang"
)

func runWorker(context.Context, string, *lang.Registry) error {
	return errors.New("the isolate judge worker requires Linux")
}
