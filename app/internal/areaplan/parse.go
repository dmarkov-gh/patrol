package areaplan

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"patrol/internal/sandboxset"
)

// The states of a plan file.
const (
	StateOpen      = "open"
	StatePostponed = "postponed"
	StateClosed    = "closed"
)

// File is an agent's plan file. State is open where the file names none it knows, Goal is one sentence, empty where the
// file has none, Until is what a postponed plan waits for before it starts, and Items are in number order.
type File struct {
	Agent, Slug, State, Goal, Until string
	Items                           []Entry
	Modified                        time.Time
}

// Entry is an item of a plan file: Waits says what an unfiled one waits for, Closed how one without an issue was settled.
type Entry struct {
	N, Title, Waits, Closed string
	Filed                   int64 // the issue the item was filed as, 0 for none
}

var (
	stateRe = regexp.MustCompile(`^State:\s*(.*)$`)
	goalRe  = regexp.MustCompile(`^Goal(:|,| \()`)
	untilRe = regexp.MustCompile(`^Until:\s*(.*)$`)
	itemRe  = regexp.MustCompile(`^##\s+(\d+[a-z]?)\.\s+(.*\S)\s*$`)
	fieldRe = regexp.MustCompile(`^(?:- )?(Waits|Closed):\s*(.*)$`)
	filedRe = regexp.MustCompile(`^(?:- )?(?:State: filed|Filed:) #(\d+)`)
	numRe   = regexp.MustCompile(`^(\d+)(.*)$`)
)

// blocks are the paragraphs, list items and headings of text outside code fences, wrapped lines joined.
func blocks(text string) []string {
	var (
		out    []string
		fenced bool
		joined bool
	)

	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		fence := strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~")

		switch {
		case fence:
			fenced, joined = !fenced, false
		case fenced:
		case line == "":
			joined = false
		case strings.HasPrefix(line, "#") && strings.TrimLeft(line, "#") != "" && strings.TrimLeft(line, "#")[0] == ' ':
			out, joined = append(out, line), false
		case !joined || strings.HasPrefix(line, "- ") || fieldRe.MatchString(line) || filedRe.MatchString(line) ||
			stateRe.MatchString(line) || untilRe.MatchString(line) || goalHead(line):
			out, joined = append(out, line), true
		default:
			out[len(out)-1] += " " + line
		}
	}

	return out
}

// goalHead tells a line that opens the goal from prose that starts with the word.
func goalHead(line string) bool {
	return goalRe.MatchString(line)
}

// Parse reads a plan file's text; its Agent, Slug and Modified stay zero.
func Parse(text string) File {
	f := File{State: StateOpen}
	head := true

	var item *Entry

	for _, b := range blocks(text) {
		if strings.HasPrefix(b, "#") {
			item = nil

			if m := itemRe.FindStringSubmatch(b); m != nil {
				head = false

				if !slices.ContainsFunc(f.Items, func(e Entry) bool { return e.N == m[1] }) {
					f.Items = append(f.Items, Entry{N: m[1], Title: m[2]})
					item = &f.Items[len(f.Items)-1]
				}
			}

			continue
		}

		if item != nil {
			item.read(b)

			continue
		}

		if !head {
			continue
		}

		if m := stateRe.FindStringSubmatch(b); m != nil {
			f.State = stateOf(m[1])
		} else if m := untilRe.FindStringSubmatch(b); m != nil {
			f.Until = firstSentence(m[1])
		} else if goalHead(b) && f.Goal == "" {
			f.Goal = goalOf(b)
		}
	}

	slices.SortStableFunc(f.Items, func(a, b Entry) int { return CompareN(a.N, b.N) })

	return f
}

// read takes a field of the item from one of its blocks.
func (e *Entry) read(block string) {
	if m := filedRe.FindStringSubmatch(block); m != nil {
		e.Filed, _ = strconv.ParseInt(m[1], 10, 64)
	}

	m := fieldRe.FindStringSubmatch(block)

	switch {
	case m == nil:
	case m[1] == "Waits":
		e.Waits = m[2]
	default:
		e.Closed = cmp.Or(m[2], StateClosed)
	}
}

// CompareN orders item numbers: 2 before 10, 5 before 5b, one that starts with no number last.
func CompareN(a, b string) int {
	x, y := numRe.FindStringSubmatch(a), numRe.FindStringSubmatch(b)

	switch {
	case x == nil && y == nil:
		return cmp.Compare(a, b)
	case x == nil:
		return 1
	case y == nil:
		return -1
	}

	n, _ := strconv.Atoi(x[1])
	m, _ := strconv.Atoi(y[1])

	return cmp.Or(cmp.Compare(n, m), cmp.Compare(x[2], y[2]))
}

func stateOf(text string) string {
	word, _, _ := strings.Cut(text, " ")
	word = strings.ToLower(strings.TrimFunc(word, func(r rune) bool { return !unicode.IsLetter(r) }))

	if word == StatePostponed || word == StateClosed {
		return word
	}

	return StateOpen
}

// goalOf is the first sentence after the colon of a goal paragraph; a colon inside parentheses is the qualifier's.
func goalOf(par string) string {
	depth, at := 0, -1

	for i, r := range par {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		case ':':
			if depth <= 0 {
				at = i
			}
		}

		if at >= 0 {
			break
		}
	}

	if at < 0 {
		return ""
	}

	return firstSentence(strings.TrimSpace(par[at+1:]))
}

// firstSentence is text up to its first full stop, without it; a stop before a lowercase letter, as in "e.g. one", ends
// nothing.
func firstSentence(text string) string {
	r := []rune(text)

	for i := range r {
		if !strings.ContainsRune(".!?", r[i]) || i+1 < len(r) && (r[i+1] != ' ' || i+2 < len(r) && unicode.IsLower(r[i+2])) {
			continue
		}

		return strings.TrimSuffix(string(r[:i+1]), ".")
	}

	return text
}

// List reads every agent's plan files by agent and slug, no symlink on the way; none without an agents' folder.
func List(root string) ([]File, error) {
	agents, err := os.ReadDir(filepath.Join(root, sandboxset.AgentsDir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("agent plans: %w", err)
	}

	var out []File

	for _, a := range agents {
		agent := a.Name()
		if !plansDir(root, agent) {
			continue
		}

		files, err := os.ReadDir(filepath.Join(root, sandboxset.PlansDir(agent)))
		if err != nil {
			return nil, fmt.Errorf("plans of %s: %w", agent, err)
		}

		for _, e := range files {
			slug, ok := strings.CutSuffix(e.Name(), ".md")
			if !ok {
				continue
			}

			info, ok := planFile(root, agent, slug)
			if !ok {
				continue
			}

			text, err := os.ReadFile(filepath.Join(root, file(agent, slug)))
			if err != nil {
				return nil, fmt.Errorf("plan %s of %s: %w", slug, agent, err)
			}

			f := Parse(string(text))
			f.Agent, f.Slug, f.Modified = agent, slug, info.ModTime()
			out = append(out, f)
		}
	}

	return out, nil
}
