package proc

// The git checks below run before every git call and read only git dirs, never files of the module: through os, each
// read lands in a test binary's testlog, which go test reads back whole, line by line, to key its cache.

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const (
	maxLinks  = 255
	execBits  = 0o111
	parentDir = ".."
	opLstat   = "lstat"
)

var errLinkLoop = errors.New("too many links")

// realPath is filepath.EvalSymlinks of an absolute path, through syscall.
func realPath(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return filepath.EvalSymlinks(path) //nolint:wrapcheck // the caller wraps
	}

	dest, links := "/", 0

	for rest := path; rest != ""; {
		var name string

		name, rest, _ = strings.Cut(strings.TrimLeft(rest, "/"), "/")

		switch name {
		case "", ".":
			continue
		case parentDir:
			dest = filepath.Dir(dest)

			continue
		}

		next := filepath.Join(dest, name)

		var st syscall.Stat_t
		if err := syscall.Lstat(next, &st); err != nil {
			return "", &os.PathError{Op: opLstat, Path: next, Err: err}
		}

		switch st.Mode & syscall.S_IFMT {
		case syscall.S_IFLNK:
			links++
			if links > maxLinks {
				return "", &os.PathError{Op: "readlink", Path: next, Err: errLinkLoop}
			}

			link, err := os.Readlink(next)
			if err != nil {
				return "", err //nolint:wrapcheck // a *PathError already
			}

			if filepath.IsAbs(link) {
				dest = "/"
			}

			rest = link + "/" + rest
		case syscall.S_IFDIR:
			dest = next
		default:
			if strings.Trim(rest, "/") != "" {
				return "", &os.PathError{Op: opLstat, Path: next, Err: syscall.ENOTDIR}
			}

			dest = next
		}
	}

	return dest, nil
}

// readFile is os.ReadFile through syscall.
func readFile(name string) ([]byte, error) {
	fd, err := syscall.Open(name, syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: name, Err: err}
	}

	f := os.NewFile(uintptr(fd), name)
	defer f.Close()

	data, err := io.ReadAll(f)
	if err != nil {
		return nil, err //nolint:wrapcheck // a *PathError already
	}

	return data, nil
}

// lookPath is exec.LookPath of a bare name through syscall; name itself when PATH holds no absolute match, which leaves
// the lookup and its error to exec.
func lookPath(name string) string {
	if strings.Contains(name, "/") {
		return name
	}

	path, _ := syscall.Getenv("PATH")

	for _, dir := range filepath.SplitList(path) {
		if !filepath.IsAbs(dir) {
			return name
		}

		p := filepath.Join(dir, name)

		var st syscall.Stat_t
		if syscall.Stat(p, &st) == nil && st.Mode&syscall.S_IFMT == syscall.S_IFREG && st.Mode&execBits != 0 {
			return p
		}
	}

	return name
}
