package contract

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// ErrCommandText is a text to the user holding a command where it does not belong.
var ErrCommandText = errors.New("a command in the text")

var (
	sqlLine = regexp.MustCompile(`\b(SELECT\s.*\bFROM\b|INSERT\s+INTO\b|UPDATE\s+\S+\s+SET\b|DELETE\s+FROM\b|` +
		`ALTER\s+TABLE\b|(CREATE|DROP)\s+(TABLE|INDEX|VIEW|TRIGGER)\b)`)
	listMarker = regexp.MustCompile(`^([-*+>]|\d+[.)]|[$%])\s+`)
	cdLine     = regexp.MustCompile(`^cd\s+\S`)
)

func shells() []string { return []string{"bash", "nu", "sh", "zsh"} }

// programs are first words that make a command of a line with an argument.
func programs() []string {
	return append(shells(), "brew", "cargo", "cd", "chmod", "claude", "cmux", "cp", "curl", "docker", "gh", "git", "glab",
		"gofmt", "golangci-lint", "grep", "helm", "jq", "kubectl", "ls", "lsof", "mkdir", "mv", "node", "npm", "npx",
		"pip", "pkill", "pnpm", "psql", "python", "python3", "rg", "rm", "scp", "sed", "sqlite3", "ssh", "sudo", "tar",
		"terraform", "wget", "yarn")
}

// wordPrograms are programs whose names are also words of prose: a line is a command only with a shell-like argument.
func wordPrograms() []string {
	return []string{"cat", "echo", "env", "export", "find", "go", "head", "kill", "let", "make", "open", "sort", "source",
		"tail", "touch", "watch"}
}

const patrolBin = "bin/patrol"

// scriptPrefixes start a repo script's path, a command with any argument.
func scriptPrefixes() []string {
	return []string{"scripts/", "./scripts/", "local/bin/", "./local/bin/", patrolBin}
}

// patrolBins are the patrol binary's paths, whose first argument is a command name.
func patrolBins() []string {
	return []string{"scripts/patrol", "./scripts/patrol", patrolBin, "./" + patrolBin}
}

func shellInfos() []string {
	return append(shells(), "console", "fish", "nushell", "shell", "terminal")
}

type hitKind int

const (
	hitShell hitKind = iota + 1
	hitSQL
)

type hit struct {
	text string
	kind hitKind
	span bool
}

// fence is a fenced block of a markdown text; Dir is set for a shell block whose first line is `cd DIR`, Call for a
// shell block that opens with a call of a program or script rather than a transcript or a script body.
type fence struct {
	Info  string
	Body  string
	Shell bool
	Dir   bool
	Call  bool
}

// CheckQuestion refuses a question to the user holding a command or SQL on a line of its own text, or a fenced shell
// block calling a program that does not start with `cd DIR`; a code span already shows as code.
func CheckQuestion(text string) error {
	hits, fences := scan(text)

	var errs []error

	for _, h := range hits {
		if h.span {
			continue
		}

		errs = append(errs, fmt.Errorf("%w: %q is outside a fenced block; put it in a ``` block, a shell one starting "+
			"with `cd DIR`", ErrCommandText, h.text))
	}

	for _, f := range fences {
		if f.Shell && f.Call && !f.Dir {
			errs = append(errs, fmt.Errorf("%w: the shell block %q does not start with a `cd DIR` line", ErrCommandText,
				firstLine(f.Body)))
		}
	}

	return errors.Join(errs...)
}

// CheckAskText refuses an ask's text holding a shell command on a line, in a shell block or as a span calling a repo
// script, which belongs in its `command` and `dir` fields, and SQL on a line of its text.
func CheckAskText(text string) error {
	hits, fences := scan(text)

	var errs []error

	for _, h := range hits {
		if h.kind == hitSQL {
			errs = append(errs, fmt.Errorf("%w: SQL %q is outside a fenced block; put it in a ```sql block", ErrCommandText,
				h.text))

			continue
		}

		errs = append(errs, askFieldErr(h.text))
	}

	for _, f := range fences {
		if f.Shell {
			errs = append(errs, askFieldErr(firstLine(f.Body)))
		}
	}

	return errors.Join(errs...)
}

