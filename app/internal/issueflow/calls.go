package issueflow

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// callLineCap bounds a step log line; a longer one is skipped.
const callLineCap = 8 << 20

var (
	stepLogName = regexp.MustCompile(`^(\d+)-([a-z-]+)-(\d+)\.jsonl$`)
	areaLogName = regexp.MustCompile(`^([a-z][a-z0-9-]*)-(\d+)\.jsonl$`)
	exitCode    = regexp.MustCompile(`^Exit code (\d+)$`)
)

// AreaLog is the log of an agent run's headless session under the run dir.
func AreaLog(runDir, agent string, run int64) string {
	return filepath.Join(runDir, "areas", fmt.Sprintf("%s-%d.jsonl", agent, run))
}

// StepCall is one Bash call of a step log or an agent run log, the run's when Area is set; Output is the first line of
// its result.
type StepCall struct {
	Item    int64
	Attempt int
	Step    string
	Round   int
	Area    string
	Run     int64
	At      time.Time
	Status  string
	Command string
	Output  string
}

type callRecord struct {
	Type      string    `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	Message   struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type callBlock struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
	Content   json.RawMessage `json:"content"`
	Input     struct {
		Command string `json:"command"`
	} `json:"input"`
}

// newestCalls keeps the limit newest calls, oldest first.
type newestCalls struct {
	limit int
	calls []StepCall
}

func (n *newestCalls) add(c *StepCall) {
	i, _ := slices.BinarySearchFunc(n.calls, *c, func(a, b StepCall) int {
		return cmp.Or(a.At.Compare(b.At), cmp.Compare(a.Item, b.Item), cmp.Compare(a.Attempt, b.Attempt),
			cmp.Compare(a.Round, b.Round), cmp.Compare(a.Step, b.Step), strings.Compare(a.Area, b.Area), cmp.Compare(a.Run, b.Run))
	})
	n.calls = slices.Insert(n.calls, i, *c)

	if len(n.calls) > n.limit {
		n.calls = slices.Delete(n.calls, 0, 1)
	}
}

// scanItemLogs scans the step logs of item id in dir for calls holding text.
func scanItemLogs(dir string, id int64, text string, found *newestCalls) error {
	logs, err := readDirIfAny(dir)
	if err != nil {
		return err
	}

	for _, e := range logs {
		m := stepLogName.FindStringSubmatch(e.Name())
		if m == nil || !e.Type().IsRegular() {
			continue
		}

		base := StepCall{Item: id, Step: m[2]}
		base.Attempt, _ = strconv.Atoi(m[1])
		base.Round, _ = strconv.Atoi(m[3])

		if serr := scanCalls(filepath.Join(dir, e.Name()), text, &base, found); serr != nil {
			return serr
		}
	}

	return nil
}

// scanAreaLogs scans the area run logs in dir for calls holding text.
func scanAreaLogs(dir, text string, found *newestCalls) error {
	areas, err := readDirIfAny(dir)
	if err != nil {
		return err
	}

	for _, e := range areas {
		m := areaLogName.FindStringSubmatch(e.Name())
		if m == nil || !e.Type().IsRegular() {
			continue
		}

		base := StepCall{Area: m[1]}
		base.Run, _ = strconv.ParseInt(m[2], 10, 64)

		if serr := scanCalls(filepath.Join(dir, e.Name()), text, &base, found); serr != nil {
			return serr
		}
	}

	return nil
}

// FindCalls returns the newest limit Bash calls of the step logs under work and the area run logs under runDir whose
// command holds text, oldest first; a `patrol calls` command never matches.
func FindCalls(work, runDir, text string, limit int) ([]StepCall, error) {
	root := filepath.Join(work, "shared", "items")

	items, err := readDirIfAny(root)
	if err != nil {
		return nil, err
	}

	found := &newestCalls{limit: limit}

	for _, item := range items {
		id, perr := strconv.ParseInt(item.Name(), 10, 64)
		if perr != nil || !item.IsDir() {
			continue
		}

		if serr := scanItemLogs(filepath.Join(root, item.Name(), "steps"), id, text, found); serr != nil {
			return nil, serr
		}
	}

	if aerr := scanAreaLogs(filepath.Join(runDir, "areas"), text, found); aerr != nil {
		return nil, aerr
	}

	return found.calls, nil
}

func readDirIfAny(dir string) ([]os.DirEntry, error) {
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read logs: %w", err)
	}

	return entries, nil
}

func scanCalls(path, text string, base *StepCall, found *newestCalls) error {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("open step log: %w", err)
	}

	defer func() { _ = f.Close() }()

	br := bufio.NewReader(f)
	pending := map[string]*StepCall{}

	for {
		line, err := cappedLine(br, callLineCap)
		pairCalls(line, text, base, pending, found)

		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return fmt.Errorf("read step log: %w", err)
		}
	}

	for _, c := range pending {
		found.add(c)
	}

	return nil
}

// cappedLine reads one line; one longer than limit is read through and returned empty.
func cappedLine(br *bufio.Reader, limit int) ([]byte, error) {
	var line []byte

	over := false

	for {
		part, err := br.ReadSlice('\n')
		if over = over || len(line)+len(part) > limit; over {
			line = nil
		} else {
			line = append(line, part...)
		}

		if !errors.Is(err, bufio.ErrBufferFull) {
			return line, err //nolint:wrapcheck // the caller tells io.EOF apart and wraps
		}
	}
}

// callBlocks parses a line that may hold a tool call or its result; any other, or a broken one, has no blocks.
func callBlocks(line []byte) (callRecord, []callBlock) {
	var (
		r      callRecord
		blocks []callBlock
	)

	if !bytes.Contains(line, []byte(`"tool_use`)) && !bytes.Contains(line, []byte(`"tool_result"`)) {
		return r, nil
	}

	if json.Unmarshal(line, &r) != nil || json.Unmarshal(r.Message.Content, &blocks) != nil {
		return r, nil
	}

	return r, blocks
}

