package proc

import (
	"fmt"
	"os"
	"syscall"
)

// fileStamp is the file's inode and ctime, which a write moves and no user can set back.
func fileStamp(fi os.FileInfo) (string, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return "", false
	}

	return fmt.Sprintf("%d:%d", st.Ino, st.Ctimespec.Nano()), true
}
