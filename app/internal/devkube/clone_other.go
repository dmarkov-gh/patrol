//go:build !darwin

package devkube

import "errors"

var errNoClone = errors.New("copy-on-write clone needs APFS (darwin)")

func clone(_, _ string) error { return errNoClone }