// pairCalls opens a pending call on a matching `tool_use` and closes it on its `tool_result`.
func pairCalls(line []byte, text string, base *StepCall, pending map[string]*StepCall, found *newestCalls) {
	r, blocks := callBlocks(line)

	for i := range blocks {
		b := &blocks[i]

		switch {
		case r.Type == "assistant" && b.Type == "tool_use" && b.Name == "Bash":
			openCall(b, r.Timestamp, text, base, pending)
		case r.Type == "user" && b.Type == "tool_result":
			closeCall(b, r.Timestamp, pending, found)
		}
	}
}

func openCall(b *callBlock, at time.Time, text string, base *StepCall, pending map[string]*StepCall) {
	cmd := b.Input.Command
	if !strings.Contains(cmd, text) || strings.Contains(cmd, "patrol calls") {
		return
	}

	c := *base
	c.At, c.Status, c.Command = at, "-", cmd
	pending[b.ID] = &c
}

func closeCall(b *callBlock, at time.Time, pending map[string]*StepCall, found *newestCalls) {
	c, ok := pending[b.ToolUseID]
	if !ok {
		return
	}

	delete(pending, b.ToolUseID)

	if !at.IsZero() {
		c.At = at
	}

	c.Status, c.Output = callResult(resultText(b.Content), b.IsError)
	found.add(c)
}

// resultText is a result's content, a string or an array of text blocks.
func resultText(content json.RawMessage) string {
	var s string
	if json.Unmarshal(content, &s) == nil {
		return s
	}

	var blocks []struct {
		Text string `json:"text"`
	}

	if json.Unmarshal(content, &blocks) != nil {
		return ""
	}

	texts := make([]string, 0, len(blocks))
	for _, b := range blocks {
		texts = append(texts, b.Text)
	}

	return strings.Join(texts, "\n")
}

func callResult(text string, isError bool) (status, output string) {
	status = "exit 0"
	lines := strings.Split(text, "\n")

	if isError {
		status = "error"

		if m := exitCode.FindStringSubmatch(lines[0]); m != nil {
			status, lines = "exit "+m[1], lines[1:]
		}
	}

	for _, l := range lines {
		stale := strings.HasPrefix(l, "patrol: this build is ") || strings.HasPrefix(l, "patrol: this dirty build of ")
		if !stale && strings.TrimSpace(l) != "" {
			return status, l
		}
	}

	return status, ""
}
