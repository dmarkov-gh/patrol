//go:build !darwin

package proc

import (
	"io/fs"
	"os"
)

func lstat(name string) (fs.FileInfo, error) { return os.Lstat(name) } //nolint:wrapcheck // as os.Lstat