func askFieldErr(command string) error {
	return fmt.Errorf("%w: the shell command %q is in the ask's text; put it in the `command` field and its directory "+
		"in `dir`, the text only saying what it is for; several commands go into the one `command` field, one per line, "+
		"all run from `dir`", ErrCommandText, command)
}

func firstLine(s string) string {
	for line := range strings.SplitSeq(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}

	return ""
}

// scan splits text into the commands outside its fenced blocks and the blocks themselves.
func scan(text string) ([]hit, []fence) {
	var (
		hits   []hit
		fences []fence
		open   *fence
		marker string
		body   []string
	)

	for line := range strings.SplitSeq(text, "\n") {
		trimmed := strings.TrimSpace(line)
		bare := listMarker.ReplaceAllString(trimmed, "")

		if open != nil {
			if strings.HasPrefix(trimmed, marker) && strings.Trim(trimmed, marker[:1]) == "" {
				fences = append(fences, closeFence(open, body))
				open, body = nil, nil

				continue
			}

			body = append(body, line)

			continue
		}

		if m := fenceMarker(bare); m != "" {
			marker, open = m, &fence{Info: strings.ToLower(firstWord(strings.TrimLeft(bare, m[:1])))}

			continue
		}

		hits = append(hits, lineHits(bare)...)
	}

	if open != nil {
		fences = append(fences, closeFence(open, body))
	}

	return hits, fences
}

// fenceMarker is the run of three or more backticks or tildes that opens a fenced block on line, "" for none.
func fenceMarker(line string) string {
	for _, c := range []string{"`", "~"} {
		n := len(line) - len(strings.TrimLeft(line, c))
		if n >= 3 && (c == "~" || !strings.Contains(line[n:], "`")) {
			return line[:n]
		}
	}

	return ""
}

func closeFence(f *fence, body []string) fence {
	f.Body = strings.Join(body, "\n")
	first := firstCodeLine(body)

	f.Shell = slices.Contains(shellInfos(), f.Info)
	f.Dir = f.Shell && cdLine.MatchString(first)
	f.Call = f.Shell && f.Info != "console" && opensWithCall(body)

	return *f
}

// opensWithCall says whether a block's first code line, its prompt kept, calls a program or script, nushell's leading
// brackets taken off; a `#!` first line makes it a script body.
func opensWithCall(body []string) bool {
	for _, l := range body {
		l = strings.TrimSpace(l)

		switch {
		case l == "":
			continue
		case strings.HasPrefix(l, "#!"):
			return false
		case strings.HasPrefix(l, "#"):
			continue
		}

		first := strings.TrimLeft(firstWord(l), "([{^")

		return slices.Contains(programs(), first) || slices.Contains(wordPrograms(), first) ||
			slices.Contains(patrolBins(), first) ||
			slices.ContainsFunc(scriptPrefixes(), func(p string) bool { return strings.HasPrefix(first, p) })
	}

	return false
}

// firstCodeLine is the first line of a shell block that is neither empty nor a `#` comment, its prompt taken off.
func firstCodeLine(body []string) string {
	for _, l := range body {
		if l = stripPrompt(l); l != "" && !strings.HasPrefix(l, "#") {
			return l
		}
	}

	return ""
}

func stripPrompt(line string) string {
	line = strings.TrimSpace(line)

	for _, p := range []string{"$ ", "% ", "> "} {
		line = strings.TrimPrefix(line, p)
	}

	return line
}

