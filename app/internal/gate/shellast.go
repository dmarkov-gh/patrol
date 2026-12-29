package gate

import (
	"cmp"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

const (
	devNull = "/dev/null"
	pathVar = "PATH"

	readBuiltin = "read"
)

// zshWords change what the next word means in zsh only, so a call starting with one is not followed.
func zshWords() []string {
	return []string{"nocorrect", "repeat", "foreach", "end", "always", "-", "nomatch"}
}

// split parses the call with mvdan's bash parser, its zsh one when only that takes it; Complex marks any node it does
// not follow and a text zsh parses differently from bash.
func split(s string) call {
	return splitDepth(s, 0)
}

// LiteralCalls are the words of each simple command of s whose words are all literal, in order; a command with an
// assignment, a redirect-only command or a word that expands is left out, and nil is returned for a call split cannot follow.
func LiteralCalls(s string) [][]string {
	c := split(s)
	if c.Complex {
		return nil
	}

	var out [][]string

	for _, cmd := range c.Cmds {
		if len(cmd.Words) == 0 || cmd.Assigns || slices.ContainsFunc(cmd.Words, func(w word) bool { return w.Expands || w.Glob }) {
			continue
		}

		words := make([]string, len(cmd.Words))
		for i, w := range cmd.Words {
			words[i] = w.Text
		}

		out = append(out, words)
	}

	return out
}

// PlainCalls are the words of every command of s, nil unless all are literal and only chained, with no assignment,
// redirect, pipe, background or substitution.
func PlainCalls(s string) [][]string {
	c := split(s)
	calls := LiteralCalls(s)

	if len(calls) != len(c.Cmds) || len(c.Subs) > 0 || c.Group || c.Loop || c.Background || c.AnyRedirect || c.HiddenSub ||
		slices.ContainsFunc(c.Cmds, func(sc command) bool { return sc.Redir || !chainSep(sc.Sep) }) {
		return nil
	}

	return calls
}

type astSplit struct {
	src        string
	c          call
	depth      int
	piped      bool            // the command being read writes to a pipe
	cuts       [][2]int        // the data heredoc bodies, left out of call.Text
	bodies     []heredocText   // to split once their command is in
	extra      []word          // the substitution words of the last argument read
	shell      bool            // a word of a command names a shell
	bodyUnread bool            // a heredoc body has CrudeUnread
	redefined  map[string]bool // names a function or alias took so far
	rebound    bool            // exec redirect, expanding alias, eval, source or PATH change so far
	sunk       bool            // in a function body or a statement redirected to a process substitution
}

type heredocText struct{ text, reader string }

func parseAST(s string, lang syntax.LangVariant) (*syntax.File, error) {
	return syntax.NewParser(syntax.Variant(lang)).Parse(strings.NewReader(s), "") //nolint:wrapcheck // only err != nil is read
}

func splitDepth(s string, depth int) call { //nolint:gocyclo,gocognit // one pass over the parse
	control := strings.ContainsFunc(s, func(r rune) bool { return r < ' ' && r != '\t' && r != '\n' || r == 0x7f })

	f, err := parseAST(s, syntax.LangBash)
	z, zerr := parseAST(s, syntax.LangZsh)

	if err != nil && zerr == nil {
		f, err = z, nil
	}

	if err != nil || control || unclosedHeredoc(f) || groupedSub(f) {
		return crudeSplit(s) // zsh runs an unterminated heredoc, and mvdan may refuse what zsh takes
	}

	a := &astSplit{src: s, depth: depth}

	if zerr != nil || render(z) != render(f) {
		a.c.Complex = true
	}

	a.list(f.Stmts, "")
	a.c.CrudeUnread = a.shell && a.bodyUnread // `cat <<E | sh` names the shell after the body
	a.c.DashDup = a.c.DashDup || dashDup(f)
	a.c.NulEscape = a.c.NulEscape || nulEscapes(f)
	a.c.NamesTmpdir = a.c.NamesTmpdir || a.treeNamesTmpdir(f) || zerr == nil && a.treeNamesTmpdir(z) || cmdsNameTmpdir(a.c.Cmds)
	a.c.HiddenSub, a.c.ArithAssign = a.arithFlags(f)

	if zerr == nil {
		h, as := a.arithFlags(z)
		a.c.HiddenSub, a.c.ArithAssign = a.c.HiddenSub || h, a.c.ArithAssign || as
	}

	for _, cmd := range a.c.Cmds {
		if len(cmd.Words) > 0 && (keywords()[cmd.Words[0].Text] || slices.Contains(zshWords(), cmd.Words[0].Text)) {
			a.c.Complex = true
		}
	}

	a.c.Text = a.text()

	if joined := strings.ReplaceAll(s, "\\\n", ""); joined != s && depth < maxHeredocDepth {
		// bash joins `"$\` newline `(` into a substitution; mvdan does not
		j := splitDepth(joined, depth+1)
		a.c.DashDup = a.c.DashDup || j.DashDup
		a.c.NulEscape = a.c.NulEscape || j.NulEscape
		a.c.NamesTmpdir = a.c.NamesTmpdir || j.NamesTmpdir
		a.c.HiddenSub = a.c.HiddenSub || j.HiddenSub
		a.c.ArithAssign = a.c.ArithAssign || j.ArithAssign

		if len(j.Subs) != len(a.c.Subs) || len(j.Cmds) != len(a.c.Cmds) {
			a.merge(&j, "")
			a.c.CrudeUnread = a.c.CrudeUnread || j.CrudeUnread
		}
	}

	return a.c
}

// unclosedHeredoc: some heredoc of f ends at EOF or a backquote, so its Hdoc has no delimiter line.
func unclosedHeredoc(f *syntax.File) (found bool) {
	syntax.Walk(f, func(n syntax.Node) bool {
		r, ok := n.(*syntax.Redirect)
		found = found || ok && (r.Op == syntax.Hdoc || r.Op == syntax.DashHdoc) && !r.ClosePos.IsValid()

		return true
	})

	return found
}

// groupedSub: some zsh `(…)` group or extended glob, which mvdan keeps as one literal, may hide a substitution.
func groupedSub(f *syntax.File) (found bool) {
	var skip *syntax.Word

	syntax.Walk(f, func(n syntax.Node) bool {
		switch n := n.(type) {
		case *syntax.Redirect:
			if n.Hdoc != nil {
				skip = n.Hdoc // a heredoc body is text
			}
		case *syntax.Word:
			found = found || n != skip && slices.ContainsFunc(n.Parts, partHidesSub)
		}

		return true
	})

	return found
}

// partHidesSub: p is a group or glob literal holding a substitution, or a quote its closing paren cut.
func partHidesSub(p syntax.WordPart) bool {
	var s string

	switch p := p.(type) {
	case *syntax.Lit:
		if !strings.HasPrefix(p.Value, "(") {
			return false
		}

		s = p.Value
	case *syntax.ExtGlob:
		s = p.Pattern.Value
	default:
		return false
	}

	return holdsSub(s) || strings.Contains(s, "<(") || strings.Contains(s, ">(") || openQuote(s)
}

// openQuote: s ends inside a quote or on a lone backslash.
func openQuote(s string) bool {
	var (
		quote byte
		ansi  bool // the quote is $'…'
	)

	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\\' && (quote != '\'' || ansi):
			if i+1 == len(s) {
				return true
			}

			i++
		case quote != 0:
			if c == quote {
				quote, ansi = 0, false
			}
		case c == '$' && i+1 < len(s) && (s[i+1] == '$' || s[i+1] == '\''):
			i++

			if s[i] == '\'' {
				quote, ansi = '\'', true
			}
		case c == '\'' || c == '"':
			quote = c
		}
	}

	return quote != 0
}

