package features

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type tokenKind int

const (
	tokPunct tokenKind = iota
	tokWord
	tokQuoted
	tokString
)

type token struct {
	kind tokenKind
	text string
}

// is says t is the bare keyword or the punctuation s.
func (t token) is(s string) bool {
	return (t.kind == tokWord || t.kind == tokPunct) && strings.EqualFold(t.text, s)
}

var listEnds = []string{ //nolint:gochecknoglobals // a fixed list
	"where", "group", "order", "limit", "having", "union", "except", "intersect", "returning", "set", "select", "values", ";",
}

// statement is what a query does: the tables it names, unquoted and without their schema, and how it touches them.
type statement struct {
	tables          []string
	writes, deletes bool
	// engine says the query reaches the database engine itself: PRAGMA, ATTACH and the like.
	engine bool
}

type scanner struct {
	statement

	toks []token
	// list says of each open paren level that a comma there starts another table.
	list []bool
	// group is the index of a paren that opens a list of tables.
	group int
	// onNext says the next ON names the table of an index or trigger being created.
	onNext bool
}

func scan(query string) statement {
	s := &scanner{toks: tokens(query), list: []bool{false}, group: -1}

	for i := range s.toks {
		s.verb(i)
		s.step(i)
	}

	return s.statement
}

// verb marks what a bare word at i makes of the statement, wherever it stands.
func (s *scanner) verb(i int) {
	t := s.toks[i]
	if t.kind != tokWord {
		return
	}

	switch strings.ToLower(t.text) {
	case "delete":
		s.writes, s.deletes = true, true
	case "insert", "update", "create", "drop", "alter":
		s.writes = true
	case "replace":
		if !s.at(i + 1).is("(") {
			s.writes = true
		}
	case "pragma", "attach", "detach", "vacuum", "reindex":
		s.engine = true
	}
}

func (s *scanner) at(i int) token {
	if i < 0 || i >= len(s.toks) {
		return token{}
	}

	return s.toks[i]
}

func (s *scanner) step(i int) {
	t, top := s.toks[i], len(s.list)-1

	switch {
	case t.is("("):
		s.list = append(s.list, i == s.group)
		if i == s.group {
			s.source(i + 1)
		}
	case t.is(")"):
		if top > 0 {
			s.list = s.list[:top]
		}
	case t.is(","):
		if s.list[top] {
			s.source(i + 1)
		}
	case t.is("from") && !s.at(i-1).is("distinct"), t.is("join"):
		s.list[top] = true
		s.source(i + 1)
	case t.is("in"):
		if !s.at(i + 1).is("(") {
			s.source(i + 1)
		}
	case s.endsList(i):
		s.list[top] = false
	default:
		s.target(i)
	}
}

func (s *scanner) endsList(i int) bool {
	if s.at(i).is("window") {
		const as, paren = 2, 3 // window NAME AS (

		return s.at(i+as).is("as") && s.at(i+paren).is("(")
	}

	return slices.ContainsFunc(listEnds, s.at(i).is)
}

// target reads the one table a statement keyword at i names.
func (s *scanner) target(i int) {
	t, j := s.at(i), i+1

	switch {
	case t.is("create"):
		s.onNext = s.createsOnTable(j)

		return
	case t.is("on") && s.onNext:
		s.onNext = false
	case t.is("drop") && slices.ContainsFunc([]string{"index", "trigger", "view"}, s.at(j).is):
		j++
		if s.at(j).is("if") {
			return
		}
	case t.is("update"):
		if s.at(j).is("or") {
			j += 2
		}

		if s.at(j).is("set") || s.at(j).is("on") || s.at(j).is("of") {
			return
		}
	case t.is("table"), t.is("exists") && !s.onNext:
		if s.at(j).is("if") {
			j++
			if s.at(j).is("not") {
				j++
			}

			j++
		}
	case !t.is("into") && !t.is("references"):
		return
	}

	if name, _ := s.name(j); name != "" {
		s.tables = append(s.tables, name)
	}
}

// createsOnTable says the CREATE whose words start at i is of an index or a trigger.
func (s *scanner) createsOnTable(i int) bool {
	for s.at(i).is("temp") || s.at(i).is("temporary") || s.at(i).is("unique") {
		i++
	}

	return s.at(i).is("index") || s.at(i).is("trigger")
}

// source reads what a FROM, JOIN, list comma or IN reads at i: a table, a parenthesised list or a table function.
func (s *scanner) source(i int) {
	t := s.at(i)

	switch {
	case t.is("("):
		s.group = i
	case t.is("select"), t.is("values"), t.is("with"):
	default:
		name, next := s.name(i)
		fn := s.at(next).is("(") && (strings.EqualFold(name, "json_each") || strings.EqualFold(name, "json_tree"))

		if name != "" && !fn {
			s.tables = append(s.tables, name)
		}
	}
}

// name reads the table name at i, past a schema; next is the index after it.
func (s *scanner) name(i int) (table string, next int) {
	if s.at(i + 1).is(".") {
		i += len("s.")
	}

	if t := s.at(i); t.kind != tokPunct {
		return t.text, i + 1
	}

	return "", i
}

// tokens splits query into words, quoted names, strings and punctuation, without comments.
func tokens(query string) []token {
	var out []token

	for i := 0; i < len(query); {
		c, size := utf8.DecodeRuneInString(query[i:])
		rest := query[i:]

		switch {
		case unicode.IsSpace(c):
			i += size
		case strings.HasPrefix(rest, "--"):
			i += skipPast(rest, "\n")
		case strings.HasPrefix(rest, "/*"):
			i += len("/*") + skipPast(rest[len("/*"):], "*/")
		case c == '"' || c == '`' || c == '\'' || c == '[':
			t, n := quoted(rest)
			out = append(out, t)
			i += n
		case wordRune(c):
			n := wordLen(rest)
			out = append(out, token{tokWord, rest[:n]})
			i += n
		case c == ':' || c == '@' || c == '$':
			n := size + wordLen(rest[size:])
			out = append(out, token{tokPunct, rest[:n]})
			i += n
		default:
			out = append(out, token{tokPunct, rest[:size]})
			i += size
		}
	}

	return out
}

func wordRune(c rune) bool { return c == '_' || unicode.IsLetter(c) || unicode.IsDigit(c) }

func wordLen(s string) int {
	if n := strings.IndexFunc(s, func(c rune) bool { return !wordRune(c) && c != '$' }); n >= 0 {
		return n
	}

	return len(s)
}

// skipPast is the length of s through the first end, all of s without one.
func skipPast(s, end string) int {
	if n := strings.Index(s, end); n >= 0 {
		return n + len(end)
	}

	return len(s)
}

// quoted reads the quoted name or string s starts with; a doubled closing quote stands for itself, except in brackets.
func quoted(s string) (read token, size int) {
	kind, end := tokQuoted, s[:1]

	switch end {
	case "'":
		kind = tokString
	case "[":
		end = "]"
	}

	var b strings.Builder

	for i := 1; i < len(s); i++ {
		if s[i] != end[0] {
			b.WriteByte(s[i])

			continue
		}

		if end == "]" || i+1 >= len(s) || s[i+1] != end[0] {
			return token{kind, b.String()}, i + 1
		}

		b.WriteByte(s[i])
		i++
	}

	return token{kind, b.String()}, len(s)
}
