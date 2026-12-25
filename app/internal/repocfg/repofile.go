package repocfg

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// CheckJSON in an entry's checks is patrol's own JSON syntax check of the files the branch changed.
const CheckJSON = "patrol:json"

// CheckNone in an entry's checks says the repo has no local checks; only `git diff --check` runs.
const CheckNone = "patrol:none"

// CheckRunPrefix starts a checks entry that is a command, run without a shell in the worktree.
const CheckRunPrefix = "run:"

// RunCommand is the argv of a `run:COMMAND` checks entry; false for any other entry or an empty command.
func RunCommand(t string) ([]string, bool) {
	rest, ok := strings.CutPrefix(t, CheckRunPrefix)
	if !ok {
		return nil, false
	}

	argv := strings.Fields(rest)

	return argv, len(argv) > 0
}

// EntriesFile is the file of repo descriptions under local/.
const EntriesFile = "repositories.yaml"

// The plan refs of the issues the repos job files; a ref's second word is the repo.
const (
	RefBootstrap = "repos:bootstrap"
	RefNew       = "repos:new"
	RefGone      = "repos:gone"
	RefAnalyze   = "repos:analyze"
)

// Kinds of repo an entry may name.
const (
	KindWork     = "work"
	KindPersonal = "personal"
)

type (
	// Entries maps a repo's path under the repos dir to its description; an entry, even an empty one, registers the repo.
	Entries map[string]Entry

	// Entry describes one repo: what it is for, whose it is, what it needs and what is not allowed there.
	Entry struct {
		Description string   `json:"description,omitempty" yaml:"description,omitempty"`
		Kind        string   `json:"kind,omitempty"        yaml:"kind,omitempty"`
		Tags        []string `json:"tags,omitempty"        yaml:"tags,omitempty"`
		Depends     []string `json:"depends,omitempty"     yaml:"depends,omitempty"`
		Limits      []string `json:"limits,omitempty"      yaml:"limits,omitempty"`
		Notes       string   `json:"notes,omitempty"       yaml:"notes,omitempty"`
		// CIOptional: the repo's MRs may get no pipeline.
		CIOptional bool `json:"ci_optional,omitempty" yaml:"ci_optional,omitempty"`
		// NoReview: the repo's MRs go without reviewer and approval.
		NoReview bool `json:"no_review,omitempty" yaml:"no_review,omitempty"`
		// NoRebase: patrol never rebases the repo's MRs on its own.
		NoRebase bool `json:"no_rebase,omitempty" yaml:"no_rebase,omitempty"`
		// Checks are make targets, `run:COMMAND` entries and CheckNone a part's checks step takes when the repo's CLAUDE.md
		// names none, and CheckJSON, which it runs whatever CLAUDE.md names.
		Checks []string `json:"checks,omitempty" yaml:"checks,omitempty"`
	}

	// Merged is an entry with the repo's patrol settings from config `repositories`; Settings is nil without any.
	Merged struct {
		Entry `yaml:",inline"`

		Settings *Repo `json:"settings,omitempty" yaml:"settings,omitempty"`
	}
)

// LoadEntries reads the entries file; a missing file gives no entries.
func LoadEntries(file string) (Entries, error) {
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return Entries{}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrConfig, err)
	}

	return ParseEntries(data)
}

// ParseEntries decodes and validates the entries file's content; empty data gives no entries.
func ParseEntries(data []byte) (Entries, error) {
	var e Entries

	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)

	if err := dec.Decode(&e); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: %s: %w", ErrConfig, EntriesFile, err)
	}

	if verr := e.Validate(); verr != nil {
		return nil, verr
	}

	return e, nil
}

// SetChecks replaces the checks of the entry for repo in the entries file's content, leaving every other entry, field
// and comment; the result is returned only when ParseEntries accepts it.
func SetChecks(data []byte, repo string, checks []string) ([]byte, error) {
	if len(checks) == 0 {
		return nil, fmt.Errorf("%w: %s: checks is empty", ErrConfig, EntriesFile)
	}

	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrConfig, EntriesFile, err)
	}

	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%w: %s has no entries", ErrConfig, EntriesFile)
	}

	top := doc.Content[0]

	i := entryIndex(top, repo)
	if i < 0 {
		return nil, fmt.Errorf("%w: %s: %s has no entry", ErrConfig, EntriesFile, repo)
	}

	lines := strings.Split(string(data), "\n")

	entryEnd := len(lines)
	if i+2 < len(top.Content) {
		entryEnd = top.Content[i+2].Line - 1
	}

	from, to, indent, err := checksSpan(lines, top.Content[i], top.Content[i+1], entryEnd)
	if err != nil {
		return nil, err
	}

	block := []string{indent + "checks:"}

	for _, c := range checks {
		item, merr := yaml.Marshal(c)
		if merr != nil {
			return nil, fmt.Errorf("%w: %s: %w", ErrConfig, EntriesFile, merr)
		}

		block = append(block, indent+"  - "+strings.TrimSuffix(string(item), "\n"))
	}

	out := slices.Concat(lines[:from], block, lines[to:])
	res := []byte(strings.Join(out, "\n"))

	if _, err := ParseEntries(res); err != nil {
		return nil, err
	}

	return res, nil
}