func (a *astSplit) text() string {
	var b strings.Builder

	at := 0
	for _, c := range a.cuts {
		b.WriteString(a.src[at:c[0]])
		at = c[1]
	}

	b.WriteString(a.src[at:])

	return b.String()
}

// merge adds b's commands, read only for the denies, after a's; it makes the call Complex. reader is that of the
// heredoc b is the body of, "" when b is none.
func (a *astSplit) merge(b *call, reader string) {
	for i := range b.Cmds {
		if doc := cmp.Or(reader, b.CmdDocs[i]); doc != "" {
			if a.c.CmdDocs == nil {
				a.c.CmdDocs = map[int]string{}
			}

			a.c.CmdDocs[len(a.c.Cmds)+i] = doc
		}
	}

	for _, sub := range b.Subs {
		if doc := cmp.Or(reader, b.SubDocs[sub]); doc != "" {
			if a.c.SubDocs == nil {
				a.c.SubDocs = map[string]string{}
			}

			a.c.SubDocs[sub] = doc
		}
	}

	if len(b.Cmds) > 0 {
		b.Cmds[0].Sep = "\n"
	}

	for _, t := range b.Targets {
		t.Owner += len(a.c.Cmds)
		a.c.Targets = append(a.c.Targets, t)
	}

	a.c.Cmds = append(a.c.Cmds, b.Cmds...)
	a.c.Subs = append(a.c.Subs, b.Subs...)
	a.c.Complex = true
	a.c.Coprocs = append(a.c.Coprocs, b.Coprocs...)

	for _, f := range [][2]*bool{
		{&a.c.Redirect, &b.Redirect}, {&a.c.AnyRedirect, &b.AnyRedirect}, {&a.c.Background, &b.Background},
		{&a.c.DashDup, &b.DashDup}, {&a.c.NulEscape, &b.NulEscape}, {&a.c.NamesTmpdir, &b.NamesTmpdir},
		{&a.c.HiddenSub, &b.HiddenSub}, {&a.c.ArithAssign, &b.ArithAssign}, {&a.c.Loop, &b.Loop},
	} {
		*f[0] = *f[0] || *f[1]
	}
}

// namesTmpdir: s holds the identifier TMPDIR other than as $TMPDIR or ${TMPDIR}.
func namesTmpdir(s string) bool {
	for from := 0; ; {
		i := strings.Index(s[from:], tmpdirVar)
		if i < 0 {
			return false
		}

		before := s[:from+i]
		from += i + len(tmpdirVar)
		after := s[from:]

		if before != "" && isNameByte(before[len(before)-1]) || after != "" && isNameByte(after[0]) {
			continue
		}

		if !strings.HasSuffix(before, "$") && (!strings.HasSuffix(before, "${") || !strings.HasPrefix(after, "}")) {
			return true
		}
	}
}

func isNameByte(c byte) bool { return c == '_' || isAlnum(c) }

