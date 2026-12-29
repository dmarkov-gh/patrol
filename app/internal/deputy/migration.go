package deputy

import (
	"bytes"
	"path"
	"slices"
	"strings"
)

const (
	migrationsDir = "app/internal/store/migrations/"
	sqlExt        = ".sql"

	whyUnread = "it was not read"
)

// migrationWhy is why a changed file of the migrations is the user's, "" when the deputy may judge it: a new file that only
// adds tables, columns, indexes and journal triggers and names none of the tables an answer or a right is kept in.
func migrationWhy(p string, file *File) string {
	name := p[len(migrationsDir):]

	switch {
	case file == nil:
		return whyUnread
	case strings.Contains(name, "/") || path.Ext(name) != sqlExt || name == sqlExt:
		return "it is no migration"
	case !file.Added || file.Deleted || len(file.Before) > 0:
		return "a stored migration changes"
	}

	low := bytes.ToLower(file.After)

	for _, word := range []string{"deputy_", "instruction", "delivery", "proposal", "approvals", "-- replaces:", "\x00"} {
		if bytes.Contains(low, []byte(word)) {
			return "it names " + strings.TrimSpace(word)
		}
	}

	up, _, _ := strings.Cut(string(file.After), "\n-- +migrate Down")

	statements, ok := splitSQL(up)
	if !ok || len(statements) == 0 {
		return "its SQL does not split into statements"
	}

	var created []string

	for _, s := range statements {
		if !allowed(s, &created) {
			return "its statement `" + opening(s) + "` is not one that only adds"
		}
	}

	return ""
}

// token is one word, quoted name, string or mark of SQL: text lower-cased, a quoted one with its quotes off.
type token struct {
	text   string
	quoted bool // a name in quotes or a string: never a keyword
}

func (t token) is(word string) bool { return !t.quoted && t.text == word }

// anyName stands for one token of any text in a pattern of matches.
const anyName = ""

// matches says the statement opens with the words.
func matches(s []token, words ...string) bool {
	if len(s) < len(words) {
		return false
	}

	for k, w := range words {
		if w != anyName && !s[k].is(w) {
			return false
		}
	}

	return true
}

func opening(s []token) string {
	const shown = 4

	words := make([]string, 0, shown)
	for _, t := range s[:min(len(s), shown)] {
		words = append(words, t.text)
	}

	return strings.Join(words, " ")
}

// allowed says the statement only adds; created collects the tables the file makes, which alone it may fill.
func allowed(s []token, created *[]string) bool {
	const table = 2 // the table's place in CREATE TABLE and INSERT INTO

	switch {
	// `IF NOT EXISTS`, a schema's name and `AS SELECT` put no parenthesis right after the name.
	case matches(s, "create", "table", anyName, "("):
		*created = append(*created, s[table].text)

		return true
	case matches(s, "create", "index"), matches(s, "alter", "table", anyName, "add", "column"):
		return true
	case matches(s, "create", "trigger"):
		return journals(s)
	case matches(s, "insert", "into", anyName, "."):
		return false
	case matches(s, "insert", "into", anyName):
		return slices.Contains(*created, s[table].text)
	}

	return false
}

// journals says every statement of the trigger's body inserts into event and settles no conflict.
func journals(s []token) bool {
	k := slices.IndexFunc(s, func(t token) bool { return t.is("begin") })
	if last := len(s) - 1; k < 0 || k == last || !s[last].is("end") {
		return false
	}

	n := 0

	for part := range split(s[k+1 : len(s)-1]) {
		if len(part) == 0 {
			continue
		}

		if !matches(part, "insert", "into", "event") || matches(part, "insert", "into", "event", ".") ||
			slices.ContainsFunc(part, func(t token) bool { return t.is("conflict") }) {
			return false
		}

		n++
	}

	return n > 0
}

// split yields the runs of tokens between semicolons.
func split(s []token) func(yield func([]token) bool) {
	return func(yield func([]token) bool) {
		for {
			k := slices.IndexFunc(s, func(t token) bool { return t.is(";") })
			if k < 0 {
				yield(s)

				return
			}

			if !yield(s[:k]) {
				return
			}

			s = s[k+1:]
		}
	}
}

// splitSQL splits SQL into statements as SQLite does, a trigger's body kept whole; false for a quote, a comment or a
// trigger left open, or text after the last semicolon.
func splitSQL(text string) ([][]token, bool) {
	tokens, ok := lexSQL(text)
	if !ok {
		return nil, false
	}

	var (
		out  [][]token
		from int
		body bool
		open int // CASE expressions open in a trigger's body
	)

	for k, t := range tokens {
		switch {
		case !body && t.is("begin") && matches(tokens[from:], "create", "trigger"):
			body = true
		case body && t.is("case"):
			open++
		case body && t.is("end") && open > 0:
			open--
		case body && t.is("end"):
			body = false
		case !body && t.is(";"):
			if k > from {
				out = append(out, tokens[from:k])
			}

			from = k + 1
		}
	}

	return out, from == len(tokens)
}

// lexSQL reads the tokens of SQL, its comments left out; false for a quote or a comment left open.
func lexSQL(text string) ([]token, bool) {
	var out []token

	for text != "" {
		c := text[0]

		switch {
		case strings.HasPrefix(text, "--"):
			_, text, _ = strings.Cut(text, "\n")
		case strings.HasPrefix(text, "/*"):
			_, rest, ok := strings.Cut(text[2:], "*/")
			if !ok {
				return nil, false
			}

			text = rest
		case strings.IndexByte("'\"`[", c) >= 0:
			name, rest, ok := quoted(text)
			if !ok {
				return nil, false
			}

			out, text = append(out, token{text: strings.ToLower(name), quoted: true}), rest
		case strings.IndexByte(" \t\r\n\f", c) >= 0:
			text = text[1:]
		case wordByte(c):
			n := 1
			for n < len(text) && wordByte(text[n]) {
				n++
			}

			out, text = append(out, token{text: strings.ToLower(text[:n])}), text[n:]
		default:
			out, text = append(out, token{text: text[:1]}), text[1:]
		}
	}

	return out, true
}

// quoted cuts the quoted name or string text opens with; a doubled quote stands for itself.
func quoted(text string) (name, rest string, ok bool) {
	end := text[0]
	if end == '[' {
		end = ']'
	}

	for k := 1; k < len(text); k++ {
		if text[k] != end {
			continue
		}

		if end != ']' && k+1 < len(text) && text[k+1] == end {
			k++

			continue
		}

		return text[1:k], text[k+1:], true
	}

	return "", "", false
}

func wordByte(c byte) bool {
	return c == '_' || c == '$' || c >= 0x80 || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}
