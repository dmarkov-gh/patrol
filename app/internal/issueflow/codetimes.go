package issueflow

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"mvdan.cc/sh/v3/syntax"
)

// The classes of a CodeCall.
const (
	CodeTest = "test"
	CodeLint = "lint"
	CodeBoth = "test+lint"
)

const (
	testKind = 1 << iota
	lintKind
)

// subcommandWords is the most operands a subcommandKind key holds.
const subcommandWords = 2

// neverRan lists the starts of the error result of a call that was refused before it ran.
func neverRan() []string {
	return []string{
		"PreToolUse:", "<tool_use_error>", "The server-side auto mode classifier gave no verdict",
		"Permission to use Bash", "Permission for this action was denied",
	}
}

// CodeCall is a test or lint Bash call of a step log; Took is set only when Timed.
type CodeCall struct {
	Class string
	Took  time.Duration
	Timed bool
}

type codeRun struct {
	class      string
	start, end time.Time
	task       string
	refused    bool
}

type codeLog struct {
	bash  bool
	runs  []*codeRun
	byID  map[string]*codeRun
	ended map[string]time.Time
}

// CodeCalls reads one step log; whole is false when it is missing or holds no Bash call at all.
func CodeCalls(logPath string) (calls []CodeCall, whole bool, err error) {
	f, err := os.Open(logPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}

	if err != nil {
		return nil, false, fmt.Errorf("open step log: %w", err)
	}

	defer func() { _ = f.Close() }()

	br := bufio.NewReader(f)
	log := &codeLog{byID: map[string]*codeRun{}, ended: map[string]time.Time{}}

	for {
		line, err := cappedLine(br, callLineCap)
		log.taskEnd(line)
		log.pair(line)

		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return nil, false, fmt.Errorf("read step log: %w", err)
		}
	}

	return log.calls(), log.bash, nil
}

// taskEnd keeps a background task's end time; its line has no content, so callBlocks drops it.
func (l *codeLog) taskEnd(line []byte) {
	if !bytes.Contains(line, []byte(`"task_updated"`)) {
		return
	}

	var r struct {
		Type    string `json:"type"`
		Subtype string `json:"subtype"`
		TaskID  string `json:"task_id"`
		Patch   struct {
			EndTime int64 `json:"end_time"`
		} `json:"patch"`
	}

	if json.Unmarshal(line, &r) == nil && r.Type == "system" && r.Subtype == "task_updated" && r.Patch.EndTime > 0 {
		l.ended[r.TaskID] = time.UnixMilli(r.Patch.EndTime)
	}
}

func (l *codeLog) pair(line []byte) {
	r, blocks := callBlocks(line)

	for i := range blocks {
		b := &blocks[i]

		switch r.Type + " " + strings.TrimSpace(b.Type+" "+b.Name) {
		case "assistant tool_use Bash":
			l.bash = true

			if class := codeClass(b.Input.Command); class != "" {
				run := &codeRun{class: class, start: r.Timestamp}
				l.runs = append(l.runs, run)
				l.byID[b.ID] = run
			}
		case "user tool_result":
			l.result(line, b, r.Timestamp)
		}
	}
}

func (l *codeLog) result(line []byte, b *callBlock, at time.Time) {
	run, ok := l.byID[b.ToolUseID]
	if !ok {
		return
	}

	delete(l.byID, b.ToolUseID)

	text := resultText(b.Content)
	run.refused = b.IsError && slices.ContainsFunc(neverRan(), func(p string) bool { return strings.HasPrefix(text, p) })

	if run.task = backgroundTask(line); run.task == "" {
		run.end = at
	}
}

// backgroundTask is the task a result moved its call to; `tool_use_result` may be a string.
func backgroundTask(line []byte) string {
	var r struct {
		Result json.RawMessage `json:"tool_use_result"`
	}

	var res struct {
		ID string `json:"backgroundTaskId"` //nolint:tagliatelle // Claude's field name
	}

	if json.Unmarshal(line, &r) != nil || json.Unmarshal(r.Result, &res) != nil {
		return ""
	}

	return res.ID
}

