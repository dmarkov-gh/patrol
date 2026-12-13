package preview

import (
	"cmp"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"patrol/internal/journal"
	"patrol/internal/proc"
)

// PreviewEnded starts the line a served preview prints on why it ended.
const PreviewEnded = "preview: ended: "

// DumpUnfit is in the error a preview binary exits with on a dump it cannot read.
const DumpUnfit = "does not fit this build"

// ErrDumpUnfit is a dump preview whose binary cannot read the dump.
var ErrDumpUnfit = errors.New("the worktree's build cannot read the running patrol's dump")

// mainHolder names main's page as a lock's holder.
const mainHolder = "main"

// EndedPreview is a preview that ended without being stopped or replaced: Name is lane, dump or main.
type EndedPreview struct{ Name, Log, Reason string }

func besideLog(work string) string { return filepath.Join(stewardRun(work), "preview-beside.log") }

// EndedPreviews returns each of the lane's preview, its dump preview, its base page (as main's) and main's page that
// ended on its own, once.
func (s *Host) EndedPreviews(lane string) []EndedPreview {
	work := s.paths.Work

	var ended []EndedPreview

	for _, p := range []struct{ name, lock, log string }{
		{"lane", laneLock(work, lane), laneLog(work, lane)},
		{"dump", dumpLock(work, lane), dumpLog(work, lane)},
		{mainHolder, besideLock(work), besideLog(work)},
		{mainHolder, baseLock(work, lane), baseLog(work, lane)},
	} {
		if takeHolder(p.lock) {
			ended = append(ended, EndedPreview{Name: p.name, Log: p.log, Reason: endReason(p.log)})
		}
	}

	return ended
}

// ForgetEndedPreviews drops what EndedPreviews would return of the lane's preview and dump preview.
func (s *Host) ForgetEndedPreviews(lane string) {
	takeHolder(laneLock(s.paths.Work, lane))
	takeHolder(dumpLock(s.paths.Work, lane))
}

// takeHolder clears the holder line of the lock at path when no process holds it, and says whether there was one.
func takeHolder(path string) bool {
	// A fork while the lock is taken would inherit the fd and keep it until its exec.
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()

	f, err := os.OpenFile(path, os.O_RDWR, newFileMode)
	if err != nil {
		return false
	}

	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		_ = f.Close()

		return false
	}
	defer proc.UnlockClose(f)

	_, pid := readHolder(path)

	return pid > 0 && f.Truncate(0) == nil
}

const (
	tailLines     = 10
	tailBytes     = 2000
	tailLineBytes = 500
)

// exitTail is the end of the log at logPath as detail lines, each after a newline, led by a panic line the end left out.
func exitTail(logPath string) string {
	var lines []string

	for line := range strings.SplitSeq(readFile(logPath), "\n") {
		if line = strings.TrimRight(line, " \t\r"); line != "" {
			lines = append(lines, line)
		}
	}

	out, from := lastDetails(lines, tailLines, tailBytes)

	i := slices.IndexFunc(lines, isPanic)
	if i < 0 || i >= from {
		return out
	}

	head := detail(lines[i][:min(len(lines[i]), tailLineBytes)])
	out, _ = lastDetails(lines, tailLines-1, tailBytes-len(head))

	return head + out
}

// lastDetails renders the last lines that fit n lines and size bytes, a long one cut to its end, and returns the index of
// the first it kept.
func lastDetails(lines []string, n, size int) (out string, from int) {
	for from = len(lines); from > 0 && len(lines)-from < n; from-- {
		line := lines[from-1]

		next := detail(line[max(0, len(line)-tailLineBytes):])
		if len(next)+len(out) > size {
			break
		}

		out = next + out
	}

	return out, from
}

func detail(line string) string { return "\n" + journal.DetailPrefix + strings.ToValidUTF8(line, "") }

func isPanic(line string) bool {
	line = strings.TrimSpace(line)

	return strings.HasPrefix(line, "panic:") || strings.HasPrefix(line, "fatal error:")
}

// endReason is why the preview logging to path ended, as far as its log says.
func endReason(path string) string {
	var said, own, last string

	for line := range strings.SplitSeq(readFile(path), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		if isPanic(line) {
			return line
		}

		if why, ok := strings.CutPrefix(line, PreviewEnded); ok {
			said = why
		}

		if why, ok := strings.CutPrefix(line, "patrol: "); ok {
			own = why
		} else if isServed(line) {
			own = ""
		}

		last = line
	}

	unnamed := "the log names no reason (killed?)"
	if last != "" && !isServed(last) {
		unnamed += "; its last line: " + last
	}

	return cmp.Or(said, own, unnamed)
}

// isServed reports whether line is the URL a preview prints once it serves.
func isServed(line string) bool {
	return strings.HasPrefix(line, "http://") && !strings.Contains(line, " ")
}
