package proc

import (
	"os"
	"syscall"
)

// UnlockClose releases f's flock for every copy of its descriptor, one a concurrent fork still holds too, and closes it.
func UnlockClose(f *os.File) {
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	_ = f.Close()
}
