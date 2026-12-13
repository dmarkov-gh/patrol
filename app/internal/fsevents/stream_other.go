//go:build !darwin || !cgo

package fsevents

import (
	"context"
	"errors"
)

var errUnsupported = errors.New("FSEvents needs macOS and cgo")

// Watch fails: FSEvents needs macOS and cgo.
func Watch(context.Context, string, func(path string, flags uint32)) error { return errUnsupported }