// cmdsNameTmpdir is namesTmpdir over the unquoted texts of cmds, the words of a literal search without `--pre` aside.
func cmdsNameTmpdir(cmds []command) bool {
	return slices.ContainsFunc(cmds, func(sc command) bool {
		if slices.ContainsFunc(sc.Vars, namesTmpdir) {
			return true
		}

		search, pre := searchCall(sc.Words)

		return (!search || pre) && slices.ContainsFunc(sc.Words, func(w word) bool { return namesTmpdir(w.Text) })
	})
}

// treeNamesTmpdir is namesTmpdir over the literals of f, heredoc bodies and searchArgs aside.
func (a *astSplit) treeNamesTmpdir(f *syntax.File) (found bool) {
	skip := map[syntax.Node]bool{}

	syntax.Walk(f, func(n syntax.Node) bool {
		if skip[n] {
			return false
		}

		switch n := n.(type) {
		case *syntax.Redirect:
			if n.Hdoc != nil {
				skip[n.Hdoc] = true
			}
		case *syntax.CallExpr:
			for _, arg := range a.searchArgs(n) {
				skip[arg] = true
			}
		case *syntax.ParamExp:
			return !bareParam(n)
		case *syntax.Lit:
			found = found || namesTmpdir(n.Value)
		case *syntax.SglQuoted:
			found = found || namesTmpdir(n.Value)
		}

		return true
	})

	return found
}

// searchArgs are the arguments made of literal and quoted parts only in a literal search without `--pre`.
func (a *astSplit) searchArgs(n *syntax.CallExpr) []*syntax.Word {
	if len(n.Args) == 0 || !literalWord(n.Args[0]) {
		return nil
	}

	flat := func(w *syntax.Word) word { return (&astSplit{src: a.src, depth: a.depth}).word(w) }

	words := []word{flat(n.Args[0])}
	if search, _ := searchCall(words); !search {
		return nil
	}

	for _, arg := range n.Args[1:] {
		words = append(words, flat(arg))
	}

	if _, pre := searchCall(words); pre {
		return nil
	}

	return slices.DeleteFunc(slices.Clone(n.Args), func(w *syntax.Word) bool { return !literalWord(w) })
}

// literalWord: w holds no expansion.
func literalWord(w *syntax.Word) bool {
	expansion := func(p syntax.WordPart) bool {
		switch p.(type) {
		case *syntax.Lit, *syntax.SglQuoted:
			return false
		}

		return true
	}

	return !slices.ContainsFunc(w.Parts, func(p syntax.WordPart) bool {
		if q, ok := p.(*syntax.DblQuoted); ok {
			return slices.ContainsFunc(q.Parts, expansion)
		}

		return expansion(p)
	})
}

// bareParam: pe is $name or ${name} with no operator.
func bareParam(pe *syntax.ParamExp) bool {
	return pe.Param != nil && pe.Flags == nil && !pe.Excl && !pe.Length && !pe.Width && !pe.IsSet &&
		pe.Split == syntax.OptUnset && pe.GlobSubst == syntax.OptUnset && pe.RcExpand == syntax.OptUnset &&
		pe.NestedParam == nil && pe.Index == nil && len(pe.Modifiers) == 0 && pe.Slice == nil && pe.Repl == nil &&
		pe.Names == 0 && pe.Exp == nil
}

// nulEscapes: some $'…', in any word, holds an escape that is or may be a NUL, where zsh cuts more than bash does.
func nulEscapes(f *syntax.File) (found bool) {
	syntax.Walk(f, func(n syntax.Node) bool {
		q, ok := n.(*syntax.SglQuoted)
		found = found || ok && q.Dollar && nulEscape(q.Value)

		return true
	})

	return found
}

// nulEscape: v holds an escape that decodes to NUL, or an unread one that may.
func nulEscape(v string) bool {
	for i := 0; i < len(v); i++ {
		if v[i] != '\\' || i+1 == len(v) {
			continue
		}

		i++

		if v[i] == '\'' || v[i] == '\\' {
			continue
		}

		text, size, ok := ansiEscape(v[i:])

		switch {
		case ok && text == "\x00" || !ok && strings.IndexByte("cCxuU", v[i]) >= 0:
			return true
		case ok:
			i += size - 1
		}
	}

	return false
}

// dashDup: some `>&` or `<&`, in a substitution too, takes an unquoted `-word`. zsh writes a file of that name, bash
// closes the descriptor and passes the word on as an argument.
func dashDup(f *syntax.File) (found bool) {
	syntax.Walk(f, func(n syntax.Node) bool {
		r, ok := n.(*syntax.Redirect)
		if !ok || r.Op != syntax.DplIn && r.Op != syntax.DplOut {
			return true
		}

		l, ok := r.Word.Parts[0].(*syntax.Lit)
		found = found || ok && strings.HasPrefix(l.Value, "-") && (len(r.Word.Parts) > 1 || l.Value != "-")

		return true
	})

	return found
}

