// Package logs sends slog, and the standard log through it, to stderr or, in the loop, to patrol.log as JSON lines.
package logs

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Config struct {
	Level slog.Level `yaml:"level" doc:"log level: debug, info, warn or error"`
}

// fileMax is the size at which patrol.log rolls; fileKeep predecessors (patrol.log.1 to .N) are kept.
const (
	fileMax  = 2 << 20
	fileKeep = 4
)

// Logger holds the process's log level and, as an io.Writer, its stderr: os.Stderr, or, once ToFile ran, each line
// as a warn record of patrol.log.
type Logger struct {
	level  slog.LevelVar
	toFile atomic.Pointer[slog.Handler]
	mu     sync.Mutex
}

// Write writes os.Stderr on a nil Logger or before ToFile.
func (l *Logger) Write(p []byte) (int, error) {
	var h *slog.Handler
	if l != nil {
		h = l.toFile.Load()
	}

	if h == nil {
		return os.Stderr.Write(p) //nolint:wrapcheck // os.Stderr's own result
	}

	ctx := context.Background()
	if !(*h).Enabled(ctx, slog.LevelWarn) {
		return len(p), nil
	}

	for line := range strings.SplitSeq(strings.TrimRight(string(p), "\r\n"), "\n") {
		if line == "" {
			continue
		}

		_ = (*h).Handle(ctx, slog.NewRecord(time.Now(), slog.LevelWarn, line, 0))
	}

	return len(p), nil
}

// Set sets the log level; until ToFile it also logs JSON to os.Stderr.
func (l *Logger) Set(c *Config) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.level.Set(c.Level)

	if l.toFile.Load() == nil {
		slog.SetDefault(slog.New(NewHandler(os.Stderr, &l.level)))
	}
}

// ToFile points slog's default at the JSON file path; nothing then reaches os.Stderr through l or slog.
func (l *Logger) ToFile(path string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	h := NewHandler(NewFile(path), &l.level)
	l.toFile.Store(&h)
	slog.SetDefault(slog.New(h))
}

// NewHandler returns a JSON handler of w; only warn and error records carry source.
func NewHandler(w io.Writer, lv slog.Leveler) slog.Handler {
	return splitHandler{
		plain: slog.NewJSONHandler(w, &slog.HandlerOptions{Level: lv}),
		src:   slog.NewJSONHandler(w, &slog.HandlerOptions{Level: lv, AddSource: true}),
	}
}

type splitHandler struct{ plain, src slog.Handler }

func (h splitHandler) Enabled(ctx context.Context, l slog.Level) bool { return h.plain.Enabled(ctx, l) }

func (h splitHandler) Handle(ctx context.Context, r slog.Record) error { //nolint:gocritic // slog.Handler's signature
	if r.Level >= slog.LevelWarn && r.PC != 0 {
		return h.src.Handle(ctx, r) //nolint:wrapcheck // the JSON handler's own result
	}

	return h.plain.Handle(ctx, r) //nolint:wrapcheck // the JSON handler's own result
}

func (h splitHandler) WithAttrs(a []slog.Attr) slog.Handler {
	return splitHandler{plain: h.plain.WithAttrs(a), src: h.src.WithAttrs(a)}
}

func (h splitHandler) WithGroup(name string) slog.Handler {
	return splitHandler{plain: h.plain.WithGroup(name), src: h.src.WithGroup(name)}
}

type file struct {
	mu   sync.Mutex
	path string
	max  int64
}

// NewFile returns a writer that appends to path with mode 0600 and rolls it at 2 MB, keeping four predecessors.
func NewFile(path string) io.Writer { return &file{path: path, max: fileMax} }

func (f *file) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if info, err := os.Stat(f.path); err == nil && info.Size() > f.max {
		for i := fileKeep; i > 1; i-- {
			_ = os.Rename(fmt.Sprintf("%s.%d", f.path, i-1), fmt.Sprintf("%s.%d", f.path, i))
		}

		_ = os.Rename(f.path, f.path+".1")
	}

	w, err := os.OpenFile(f.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return len(p), nil
	}

	defer w.Close()

	_, _ = w.Write(p)

	return len(p), nil
}