// lineHits are the commands of one line outside a fenced block: its code spans, then the line with them taken out, where
// a line of prose counts only a repo script or patrol binary call.
func lineHits(line string) []hit {
	spans, rest := codeSpans(line)

	var hits []hit

	for _, s := range spans {
		if k := kindOf(s, true); k != 0 {
			hits = append(hits, hit{text: s, kind: k, span: true})
		}
	}

	rest = strings.TrimSpace(rest)

	if at := sqlLine.FindStringIndex(rest); at != nil {
		return append(hits, hit{text: rest[at[0]:], kind: hitSQL})
	}

	if k := kindOf(rest, prose(rest)); k != 0 && !strings.HasPrefix(line, "`") {
		return append(hits, hit{text: rest, kind: k})
	}

	if i := strings.Index(rest, "scripts/patrol "); i >= 0 && patrolCall(strings.Fields(rest[i:])) {
		hits = append(hits, hit{text: rest, kind: hitShell})
	}

	return hits
}

// patrolCall says whether words, starting with a patrol binary, hold a command name and then an argument.
func patrolCall(words []string) bool {
	return len(words) > 2 && argLike(words[1]) && argLike(words[2])
}

// codeSpans are the inline code spans of line and the line without them.
func codeSpans(line string) (spans []string, rest string) {
	var b strings.Builder

	for line != "" {
		i := strings.Index(line, "`")
		if i < 0 {
			b.WriteString(line)

			break
		}

		b.WriteString(line[:i])
		line = line[i:]
		n := len(line) - len(strings.TrimLeft(line, "`"))
		tick := line[:n]

		end := closingTicks(line[n:], tick)
		if end < 0 {
			b.WriteString(line)

			break
		}

		spans = append(spans, strings.TrimSpace(line[n:n+end]))

		b.WriteString(" ")

		line = line[n+end+n:]
	}

	return spans, b.String()
}

// closingTicks is the index in s of the run of exactly tick that closes a span, -1 for none.
func closingTicks(s, tick string) int {
	for off := 0; off < len(s); {
		i := strings.Index(s[off:], tick)
		if i < 0 {
			return -1
		}

		at := off + i
		run := len(s[at:]) - len(strings.TrimLeft(s[at:], "`"))

		if run == len(tick) {
			return at
		}

		off = at + run
	}

	return -1
}

// kindOf says whether s is a shell command; scriptsOnly, for a code span or a line of prose, counts only a call of a
// repo script or the patrol binary.
func kindOf(s string, scriptsOnly bool) hitKind {
	words := strings.Fields(s)
	if len(words) < 2 || !argLike(words[1]) {
		return 0
	}

	first := words[0]

	switch {
	case slices.Contains(patrolBins(), first):
		if patrolCall(words) {
			return hitShell
		}
	case slices.ContainsFunc(scriptPrefixes(), func(p string) bool { return strings.HasPrefix(first, p) }):
		return hitShell
	case scriptsOnly:
	case slices.Contains(programs(), first) && shellLike(words[1]),
		slices.Contains(wordPrograms(), first) && slices.ContainsFunc(words[1:], func(w string) bool {
			return shellLike(strings.Trim(w, "(){}"))
		}):
		return hitShell
	}

	return 0
}

var quoted = regexp.MustCompile(`"[^"]*"|'[^']*'|«[^»]*»`)

// prose says whether line holds a Cyrillic letter outside "…", '…' and «…», which no command line does.
func prose(line string) bool {
	return strings.ContainsFunc(quoted.ReplaceAllString(line, ""), cyrillic)
}

func cyrillic(r rune) bool { return unicode.Is(unicode.Cyrillic, r) }

// shellLike is a word only a command line holds: a flag, a path, an assignment, a pipe, a redirect or an expansion.
func shellLike(w string) bool {
	return strings.HasPrefix(w, "-") && w != "-" || strings.ContainsAny(w, "/=|$<>~{}()")
}

// argLike is a word that may follow a program on a command line: no Cyrillic, and a Latin letter, a digit or a shell
// sign in it; a lone ASCII hyphen, a dash of prose, is none.
func argLike(w string) bool {
	if w == "-" || strings.ContainsFunc(w, cyrillic) {
		return false
	}

	return strings.ContainsFunc(w, func(r rune) bool {
		return r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(`./-~$="'[({*`, r))
	})
}

func firstWord(s string) string {
	if f := strings.Fields(s); len(f) > 0 {
		return f[0]
	}

	return ""
}