// crudeSplit reads a text no parser takes as words between operators, quotes dropped, so its denied commands still show.
func crudeSplit(s string) call {
	redirect := strings.ContainsAny(s, "<>")

	c := call{Complex: true, Text: s, AnyRedirect: redirect, CrudeUnread: strings.ContainsAny(s, "<>(){}`")}
	// quote state desyncs in a text no parser takes, so it is not tracked
	body := strings.TrimRight(s, " \t\r\n")
	c.CrudeUnread = c.CrudeUnread || strings.ContainsAny(body, `'"\`) && strings.ContainsAny(body, ";|&\n")

	if strings.Contains(s, ">") {
		c.Redirect = true
		c.Targets = []word{{Text: "$unparsed", Expands: true}}
	}

	c.NulEscape = strings.Contains(s, "$'") && nulEscape(s)
	c.HiddenSub = subscriptSubRE.MatchString(s)
	quoted := strings.ContainsAny(s, `'"\`)
	unquote := strings.NewReplacer(`'`, "", `"`, "", `\`, "")
	c.NamesTmpdir = namesTmpdir(s) || namesTmpdir(unquote.Replace(s))
	sep := ""

	for _, seg := range strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune("\n;&|()<>{}`", r) }) {
		var cmd command

		for f := range strings.FieldsSeq(unquote.Replace(seg)) {
			fake := quoted && strings.Contains(f, "$")
			cmd.Words = append(cmd.Words, word{Text: f, Expands: strings.ContainsAny(f, "$*?[~"), FakeVar: fake})
		}

		if len(cmd.Words) > 0 {
			cmd.Sep, sep = sep, ";"
			c.Cmds = append(c.Cmds, cmd)
		}
	}

	return c
}

func render(n syntax.Node) string {
	var b strings.Builder
	if err := syntax.NewPrinter().Print(&b, n); err != nil {
		return "\x00" + err.Error()
	}

	return b.String()
}

// list emits stmts; first is the separator before the first one.
func (a *astSplit) list(stmts []*syntax.Stmt, first string) {
	for i, st := range stmts {
		sep := first

		if i > 0 {
			sep = ";"
			prev := stmts[i-1]

			switch {
			case st.Pos().Line() > prev.End().Line():
				sep = "\n"
			case prev.Background:
				sep = "&"
			}
		}

		a.stmt(st, sep)
	}
}

func (a *astSplit) stmt(st *syntax.Stmt, sep string) {
	if st.Negated || st.Coprocess || st.Disown {
		a.c.Complex = true
	}

	if st.Background {
		a.c.Background = true
	}

	sunk := a.sunk
	a.sunk = sunk || slices.ContainsFunc(st.Redirs, toProcSubst)

	switch n := st.Cmd.(type) {
	case nil:
		a.c.Complex = true // zsh runs NULLCMD for a bare redirect

		a.compound(st, sep, nil)
	case *syntax.CallExpr:
		a.callExpr(n, st.Redirs, sep)
	default:
		a.compound(st, sep, n)
	}

	a.sunk = sunk
	bodies := a.bodies
	a.bodies = nil

	for _, body := range bodies {
		b := splitDepth(body.text, a.depth+1)
		a.merge(&b, body.reader)
		a.bodyUnread = a.bodyUnread || b.CrudeUnread
	}
}

func toProcSubst(r *syntax.Redirect) (found bool) {
	if r.Word == nil {
		return false
	}

	syntax.Walk(r.Word, func(n syntax.Node) bool {
		_, ok := n.(*syntax.ProcSubst)
		found = found || ok

		return true
	})

	return found
}

// compound emits the commands inside a non-simple command; its redirects attach to the first of them.
func (a *astSplit) compound(st *syntax.Stmt, sep string, n syntax.Command) { //nolint:funlen,gocyclo // one case per node type
	first := len(a.c.Cmds)

	switch n := n.(type) {
	case nil:
	case *syntax.BinaryCmd:
		op := n.Op.String()
		if op == "|&" {
			op = "|"
		}

		piped := a.piped
		a.piped = piped || op == "|"
		a.stmt(n.X, sep)
		a.piped = piped
		a.stmt(n.Y, op)
	case *syntax.Subshell:
		a.c.Complex, a.c.Group = true, true
		a.list(n.Stmts, sep)
	case *syntax.Block:
		a.c.Complex, a.c.Group = true, true
		a.list(n.Stmts, sep)
	case *syntax.IfClause:
		a.ifClause(n, sep)
	case *syntax.WhileClause:
		a.c.Complex, a.c.Loop = true, true
		a.list(n.Cond, sep)
		a.list(n.Do, ";")
	case *syntax.ForClause:
		a.c.Complex, a.c.Loop = true, true
		a.scan(n.Loop)

		if it, ok := n.Loop.(*syntax.WordIter); ok {
			sep = a.forHeads(it, n.Select, sep)
		}

		a.list(n.Do, sep)
	case *syntax.RepeatClause:
		a.c.Complex, a.c.Loop = true, true
		a.scan(n.Count)
		a.list(n.Do, sep)
	case *syntax.TryClause:
		a.c.Complex, a.c.Group = true, true
		a.list(n.Try.Stmts, sep)
		a.list(n.Always.Stmts, ";")
	case *syntax.CaseClause:
		a.c.Complex = true
		a.scan(n.Word)

		for _, it := range n.Items {
			for _, p := range it.Patterns {
				a.scan(p)
			}

			a.list(it.Stmts, sep)
		}
	case *syntax.FuncDecl:
		a.c.Complex = true

		for _, name := range append(n.Names, n.Name) {
			if name != nil {
				a.redefine(strings.ReplaceAll(name.Value, `\`, ""))
			}
		}

		sunk := a.sunk
		a.sunk = true
		a.stmt(n.Body, sep)
		a.sunk = sunk

		for _, w := range n.Args {
			a.scan(w)
		}
	case *syntax.TimeClause:
		a.c.Complex = true

		if n.Stmt != nil {
			a.stmt(n.Stmt, sep)
		}
	case *syntax.CoprocClause:
		a.c.Complex = true

		if n.Name != nil {
			a.c.Coprocs = append(a.c.Coprocs, a.word(n.Name))
		}

		a.stmt(n.Stmt, sep)
	case *syntax.DeclClause:
		a.declClause(n, sep)
	default:
		a.c.Complex = true
		a.scan(n)
	}

	if len(st.Redirs) == 0 {
		return
	}

	owner := first
	if first >= len(a.c.Cmds) {
		owner = len(a.c.Cmds)
		a.c.Cmds = append(a.c.Cmds, command{Sep: sep})
	}

	a.c.Cmds[owner].Redir = true

	if a.redirs(st.Redirs, owner, nil) {
		a.c.Cmds[owner].Redirects = true
	}
}

// forHeads adds one head command per loop name, zsh's `for a b in` having several, and returns the body's separator.
func (a *astSplit) forHeads(it *syntax.WordIter, sel bool, sep string) string {
	names := it.Names
	if it.Name != nil {
		names = []*syntax.Lit{it.Name}
	}

	items := make([]word, len(it.Items))
	for i, w := range it.Items {
		items[i] = a.word(w)
	}

	verb := wordFor
	if sel {
		verb = wordSelect
	}

	for _, name := range names {
		a.rebound = a.rebound || isPathName(name.Value)
		words := append([]word{{Text: verb}, {Text: name.Value}}, items...)
		a.c.Cmds = append(a.c.Cmds, command{Sep: sep, Words: words})
		sep = ";"
	}

	return sep
}

func (a *astSplit) ifClause(n *syntax.IfClause, sep string) {
	a.c.Complex = true
	a.list(n.Cond, sep)
	a.list(n.Then, ";")

	if n.Else != nil {
		a.ifClause(n.Else, ";")
	}
}

func (a *astSplit) declClause(n *syntax.DeclClause, sep string) {
	a.c.Complex = true

	cmd := command{Sep: sep, Words: []word{{Text: n.Variant.Value}}}
	a.assigns(&cmd, n.Assigns)

	for _, as := range n.Args {
		if as.Name == nil && as.Value != nil && literalWord(as.Value) {
			cmd.Words = append(cmd.Words, a.word(as.Value)) // an option or a quoted operand

			continue
		}

		w, text := a.assign(as)
		if as.Naked && as.Value == nil && as.Name == nil {
			cmd.Words = append(cmd.Words, w)

			continue
		}

		cmd.Words = append(cmd.Words, word{Text: text, Expands: w.Expands, FakeVar: w.FakeVar})
	}

	a.rebinds(cmd.Words, cmd.Vars, false)
	a.c.Cmds = append(a.c.Cmds, cmd)
}

func (a *astSplit) callExpr(n *syntax.CallExpr, redirs []*syntax.Redirect, sep string) {
	cmd := command{Sep: sep, Redir: len(redirs) > 0}

	a.assigns(&cmd, n.Assigns)

	for i, arg := range n.Args {
		a.extra = nil

		w := a.word(arg)
		if i == 0 && strings.HasPrefix(w.Text, "=") && len(w.Text) > 1 {
			a.c.Complex = true // zsh's =cmd
		}

		cmd.Words = append(cmd.Words, w)
		cmd.Words = append(cmd.Words, a.extra...)
	}

	a.shell = a.shell || slices.ContainsFunc(cmd.Words, func(w word) bool {
		return slices.Contains(shellNames(), filepath.Base(w.Text))
	})

	if len(n.Args) == 0 && len(redirs) > 0 {
		a.c.Complex = true // zsh runs NULLCMD for a bare redirect
	}

	owner := len(a.c.Cmds) // a process substitution in the words came first

	if a.redirs(redirs, owner, &cmd) {
		cmd.Redirects = true
	}

	a.rebinds(cmd.Words, cmd.Vars, len(redirs) > 0)

	if len(cmd.Words) > 0 || cmd.Assigns || cmd.Redirects {
		a.c.Cmds = append(a.c.Cmds, cmd)
	}
}

// rebinds records what stops a later heredoc from being data: an alias, an exec with a redirect, eval, source or a
// PATH change.
func (a *astSplit) rebinds(ws []word, vars []string, redirected bool) {
	for len(ws) > 0 && (ws[0].Text == wordCmd || ws[0].Text == wordBuiltin) {
		ws = ws[1:]
		for len(ws) > 0 && strings.HasPrefix(ws[0].Text, "-") {
			ws = ws[1:]
		}
	}

	if len(ws) == 0 {
		a.rebound = a.rebound || slices.ContainsFunc(vars, setsPath)

		return
	}

	switch ws[0].Text {
	case wordEval, "source", ".":
		a.rebound = true
	case wordExport, wordTypeset, wordDecl, wordRO, wordLocal:
		a.rebound = a.rebound || slices.ContainsFunc(ws[1:], func(w word) bool { return setsPath(w.Text) })
	case readBuiltin, wordPrintf:
		a.rebound = a.rebound || readsIntoPath(ws)
	case wordExec:
		a.rebound = a.rebound || redirected
	case wordAlias:
		for _, w := range ws[1:] {
			if w.Expands {
				a.rebound = true
			} else if name, _, ok := strings.Cut(w.Text, "="); ok {
				a.redefine(name)
			}
		}
	}
}

// readsIntoPath: ws, a read or printf -v, stores into PATH.
func readsIntoPath(ws []word) bool {
	for i := 1; i < len(ws); i++ {
		name, _, _ := strings.Cut(ws[i].Text, "?") // zsh's name?prompt

		if ws[0].Text == wordPrintf {
			var ok bool

			name, ok = strings.CutPrefix(ws[i].Text, "-v")
			if !ok {
				continue
			}

			if name == "" && i+1 < len(ws) {
				name = ws[i+1].Text
			}
		}

		if isPathName(name) {
			return true
		}
	}

	return false
}

// setsPath: s assigns PATH or zsh's path.
func setsPath(s string) bool {
	name, _, ok := strings.Cut(s, "=")

	return ok && isPathName(strings.TrimSuffix(name, "+"))
}

// isPathName: s names PATH or zsh's path, whole or one element.
func isPathName(s string) bool {
	name, _, _ := strings.Cut(s, "[")

	return strings.EqualFold(name, pathVar)
}

func (a *astSplit) redefine(name string) {
	if a.redefined == nil {
		a.redefined = map[string]bool{}
	}

	a.redefined[name] = true
}

// assigns records a command's prefix assignments.
func (a *astSplit) assigns(cmd *command, list []*syntax.Assign) {
	for _, as := range list {
		_, text := a.assign(as)
		cmd.Assigns = true
		cmd.Vars = append(cmd.Vars, text)
	}
}

// assign renders VAR=value; an array, an index or a naked name is Complex.
func (a *astSplit) assign(as *syntax.Assign) (w word, text string) {
	if as.Array != nil || as.Index != nil || as.Name == nil {
		a.c.Complex = true
		a.scan(as)

		return word{Text: a.slice(as), Expands: true}, a.slice(as)
	}

	text = as.Name.Value
	if !asciiName(text) {
		a.c.Complex = true // the lexer takes `0=x` for an assignment; the shells run it as a command
	}

	if as.Append {
		text += "+"
	}

	text += "="

	if as.Value != nil {
		w = a.word(as.Value)
	}

	return w, text + w.Text
}

func asciiName(s string) bool {
	for i, r := range s {
		if r != '_' && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (i == 0 || r < '0' || r > '9') {
			return false
		}
	}

	return s != ""
}

// redirs records the redirects and reports whether one writes to a file; owner is the index of the command they follow,
// cmd that command when it is simple.
func (a *astSplit) redirs(rs []*syntax.Redirect, owner int, cmd *command) (wrote bool) {
	for _, r := range rs {
		a.c.AnyRedirect = true

		if r.Op == syntax.Hdoc || r.Op == syntax.DashHdoc {
			a.heredoc(r, a.dataHeredoc(r, cmd), a.reader(owner, cmd))

			continue
		}

		w := a.word(r.Word)
		if end := int(r.Word.End().Offset()); isDigits(w.Text) && end < len(a.src) && (a.src[end] == '<' || a.src[end] == '>') {
			a.c.Complex = true // `>0>x` is a syntax error in bash and zsh; the lexer's reading of it is not trusted
		}

		read := r.Op == syntax.RdrIn || r.Op == syntax.DplIn || r.Op == syntax.WordHdoc

		if r.Op == syntax.WordHdoc {
			a.c.Complex = true
		}

		fd := (r.Op == syntax.DplIn || r.Op == syntax.DplOut) && (isDigits(w.Text) || w.Text == "-")
		if fd || w.Text == devNull {
			continue
		}

		a.c.Redirect = true

		if !read {
			w.Owner = owner
			a.c.Targets = append(a.c.Targets, w)
			wrote = true
		}
	}

	return wrote
}

// reader is the command word a heredoc feeds: cmd's, else that of the compound's first command.
func (a *astSplit) reader(owner int, cmd *command) string {
	if cmd == nil && owner < len(a.c.Cmds) {
		cmd = &a.c.Cmds[owner]
	}

	if cmd == nil || len(cmd.Words) == 0 {
		return "<<"
	}

	return cmd.Words[0].Text
}

// dataHeredoc: cmd reads the heredoc as data, before nothing on its line, after no redefinition of its name and no
// rebinding, outside a sunk statement and, unless it is python, after nothing but plain `cd DIR` on its line.
func (a *astSplit) dataHeredoc(r *syntax.Redirect, cmd *command) bool {
	if cmd == nil || cmd.Assigns || a.piped || !dataOwner(cmd.Words) || r.Hdoc == nil || !lineSep(cmd.Sep) {
		return false
	}

	if a.sunk || a.rebound || a.redefined[cmd.Words[0].Text] {
		return false
	}

	if rest, _, _ := strings.Cut(a.src[min(int(r.Word.End().Offset()), len(a.src)):], "\n"); strings.ContainsAny(rest, "|&;()`\\<") {
		return false
	}

	python := strings.HasPrefix(cmd.Words[0].Text, "python") // of the dataOwner words, python and python3

	return (python || a.cdsBefore(cmd)) && !slices.ContainsFunc(r.Hdoc.Parts, func(p syntax.WordPart) bool {
		_, lit := p.(*syntax.Lit)
		_, sub := p.(*syntax.CmdSubst)

		return !lit && !sub && !plainParam(p) // zsh's ${(e)x} runs what x holds
	})
}

// cdsBefore: only plain cds precede cmd on its line.
func (a *astSplit) cdsBefore(cmd *command) bool {
	for i := len(a.c.Cmds) - 1; i >= 0 && cmd.Sep != "" && cmd.Sep != "\n"; i-- {
		p := a.c.Cmds[i]
		if p.Assigns || p.Redirects || !isCd(p) || !lineSep(p.Sep) {
			return false
		}

		cmd = &p
	}

	return true
}

func lineSep(sep string) bool { return sep == "" || sep == "\n" || sep == sepAnd || sep == ";" }

// hdocBody is the heredoc's body without its delimiter line, which mvdan's Hdoc spans.
func (a *astSplit) hdocBody(r *syntax.Redirect) string {
	text := a.slice(r.Hdoc)
	if i := strings.LastIndex(text, "\n"); i >= 0 {
		return text[:i+1]
	}

	return ""
}

// heredoc is Complex; its body is split as text, so a command it feeds to a shell is still seen. The body of a data
// reader is not split, and a quoted one is not read at all.
func (a *astSplit) heredoc(r *syntax.Redirect, data bool, reader string) {
	a.c.Complex = true
	a.scan(r.Word)

	if r.Hdoc == nil {
		return
	}

	quoted := slices.ContainsFunc(r.Word.Parts, func(p syntax.WordPart) bool {
		l, ok := p.(*syntax.Lit)

		return !ok || strings.Contains(l.Value, `\`)
	})
	text := a.hdocBody(r)

	if data {
		lo := int(r.Hdoc.Pos().Offset())
		a.cuts = append(a.cuts, [2]int{lo, lo + len(text)})
	}

	if data && quoted {
		return
	}

	a.scan(r.Hdoc)

	if data || a.depth >= maxHeredocDepth {
		return
	}

	body := unescapeBody(text, quoted)

	a.bodies = append(a.bodies, heredocText{body, reader})
	if !quoted && body != text {
		a.bodies = append(a.bodies, heredocText{text, reader})
	}
}

func (a *astSplit) slice(n syntax.Node) string {
	lo, hi := int(n.Pos().Offset()), int(n.End().Offset())
	if lo < 0 || hi > len(a.src) || lo > hi {
		return ""
	}

	return a.src[lo:hi]
}

// scan records the substitutions under n and follows process substitutions as commands.
func (a *astSplit) scan(n syntax.Node) {
	if n == nil {
		return
	}

	syntax.Walk(n, func(x syntax.Node) bool {
		switch x := x.(type) {
		case *syntax.CmdSubst:
			a.c.Complex = true
			a.c.Subs = append(a.c.Subs, strings.TrimSuffix(render(&syntax.File{Stmts: x.Stmts}), "\n"))

			if x.TempFile || x.ReplyVar {
				a.list(x.Stmts, ";") // bash 5.3's ${ …; } runs in this shell, so its cd moves the call
			}

			return false
		case *syntax.ProcSubst:
			a.c.Complex = true
			a.list(x.Stmts, ";")

			return false
		}

		return true
	})
}

// word flattens one argument; any part but a literal, a quote or a bare $name makes the call Complex.
func (a *astSplit) word(w *syntax.Word) word {
	var (
		b       wordText
		expands bool
		glob    bool // a glob character expanded
		other   bool // any other expansion
	)

	for i, p := range w.Parts {
		from := b.Len()

		switch p := p.(type) {
		case *syntax.Lit:
			g, o := a.lit(&b.Builder, p.Value, i == 0)
			glob, other = glob || g, other || o
			expands = expands || g || o

			b.literal(from)
		case *syntax.SglQuoted:
			if p.Dollar {
				if ansiC(&b.Builder, p.Value) {
					expands, other = true, true
				}
			} else {
				b.WriteString(p.Value)
			}

			b.literal(from)
		case *syntax.DblQuoted:
			if p.Dollar {
				a.c.Complex = true
			}

			for j, q := range p.Parts {
				if l, ok := q.(*syntax.Lit); ok {
					from := b.Len()
					a.dqLit(&b.Builder, l.Value, dqAfter(p.Parts[j+1:]))
					b.literal(from)

					continue
				}

				a.expansion(&b.Builder, q)
				b.named = plainParam(q)

				expands, other = true, true
			}
		default:
			a.expansion(&b.Builder, p)
			b.named = plainParam(p)

			expands, other = true, true

			if cs, ok := p.(*syntax.CmdSubst); ok {
				a.extra = append(a.extra, a.substWords(cs)...)
			}
		}
	}

	return word{Text: b.String(), Expands: expands, Glob: expands && glob && !other, FakeVar: b.fake}
}

// wordText is the text of a word being flattened.
type wordText struct {
	strings.Builder

	named bool // the text ends in a plain $name
	fake  bool // word.FakeVar
}

// literal reads what a literal source wrote from the offset from on.
func (t *wordText) literal(from int) {
	s := t.String()[from:]
	if s == "" {
		return
	}

	t.fake = t.fake || strings.Contains(s, "$") || t.named && (s[0] == '_' || isAlnum(s[0]))
	t.named = false
}

func isAlnum(c byte) bool { return digitOf(c, 36) } //nolint:mnd // base 36 is the ASCII digits and letters

// substWords are the words of an unquoted substitution's commands, which its output may echo as more arguments.
func (a *astSplit) substWords(cs *syntax.CmdSubst) []word {
	inner := &astSplit{src: a.src, depth: a.depth}
	inner.list(cs.Stmts, "")

	var out []word

	for _, c := range inner.c.Cmds {
		for _, w := range c.Words {
			out = append(out, word{Text: w.Text, Expands: true, FakeVar: w.FakeVar})
		}
	}

	return out
}

// unreadEscape precedes a $'…' escape bash and zsh may read differently; no argument can hold a NUL.
const unreadEscape = "\x00"

// ansiC writes a $'…' body decoded, an unread escape as its two characters; any escape but \' and \\ expands.
func ansiC(b *strings.Builder, v string) (expands bool) {
	for i := 0; i < len(v); i++ {
		if v[i] != '\\' || i+1 == len(v) {
			b.WriteByte(v[i])

			continue
		}

		i++

		if v[i] == '\'' || v[i] == '\\' {
			b.WriteByte(v[i])

			continue
		}

		expands = true

		text, size, ok := ansiEscape(v[i:])

		switch {
		case !ok:
			b.WriteString(unreadEscape + `\`)
			b.WriteByte(v[i])
		case text == unreadEscape:
			return true // a NUL ends the quoted text
		default:
			b.WriteString(text)

			i += size - 1
		}
	}

	return expands
}

// ansiEscape decodes the escape s starts with, past its backslash: the text it stands for and the bytes of s it takes.
func ansiEscape(s string) (text string, size int, ok bool) {
	if k := strings.IndexByte(`abeEfnrtv"?`, s[0]); k >= 0 {
		return string("\a\b\x1b\x1b\f\n\r\t\v\"?"[k]), 1, true
	}

	base, from := 16, 1

	width, hex := map[byte]int{'x': 2, 'u': 4, 'U': 8}[s[0]] //nolint:mnd // each hex escape's digit limit
	if !hex {
		base, from, width = 8, 0, 3
	}

	end := from
	for end < len(s) && end < from+width && digitOf(s[end], base) {
		end++
	}

	n, err := strconv.ParseUint(s[from:end], base, 32)
	if err != nil {
		return "", 0, false
	}

	if s[0] == 'u' || s[0] == 'U' {
		return string(rune(n)), end, true //nolint:gosec // an invalid rune becomes U+FFFD
	}

	return string([]byte{byte(n)}), end, true //nolint:gosec // the shells keep the low byte
}

func digitOf(c byte, base int) bool {
	_, err := strconv.ParseUint(string(c), base, 8)

	return err == nil
}

func plainParam(p syntax.WordPart) bool {
	pe, ok := p.(*syntax.ParamExp)

	return ok && pe.Short && pe.Param != nil && pe.Flags == nil && pe.Index == nil && pe.Exp == nil && pe.Repl == nil &&
		pe.Slice == nil && !pe.Excl && !pe.Length && !pe.Width && !pe.IsSet
}

// expansion writes a non-literal part: only a plain $name leaves the call simple.
func (a *astSplit) expansion(b *strings.Builder, p syntax.WordPart) {
	if plainParam(p) {
		b.WriteString("$" + p.(*syntax.ParamExp).Param.Value) //nolint:forcetypeassert // plainParam checked it

		return
	}

	a.c.Complex = true
	a.scan(p)
	b.WriteString(a.slice(p))
}

// lit unquotes an unescaped literal; glob: a `*?[`, other: a tilde or brace; braces and a lone $ make the call Complex.
func (a *astSplit) lit(b *strings.Builder, v string, start bool) (glob, other bool) {
	rs := []rune(v)

	for i := 0; i < len(rs); i++ {
		switch r := rs[i]; r {
		case '\\':
			if i+1 < len(rs) {
				i++

				if rs[i] != '\n' {
					b.WriteRune(rs[i])
				}
			}
		case '*', '?', '[':
			glob = true

			b.WriteRune(r)
		case '~':
			other = other || start && i == 0

			b.WriteRune(r)
		case '{', '}', '$', '`', '(', ')', '<', '>', '|', '&', ';':
			a.c.Complex, other = true, true

			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}

	return glob, other
}

// dqAfter is the source that follows a literal inside double quotes: the closing quote, the next literal, or unread.
func dqAfter(rest []syntax.WordPart) string {
	if len(rest) == 0 {
		return `"`
	}

	if l, ok := rest[0].(*syntax.Lit); ok {
		return l.Value
	}

	return ""
}

// literalDollar: neither shell expands a double-quoted `$` followed by after.
func literalDollar(after string) bool {
	if len(after) > 1 && after[0] == '\\' {
		return after[1] != '\n'
	}

	return after != "" && strings.IndexByte(`"|) `, after[0]) >= 0
}

// dqLit writes a literal inside double quotes, where a backslash only escapes $ ` " \ and a newline.
func (a *astSplit) dqLit(b *strings.Builder, v, after string) {
	rs := []rune(v)

	for i := 0; i < len(rs); i++ {
		if rs[i] == '\\' && i+1 < len(rs) && strings.ContainsRune("$`\"\\\n", rs[i+1]) {
			i++

			if rs[i] == '\n' {
				continue
			}
		} else if rs[i] == '`' || rs[i] == '$' && !literalDollar(string(rs[i+1:])+after) {
			a.c.Complex = true // a bare $ or ` left in a literal may be a substitution the lexer missed
		}

		b.WriteRune(rs[i])
	}
}
