//go:build !darwin || !cgo

package machine

import (
	"context"
	"errors"
)

var errUnsupported = errors.New("the SMC needs macOS and cgo")

func readCPUTemps(context.Context) ([]float64, error) { return nil, errUnsupported }
