// Package perm reads the Edit deny rules of the Claude settings a session runs with and tells which one keeps it from
// writing a path, so the write hook can name the rule and the way around it before Claude Code refuses.
package perm

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Rule is one Edit deny rule and the settings it came from.
type Rule struct {
	Pattern string
	Source  string
	re      *regexp.Regexp
}

// Source is a settings document and the dir its `/path` patterns start from.
type Source struct {
	Name   string
	Anchor string
	Data   []byte
}

// Rules are the deny rules of every source, compiled for one primary working dir and home.
type Rules []Rule

// Compile reads the sources' Edit deny rules; a source that does not parse is skipped, as its own claude would fail on it.
func Compile(sources []Source, cwd, home string) Rules {
	var out Rules

	for _, s := range sources {
		var doc struct {
			Permissions struct {
				Deny []string `json:"deny"`
			} `json:"permissions"`
		}

		if json.Unmarshal(s.Data, &doc) != nil {
			continue
		}

		for _, d := range doc.Permissions.Deny {
			pat, ok := editPattern(d)
			if !ok {
				continue
			}

			if re, err := compile(pat, s.Anchor, cwd, home); err == nil {
				out = append(out, Rule{Pattern: d, Source: s.Name, re: re})
			}
		}
	}

	return out
}

// Deny is the first rule that keeps abs from being written, matched on the path and on what its symlinks resolve to.
func (rs Rules) Deny(abs string) (Rule, bool) {
	paths := []string{filepath.Clean(abs)}
	if resolved, err := resolve(abs); err == nil && resolved != paths[0] {
		paths = append(paths, resolved)
	}

	for _, r := range rs {
		if slices.ContainsFunc(paths, r.re.MatchString) {
			return r, true
		}
	}

	return Rule{}, false
}

// resolve is abs with its symlinks resolved, as far as the path exists.
func resolve(abs string) (string, error) {
	dir, rest := filepath.Clean(abs), ""

	for {
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(resolved, rest), nil
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("resolve %s: no existing parent", abs)
		}

		rest = filepath.Join(filepath.Base(dir), rest)
		dir = parent
	}
}

// editPattern is the path pattern of an Edit rule; Write rules never match, so they are left out.
func editPattern(rule string) (string, bool) {
	inner, ok := strings.CutPrefix(rule, "Edit(")
	if !ok || !strings.HasSuffix(inner, ")") {
		return "", false
	}

	inner = strings.TrimSuffix(inner, ")")

	return inner, inner != ""
}

func compile(pat, anchor, cwd, home string) (*regexp.Regexp, error) {
	re, err := regexp.Compile(Expr(pat, anchor, cwd, home))
	if err != nil {
		return nil, fmt.Errorf("pattern %s: %w", pat, err)
	}

	return re, nil
}

// split anchors a gitignore-style pattern: `//` at /, `~/` at home, `/` at the source's dir, else at cwd, where a
// single name or `name/**` matches at any depth.
func split(pat, anchor, cwd, home string) (base, rest string, anyDepth bool) {
	switch {
	case strings.HasPrefix(pat, "//"):
		return "/", pat[2:], false
	case strings.HasPrefix(pat, "~/"):
		return home, pat[2:], false
	case strings.HasPrefix(pat, "/"):
		return anchor, pat[1:], false
	}

	rest = strings.TrimPrefix(pat, "./")

	return cwd, rest, !strings.Contains(strings.TrimSuffix(rest, "/**"), "/")
}

// Expr is the anchored expression of the paths a rule's pattern covers, each with all under it.
func Expr(pat, anchor, cwd, home string) string {
	base, rest, anyDepth := split(pat, anchor, cwd, home)

	expr := "^" + regexp.QuoteMeta(strings.TrimSuffix(filepath.Clean(base), "/")) + "/"
	if anyDepth {
		expr += "(.*/)?"
	}

	return expr + glob(strings.TrimSuffix(rest, "/")) + "(/.*)?$"
}

// Literal is the one path a rule's pattern covers with all under it; ok is false for a pattern that covers more.
func Literal(pat, anchor, cwd, home string) (path string, ok bool) {
	base, rest, anyDepth := split(pat, anchor, cwd, home)
	rest = strings.TrimSuffix(rest, "/**")

	if anyDepth || strings.ContainsAny(rest, "*?") {
		return "", false
	}

	return filepath.Join(base, rest), true
}

func glob(pat string) string {
	var b strings.Builder

	for i := 0; i < len(pat); i++ {
		switch c := pat[i]; {
		case strings.HasPrefix(pat[i:], "**/"):
			b.WriteString("(.*/)?")

			i += 2
		case strings.HasPrefix(pat[i:], "**"):
			b.WriteString(".*")

			i++
		case c == '*':
			b.WriteString("[^/]*")
		case c == '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}

	return b.String()
}

// File is a settings file as a Source; a missing one is no source.
func File(name, path, anchor string) (Source, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Source{}, false
	}

	return Source{Name: name, Anchor: anchor, Data: data}, true
}
