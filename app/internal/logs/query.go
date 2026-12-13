package logs

import (
	"bufio"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Query selects lines of patrol.log; an empty field matches every line, Limit 0 keeps them all.
type Query struct {
	Level slog.Level // this level and up
	Since time.Time
	Item  string
	Task  string
	Key   string
	Step  string
	Grep  string // a substring of msg
	Limit int    // the newest N
}

// Entry is one JSON line of patrol.log.
type Entry struct {
	Time  time.Time
	Level slog.Level
	Msg   string
	Attrs map[string]any // every field but time, level and msg
	Raw   string
}

// Text prints the entry as `time level msg key=value…`, attrs by name.
func (e Entry) Text() string {
	var b strings.Builder

	b.WriteString(e.Time.Format(time.RFC3339))
	b.WriteByte(' ')
	b.WriteString(e.Level.String())
	b.WriteByte(' ')
	b.WriteString(e.Msg)

	keys := make([]string, 0, len(e.Attrs))
	for k := range e.Attrs {
		keys = append(keys, k)
	}

	slices.Sort(keys)

	for _, k := range keys {
		v := attrString(e.Attrs[k])
		if v == "" || strings.ContainsAny(v, " \t\"=") {
			v = strconv.Quote(v)
		}

		fmt.Fprintf(&b, " %s=%s", k, v)
	}

	return b.String()
}

// Read returns the entries of path and its rotated copies path.4 … path.1 that match q, oldest first.
// A missing file and a line that is no JSON object are skipped.
func Read(path string, q Query) ([]Entry, error) { //nolint:gocritic // the value signature is the package's API
	var out []Entry

	files := make([]string, 0, fileKeep+1)
	for i := fileKeep; i >= 1; i-- {
		files = append(files, fmt.Sprintf("%s.%d", path, i))
	}

	files = append(files, path)

	for _, f := range files {
		var err error
		if out, err = readFile(f, &q, out); err != nil {
			return nil, err
		}
	}

	if q.Limit > 0 && len(out) > q.Limit {
		out = out[len(out)-q.Limit:]
	}

	return out, nil
}

func readFile(path string, q *Query, out []Entry) ([]Entry, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}

	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}

	defer f.Close()

	r := bufio.NewReader(f)

	for {
		line, err := r.ReadString('\n')
		if e, ok := parse(strings.TrimRight(line, "\r\n")); ok && q.match(&e) {
			out = append(out, e)
		}

		if errors.Is(err, io.EOF) {
			return out, nil
		}

		if err != nil {
			return nil, fmt.Errorf("read %s: %w", path, err)
		}
	}
}

func parse(line string) (Entry, bool) {
	if !strings.HasPrefix(line, "{") {
		return Entry{}, false
	}

	var m map[string]any
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		return Entry{}, false
	}

	e := Entry{Raw: line, Attrs: m}

	if s, ok := m["time"].(string); ok {
		e.Time, _ = time.Parse(time.RFC3339Nano, s)
	}

	if s, ok := m["level"].(string); ok {
		_ = e.Level.UnmarshalText([]byte(s))
	}

	e.Msg, _ = m["msg"].(string)

	delete(m, "time")
	delete(m, "level")
	delete(m, "msg")

	return e, true
}

func (q *Query) match(e *Entry) bool {
	switch {
	case e.Level < q.Level,
		!q.Since.IsZero() && e.Time.Before(q.Since),
		q.Grep != "" && !strings.Contains(e.Msg, q.Grep):
		return false
	}

	for key, want := range map[string]string{"item": q.Item, "task": q.Task, "key": q.Key, "step": q.Step} {
		if want != "" && attrString(e.Attrs[key]) != want {
			return false
		}
	}

	return true
}

func attrString(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return fmt.Sprint(v)
	}
}