func (l *codeLog) calls() []CodeCall {
	var out []CodeCall

	for _, run := range l.runs {
		if run.refused {
			continue
		}

		if run.task != "" {
			run.end = l.ended[run.task]
		}

		c := CodeCall{Class: run.class}
		if !run.start.IsZero() && !run.end.Before(run.start) {
			c.Took, c.Timed = run.end.Sub(run.start), true
		}

		out = append(out, c)
	}

	return out
}

// codeClass is the class of a Bash command, empty for one that runs neither tests nor lint.
func codeClass(command string) string {
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(command), "")
	if err != nil {
		f, err = syntax.NewParser(syntax.Variant(syntax.LangZsh)).Parse(strings.NewReader(command), "")
	}

	if err != nil {
		return ""
	}

	kinds := 0

	syntax.Walk(f, func(n syntax.Node) bool {
		if call, ok := n.(*syntax.CallExpr); ok {
			words := make([]string, len(call.Args))
			for i, w := range call.Args {
				words[i] = wordText(w.Parts)
			}

			kinds |= commandKinds(words)
		}

		return true
	})

	switch kinds {
	case testKind:
		return CodeTest
	case lintKind:
		return CodeLint
	case testKind | lintKind:
		return CodeBoth
	default:
		return ""
	}
}

// wordText is a word unquoted, with `$` standing for each expansion.
func wordText(parts []syntax.WordPart) string {
	var b strings.Builder

	for _, p := range parts {
		switch p := p.(type) {
		case *syntax.Lit:
			b.WriteString(p.Value)
		case *syntax.SglQuoted:
			b.WriteString(p.Value)
		case *syntax.DblQuoted:
			b.WriteString(wordText(p.Parts))
		default:
			b.WriteString("$")
		}
	}

	return b.String()
}

func commandKinds(words []string) int {
	words = unwrapped(words)
	if len(words) == 0 || slices.Contains(words, "--help") {
		return 0
	}

	tool := words[0]
	if strings.HasSuffix(tool, "/scripts/patrol") {
		tool = "scripts/patrol"
	}

	for _, script := range []string{"scripts/onbase", "scripts/withdrafts"} {
		if tool == script || strings.HasSuffix(tool, "/"+script) {
			return testKind
		}
	}

	ops := operands(words[1:])
	kinds, key := 0, tool

	for _, op := range ops[:min(len(ops), subcommandWords)] {
		key += " " + op
		kinds |= subcommandKind(key)
	}

	for _, op := range ops {
		kinds |= targetKind(tool + " " + op)
	}

	return kinds
}

// unwrapped drops the leading `time`, `nice` and `env` wrappers with their flags and assignments.
func unwrapped(words []string) []string {
	wrapper := ""

	for len(words) > 0 {
		switch word := words[0]; {
		case slices.Contains(strings.Fields("time nice env"), path.Base(word)):
			wrapper = path.Base(word)
		case wrapper == "nice" && word == "-n" && len(words) > 1:
			words = words[1:]
		case wrapper == "" || !strings.HasPrefix(word, "-") && !strings.Contains(word, "="):
			return words
		}

		words = words[1:]
	}

	return words
}

// operands drops the flags, with the value of each `go`, `make` or `npm` flag that takes it apart.
func operands(args []string) []string {
	valued := strings.Fields("-C --prefix -f -I -o -W")

	var out []string

	for i := 0; i < len(args); i++ {
		switch {
		case slices.Contains(valued, args[i]):
			i++
		case !strings.HasPrefix(args[i], "-"):
			out = append(out, args[i])
		}
	}

	return out
}

// subcommandKind is the kind of a tool with its first one or two operands.
func subcommandKind(key string) int {
	switch key {
	case "go test", "npm run test", "npm run test:related", "scripts/patrol checks vitest",
		"scripts/patrol checks profile", "scripts/patrol testoverlap", "scripts/patrol localtest":
		return testKind
	case "go vet", "npm run lint", "npm run lint:files", "npm run typecheck", "npm run format:check",
		"scripts/patrol checks lint":
		return lintKind
	default:
		return 0
	}
}

// targetKind is the kind of a make target.
func targetKind(key string) int {
	switch key {
	case "make app-test":
		return testKind
	case "make app-vet", "make app-lint":
		return lintKind
	case "make check", "make check-app", "make check-ui", "make ui-check":
		return testKind | lintKind
	default:
		return 0
	}
}
