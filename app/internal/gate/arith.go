package gate

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// subscriptSubRE: a quoted word holds a name subscript with a substitution, which the shell runs when the builtin
// evaluates the subscript.
var subscriptSubRE = regexp.MustCompile("(?s)[\\w@*]\\[.*(?:\\$\\(|`)")

var (
	subscriptRE = regexp.MustCompile(`\[([^\]]*)\]`)
	paramAssign = regexp.MustCompile(`^\$\{(\w+)(?:\[[^\]]*\])?::?=`)
)

// arithAssign is the pattern of an assignment to a trusted variable in arithmetic text: `=` and the compound
// operators, prefix or postfix `++` and `--`, with an optional subscript; comparisons do not match.
func arithAssign() *regexp.Regexp {
	names := strings.Join(trustedEnv(), "|")
	target := `(?:` + names + `)(?:\[[^\]]*\])?`

	return regexp.MustCompile(`(?:^|[^\w$])(?:` + target + `\s*(?:\*\*|<<|>>|&&|\|\||\^\^|[-+*/%&|^])?=(?:[^=]|$)|(?:\+\+|--)\s*` +
		target + `|` + target + `\s*(?:\+\+|--))`)
}

// litText is the literal and quoted text of w; any expansion in it shows as NUL.
func litText(n syntax.Node) string {
	var b strings.Builder

	var parts func(ps []syntax.WordPart)

	parts = func(ps []syntax.WordPart) {
		for _, p := range ps {
			switch p := p.(type) {
			case *syntax.Lit:
				b.WriteString(p.Value)
			case *syntax.SglQuoted:
				b.WriteString(p.Value)
			case *syntax.DblQuoted:
				parts(p.Parts)
			default:
				b.WriteByte(0)
			}
		}
	}

	switch n := n.(type) {
	case *syntax.Word:
		parts(n.Parts)
	case *syntax.Assign:
		b.WriteString(render(n))
	}

	return b.String()
}

func holdsSub(s string) bool { return strings.Contains(s, "$(") || strings.Contains(s, "`") }

// arithAssignsTrusted: s is arithmetic text that assigns a trusted variable.
func arithAssignsTrusted(s string) bool { return arithAssign().MatchString(s) }

// arithVerb: a command that evaluates its operands as arithmetic: let, integer, float and a declaration with -i.
func arithVerb(args []*syntax.Word) bool {
	i := 0
	for i < len(args) && slices.Contains([]string{wordBuiltin, wordCmd, wordNoglob}, litText(args[i])) {
		i++
	}

	if i >= len(args) {
		return false
	}

	switch verb := path.Base(litText(args[i])); verb {
	case wordLet, "integer", "float":
		return true
	case wordDecl, wordTypeset, wordLocal:
		return slices.ContainsFunc(args[i+1:], func(w *syntax.Word) bool { return integerOpt(litText(w)) })
	}

	return false
}

// integerOpt: s is an option word that holds i.
func integerOpt(s string) bool {
	return len(s) > 1 && (s[0] == '-' || s[0] == '+') && s[1] != '-' && strings.Contains(s, "i")
}

// arithFlags walks the parse of a call for what the splitter keeps as text: hidden, a substitution in a quoted
// subscript or arithmetic that a builtin runs; assigns, an arithmetic assignment to a trusted variable.
func (a *astSplit) arithFlags(f *syntax.File) (hidden, assigns bool) { //nolint:gocognit,gocyclo // one case per node type
	skip := map[syntax.Node]bool{}

	text := func(s string, arith bool) {
		hidden = hidden || arith && holdsSub(s)
		assigns = assigns || arith && arithAssignsTrusted(s)
	}

	// zsh parses a subscript as a word, so its arithmetic is text
	subscript := func(x syntax.ArithmExpr) {
		if fl, ok := x.(*syntax.FlagsArithm); ok {
			x = fl.X
		}

		if w, ok := x.(*syntax.Word); ok {
			assigns = assigns || arithAssignsTrusted(litText(w))
		}
	}

	syntax.Walk(f, func(n syntax.Node) bool {
		if skip[n] {
			return false
		}

		switch n := n.(type) {
		case *syntax.Assign:
			subscript(n.Index)
		case *syntax.ArrayElem:
			subscript(n.Index)
		case *syntax.Redirect:
			if n.Hdoc != nil {
				skip[n.Hdoc] = true
			}
		case *syntax.CallExpr:
			for _, w := range a.searchArgs(n) {
				skip[w] = true
			}

			if arithVerb(n.Args) {
				for _, w := range n.Args {
					text(litText(w), true)
				}
			}
		case *syntax.DeclClause:
			arith := false

			for _, as := range n.Args {
				arith = arith || as.Name == nil && integerOpt(litText(as.Value))
			}

			for _, as := range n.Args {
				text(render(as), arith)
			}
		case *syntax.BinaryArithm:
			assigns = assigns || strings.HasSuffix(n.Op.String(), "=") && !slices.Contains([]string{"==", "!=", "<=", ">="}, n.Op.String()) &&
				arithTarget(n.X)
		case *syntax.UnaryArithm:
			assigns = assigns || (n.Op == syntax.Inc || n.Op == syntax.Dec) && arithTarget(n.X)
		case *syntax.ArithmCmd, *syntax.ArithmExp, *syntax.LetClause, *syntax.CStyleLoop:
			hidden = hidden || litHolds(n)
		case *syntax.ParamExp:
			assigns = assigns || paramAssigns(n)

			subscript(n.Index)

			for _, x := range n.Subscripts {
				subscript(x)
			}
		case *syntax.Word:
			s := litText(n)
			hidden = hidden || subscriptSubRE.MatchString(s)

			for _, m := range subscriptRE.FindAllStringSubmatch(s, -1) {
				assigns = assigns || arithAssignsTrusted(m[1])
			}
		}

		return true
	})

	return hidden, assigns
}

// arithTarget: x names a trusted variable, with or without a subscript.
func arithTarget(x syntax.ArithmExpr) bool {
	return isTrustedName(strings.TrimSpace(render(x)))
}

// litHolds: a literal or quoted part under n holds a substitution.
func litHolds(n syntax.Node) (found bool) {
	syntax.Walk(n, func(x syntax.Node) bool {
		switch x := x.(type) {
		case *syntax.Lit:
			found = found || holdsSub(x.Value)
		case *syntax.SglQuoted:
			found = found || holdsSub(x.Value)
		}

		return !found
	})

	return found
}

// paramAssigns: ${NAME=…}, ${NAME:=…} or zsh's ${NAME::=…} on a trusted variable.
func paramAssigns(n *syntax.ParamExp) bool {
	m := paramAssign.FindStringSubmatch(render(n))

	return len(m) > 1 && isTrustedName(m[1])
}
