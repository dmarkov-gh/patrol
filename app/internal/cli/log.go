package cli

import (
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"os"
	"slices"
	"strings"
	"time"

	"patrol/internal/logs"
	"patrol/internal/paths"
	"patrol/internal/web"
)

const logLimit = 200

const (
	half    = 2
	p90Rank = 90
)

// LogCmd is `patrol log`: the lines of patrol.log and its rotated copies, read from the files.
type LogCmd struct {
	Level string `help:"this level and up: debug, info, warn, error" default:"debug"`
	Since string `help:"a duration (2h) or a time (RFC3339, 2006-01-02 15:04)"`
	Item  string `help:"only lines whose item attr is this"`
	Task  string `help:"only lines whose task attr is this"`
	Key   string `help:"only lines whose key attr is this"`
	Step  string `help:"only lines whose step attr is this"`
	Grep  string `help:"only lines whose msg holds this substring"`
	Limit int    `help:"the newest N lines" default:"200"`
	JSON  bool   `help:"print the raw objects"`

	BoardSplit string `placeholder:"SECTION" help:"median and p90 per section of the slow-build lines with and without SECTION; ignores --limit, refuses --json and --grep"`
}

// Run prints the matching lines, newest last.
func (c *LogCmd) Run(k *Ctx) error {
	return c.run(os.Stdout, paths.LogFile(k.Root), time.Now())
}

func (c *LogCmd) query(now time.Time) (logs.Query, error) {
	q := logs.Query{Item: c.Item, Task: c.Task, Key: c.Key, Step: c.Step, Grep: c.Grep, Limit: c.Limit}

	if c.Level != "" {
		if err := q.Level.UnmarshalText([]byte(c.Level)); err != nil || q.Level < slog.LevelDebug {
			return q, fmt.Errorf("%w: --level %q is not debug, info, warn or error", errUsage, c.Level)
		}
	}

	if c.Since != "" {
		since, err := parseSince(c.Since, now)
		if err != nil {
			return q, err
		}

		q.Since = since
	}

	if c.BoardSplit != "" {
		if c.JSON || c.Grep != "" {
			return q, fmt.Errorf("%w: --board-split takes no --json or --grep", errUsage)
		}

		q.Grep, q.Limit = web.SlowLinePrefix, 0
	}

	return q, nil
}

func (c *LogCmd) run(w io.Writer, path string, now time.Time) error {
	q, err := c.query(now)
	if err != nil {
		return err
	}

	entries, err := logs.Read(path, q)
	if err != nil {
		return fmt.Errorf("read log: %w", err)
	}

	if c.BoardSplit != "" {
		return writeBoardSplit(w, entries, c.BoardSplit)
	}

	for i := range entries {
		text := entries[i].Raw
		if !c.JSON {
			text = entries[i].Text()
		}

		if _, err := fmt.Fprintln(w, text); err != nil {
			return fmt.Errorf("write: %w", err)
		}
	}

	return nil
}

type boardGroup struct {
	lines int
	took  map[string][]time.Duration
}

// writeBoardSplit prints the section times of the slow-build lines, those holding section apart from the rest.
func writeBoardSplit(w io.Writer, entries []logs.Entry, section string) error {
	with, without := boardGroup{took: map[string][]time.Duration{}}, boardGroup{took: map[string][]time.Duration{}}
	unparsed := 0

	for i := range entries {
		secs, ok := web.ParseSlowLine(entries[i].Msg)
		if !ok {
			unparsed++

			continue
		}

		g := &without
		if _, has := secs[section]; has {
			g = &with
		}

		g.lines++

		for name, took := range secs {
			g.took[name] = append(g.took[name], took)
		}
	}

	var b strings.Builder

	b.WriteString("Each line holds only the worst build of its window: these are not all builds.\n")
	with.write(&b, "with "+section)
	without.write(&b, "without "+section)
	fmt.Fprintf(&b, "unparsed lines: %d\n", unparsed)

	if _, err := io.WriteString(w, b.String()); err != nil {
		return fmt.Errorf("write: %w", err)
	}

	return nil
}

func (g *boardGroup) write(b *strings.Builder, title string) {
	fmt.Fprintf(b, "%s: %d lines\n", title, g.lines)

	for _, name := range slices.Sorted(maps.Keys(g.took)) {
		t := g.took[name]
		slices.Sort(t)

		n := len(t)
		median := t[(n-1)/half] + (t[n/half]-t[(n-1)/half])/half
		p90 := t[int(math.Ceil(float64(n*p90Rank)/percent))-1]

		fmt.Fprintf(b, "  %s: lines %d, median %s, p90 %s\n", name, n, median, p90)
	}
}

func parseSince(s string, now time.Time) (time.Time, error) {
	if d, err := time.ParseDuration(s); err == nil {
		return now.Add(-d), nil
	}

	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil { //nolint:gosmopolitan // a typed time is the user's local time
			return t, nil
		}
	}

	return time.Time{}, fmt.Errorf("%w: --since %q is no duration, RFC3339 or `2006-01-02 15:04` time", errUsage, s)
}
