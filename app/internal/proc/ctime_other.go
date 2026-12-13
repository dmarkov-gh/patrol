//go:build !darwin

package proc

import "os"

// fileStamp is unread off darwin, which leaves every config check to git.
func fileStamp(os.FileInfo) (string, bool) { return "", false }
