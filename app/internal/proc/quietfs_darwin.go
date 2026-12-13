//go:build darwin

package proc

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// lstat is os.Lstat through syscall; Sys is the *syscall.Stat_t.
func lstat(name string) (fs.FileInfo, error) {
	fi := &statInfo{name: filepath.Base(name)}
	if err := syscall.Lstat(name, &fi.st); err != nil {
		return nil, &os.PathError{Op: opLstat, Path: name, Err: err}
	}

	return fi, nil
}

type statInfo struct {
	name string
	st   syscall.Stat_t
}

func (s *statInfo) Name() string       { return s.name }
func (s *statInfo) Size() int64        { return s.st.Size }
func (s *statInfo) ModTime() time.Time { return time.Unix(s.st.Mtimespec.Unix()) }
func (s *statInfo) IsDir() bool        { return s.Mode().IsDir() }
func (s *statInfo) Sys() any           { return &s.st }

func (s *statInfo) Mode() fs.FileMode {
	mode := fs.FileMode(s.st.Mode & uint16(fs.ModePerm))

	switch s.st.Mode & syscall.S_IFMT {
	case syscall.S_IFDIR:
		mode |= fs.ModeDir
	case syscall.S_IFLNK:
		mode |= fs.ModeSymlink
	case syscall.S_IFIFO:
		mode |= fs.ModeNamedPipe
	case syscall.S_IFSOCK:
		mode |= fs.ModeSocket
	case syscall.S_IFCHR:
		mode |= fs.ModeDevice | fs.ModeCharDevice
	case syscall.S_IFBLK:
		mode |= fs.ModeDevice
	}

	return mode
}