// entryIndex is the index in the top mapping m of the key for repo, -1 when none.
func entryIndex(m *yaml.Node, repo string) int {
	repo = path.Clean(repo)

	for i := 0; i+1 < len(m.Content); i += 2 {
		if path.Clean(m.Content[i].Value) == repo {
			return i
		}
	}

	return -1
}

// checksSpan is the lines[from:to] the checks block replaces (empty when the entry has none: the block goes in at from)
// and the indent of the entry's fields; entryEnd is the line index where the next entry starts.
func checksSpan(lines []string, key, entry *yaml.Node, entryEnd int) (from, to int, indent string, err error) {
	switch {
	case entry.Kind == yaml.ScalarNode && entry.Value == "":
		return key.Line, key.Line, "  ", nil
	case entry.Kind != yaml.MappingNode || entry.Style&yaml.FlowStyle != 0:
		return 0, 0, "", fmt.Errorf("%w: %s: %s is not a block mapping", ErrConfig, EntriesFile, key.Value)
	}

	indent = strings.Repeat(" ", entry.Content[0].Column-1)

	for j := 0; j+1 < len(entry.Content); j += 2 {
		if entry.Content[j].Value != "checks" {
			continue
		}

		fieldEnd := entryEnd
		if j+2 < len(entry.Content) {
			fieldEnd = entry.Content[j+2].Line - 1
		}

		from = entry.Content[j].Line - 1

		return from, trimTail(lines, from+1, fieldEnd), indent, nil
	}

	at := trimTail(lines, key.Line, entryEnd)

	return at, at, indent, nil
}

// trimTail is end moved back over the blank and comment lines of lines[start:end], which belong to what follows.
func trimTail(lines []string, start, end int) int {
	for end > start {
		if s := strings.TrimSpace(lines[end-1]); s != "" && !strings.HasPrefix(s, "#") {
			break
		}

		end--
	}

	return end
}

// badCheck reports a checks entry that is no plain target name, CheckJSON, CheckNone or `run:COMMAND`.
func badCheck(t string) bool {
	if _, ok := RunCommand(t); ok {
		return false
	}

	return t != CheckJSON && t != CheckNone && !PlainTarget(t)
}

// Validate refuses a key outside the repos dir, a kind other than work or personal and a check of no allowed form.
func (e Entries) Validate() error {
	for repo := range e {
		en := e[repo]

		if !filepath.IsLocal(repo) {
			return fmt.Errorf("%w: %s: %s is not a path under the repos dir", ErrConfig, EntriesFile, repo)
		}

		if !slices.Contains([]string{"", KindWork, KindPersonal}, en.Kind) {
			return fmt.Errorf("%w: %s: %s: kind %q is neither %s nor %s", ErrConfig, EntriesFile, repo, en.Kind, KindWork, KindPersonal)
		}

		if i := slices.IndexFunc(en.Checks, badCheck); i >= 0 {
			return fmt.Errorf("%w: %s: %s: checks: %q is none of a plain target name, %q, %q or \"run:COMMAND\"",
				ErrConfig, EntriesFile, repo, en.Checks[i], CheckJSON, CheckNone)
		}
	}

	return nil
}

// Problems lists each depends key that names no entry, sorted.
func (e Entries) Problems() []string {
	var out []string

	for repo := range e {
		for _, dep := range e[repo].Depends {
			if _, ok := e.Of(dep); !ok {
				out = append(out, fmt.Sprintf("%s depends on %s, which has no entry", repo, dep))
			}
		}
	}

	slices.Sort(out)

	return out
}

// Of is the entry of the repo at path repo under the repos dir.
func (e Entries) Of(repo string) (Entry, bool) {
	repo = path.Clean(repo)

	for k := range e {
		if path.Clean(k) == repo {
			return e[k], true
		}
	}

	return Entry{}, false
}

// Merged joins the entry of repo with that repo's settings in c.
func (e Entries) Merged(repo string, c Config) Merged {
	en, _ := e.Of(repo)
	m := Merged{Entry: en}

	repo = path.Clean(repo)

	for k := range c {
		if path.Clean(k) == repo {
			r := c[k]
			m.Settings = &r

			break
		}
	}

	return m
}
