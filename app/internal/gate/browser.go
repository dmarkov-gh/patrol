package gate

import (
	"errors"
	"fmt"
	"maps"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// jsTok is a lexed token; text of a name or string is its source, plain is a string with no escape or `${}`.
type jsTok struct {
	kind  byte // 'i' name, 's' string or template chunk, 'n' number, 'p' punctuation, 'r' regex
	text  string
	plain bool
	nl    bool // a line break precedes the token
}

var (
	errScript   = errors.New("script does not lex")
	errTemplate = fmt.Errorf("%w: unterminated template", errScript)
)

type jsLexer struct {
	src []rune
	pos int
	tok int // where the token being read starts
}

// lexJS lexes code; a failure names the line and column where the token that failed starts.
func lexJS(code string) ([]jsTok, error) {
	l := &jsLexer{src: []rune(code)}

	toks, err := l.run(false)
	if err != nil {
		return nil, fmt.Errorf("%w at line %d, column %d", errScript, l.line(), l.col())
	}

	return toks, nil
}

func (l *jsLexer) line() int {
	n := 1

	for i := 0; i < l.tok && i < len(l.src); i++ {
		if isLineEnd(l.src[i]) && (l.src[i] != '\r' || i+1 >= len(l.src) || l.src[i+1] != '\n') {
			n++
		}
	}

	return n
}

func (l *jsLexer) col() int {
	i := min(l.tok, len(l.src))
	for i > 0 && !isLineEnd(l.src[i-1]) {
		i--
	}

	return l.tok - i + 1
}

func wordSet(words string) map[string]bool {
	m := map[string]bool{}
	for w := range strings.FieldsSeq(words) {
		m[w] = true
	}

	return m
}

var (
	// regexKeywords are followed by an expression, so a `/` after one starts a regex.
	regexKeywords = wordSet("return typeof case do else in instanceof new delete void throw")
	// nameKeywords are valid names too, so a `/` after one cannot be told apart.
	nameKeywords = wordSet("of yield await")
	// jsKeywords are not references to a global.
	jsKeywords = wordSet("break case catch class const continue debugger default delete do else export extends finally for " +
		"function if in instanceof let new return switch throw try typeof var void while with yield async await of true false " +
		"null undefined NaN Infinity static get set")
	// bannedNames are ways out to other code, other tools, other tabs and the REPL's own network.
	bannedNames = wordSet("session tools cmux constructor prototype __proto__ Function eval globalThis require process import " +
		"fetch XMLHttpRequest WebSocket EventSource Reflect Proxy context browser call apply bind this " +
		"__defineGetter__ __defineSetter__ __cmuxScope __cmuxConsole __cmuxLast")
	// declKeywords make a following `[` a binding pattern.
	declKeywords = wordSet("const let var")
	// assignOps are the punctuation runes a compound assignment puts before its `=`.
	assignOps = wordSet("+ - * / % & | ^ ? < >")
	// pageBanned is what stays refused inside a function the page runs: the REPL's objects and the ways to code.
	pageBanned = wordSet("tabs session tools cmux constructor prototype __proto__ context browser call apply bind Function " +
		"eval globalThis require process import")
	pageFns = wordSet("evaluate evaluateAll $eval $$eval waitForFunction")
	// locatorFns are the calls that return a locator, the receiver of a page `evaluateAll`.
	locatorFns = wordSet("locator getByRole getByText getByLabel getByPlaceholder getByAltText getByTitle getByTestId " +
		"first last nth filter and or")
	// roots are the names a script may use undeclared; a set limits the member, nil allows any.
	roots = map[string]map[string]bool{
		"page": nil, "snapshot": nil, "screenshot": nil, "sleep": nil, "JSON": nil, "Math": nil, "String": nil, "Number": nil,
		"Boolean": nil, "Date": nil, "parseInt": nil, "parseFloat": nil, "isNaN": nil,
		"console": wordSet("log"), "Object": wordSet("keys values entries"), "Array": wordSet("from isArray"),
		"Promise": wordSet("all"), "path": wordSet("join"), "os": wordSet("tmpdir"),
	}
	// replGlobals are REPL names beyond roots; a top-level declaration keeps cmux's global until its assignment runs.
	replGlobals = wordSet("secret secrets search sites Buffer display URL URLSearchParams fs setTimeout clearTimeout " +
		"setInterval clearInterval queueMicrotask __cmuxImport")
	// exprKeywords precede an expression or a binding, so a `[` after one is not an index.
	exprKeywords = wordSet("return typeof case do else in instanceof new delete void throw of yield await async " +
		"const let var static get set")
	// nameableKeywords are the exprKeywords that may name a variable.
	nameableKeywords = wordSet("of get set static async await yield")
	slashAmbiguous   = wordSet("} ++ --")
)

// UnknownGlobals is the sorted names of the REPL's global scope that the browser gate does not know.
func UnknownGlobals(names []string) []string {
	var out []string

	for _, n := range names {
		if _, ok := roots[n]; !ok && !replGlobals[n] && !bannedNames[n] && n != "tabs" {
			out = append(out, n)
		}
	}

	slices.Sort(out)

	return out
}

func (l *jsLexer) peek(n int) rune {
	if l.pos+n < len(l.src) {
		return l.src[l.pos+n]
	}

	return 0
}

func (l *jsLexer) has(s string) bool {
	for i, r := range []rune(s) {
		if l.peek(i) != r {
			return false
		}
	}

	return true
}

func (l *jsLexer) take(s string) { l.pos += len([]rune(s)) }

func isNameRune(r rune) bool {
	return r == '_' || r == '$' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

func isLineEnd(r rune) bool { return r == '\n' || r == '\r' || r == ' ' || r == ' ' }

// run lexes to the end, or in a template `${` to its closing brace.
func (l *jsLexer) run(inTemplate bool) ([]jsTok, error) { //nolint:gocognit,gocyclo,funlen // lexer dispatch
	var out []jsTok

	depth := 0

	punct := func(s string) {
		l.take(s)

		out = append(out, jsTok{kind: 'p', text: s})
	}

	nl := false

	for l.pos < len(l.src) {
		c := l.src[l.pos]
		n0 := len(out)
		l.tok = l.pos

		switch {
		case unicode.IsSpace(c):
			nl = nl || isLineEnd(c)
			l.pos++
		case l.has("//"):
			for l.pos < len(l.src) && !isLineEnd(l.src[l.pos]) {
				l.pos++
			}
		case l.has("/*"):
			l.take("/*")

			for !l.has("*/") {
				if l.pos >= len(l.src) {
					return nil, errScript
				}

				l.pos++
			}

			l.take("*/")
		case l.has("<!--") || l.has("-->") || c == '#' || c == '\\' || c > unicode.MaxASCII && !isNameRune(c):
			return nil, errScript
		case isNameRune(c) && !unicode.IsDigit(c):
			out = append(out, jsTok{kind: 'i', text: l.word()})
		case unicode.IsDigit(c):
			out = append(out, jsTok{kind: 'n', text: l.word()})

			if n := l.peek(0); n == '.' || isNameRune(n) {
				return nil, errScript
			}
		case c == '\'' || c == '"':
			t, err := l.quoted(c)
			if err != nil {
				return nil, err
			}

			out = append(out, t)
		case c == '`':
			ts, err := l.template()
			if err != nil {
				return nil, err
			}

			out = append(out, ts...)
		case c == '/':
			re, err := slashIsRegex(out)
			if err != nil {
				return nil, err
			}

			if !re {
				punct("/")

				break
			}

			t, err := l.regex()
			if err != nil {
				return nil, err
			}

			out = append(out, t)
		case c == '{':
			depth++

			punct("{")
		case c == '}':
			if inTemplate && depth == 0 {
				l.pos++

				return out, nil
			}

			depth--

			punct("}")
		case l.has("=>"):
			punct("=>")
		case l.has("?.") && !unicode.IsDigit(l.peek(len("?."))):
			l.take("?.")

			if n := l.peek(0); n != '[' && n != '(' {
				out = append(out, jsTok{kind: 'p', text: "."})
			}
		case l.has("++"):
			punct("++")
		case l.has("--"):
			punct("--")
		default:
			punct(string(c))
		}

		if len(out) > n0 && nl {
			out[n0].nl, nl = true, false
		}
	}

	if inTemplate {
		return nil, errTemplate
	}

	return out, nil
}

func (l *jsLexer) word() string {
	start := l.pos

	num := unicode.IsDigit(l.src[start])

	for l.pos < len(l.src) && (isNameRune(l.src[l.pos]) || num && l.src[l.pos] == '.' && unicode.IsDigit(l.peek(1))) {
		l.pos++
	}

	return string(l.src[start:l.pos])
}

// slashIsRegex says whether a `/` after prev starts a regex; where the engine's reading depends on more than the
// previous token, it fails.
func slashIsRegex(prev []jsTok) (bool, error) {
	if len(prev) == 0 {
		return true, nil
	}

	p := prev[len(prev)-1]

	switch p.kind {
	case 'p':
		switch p.text {
		case "]":
			return false, nil
		case ")":
			return parenSlashIsRegex(prev)
		}

		if slashAmbiguous[p.text] {
			return false, errScript
		}

		return true, nil
	case 'i':
		if !regexKeywords[p.text] && !nameKeywords[p.text] {
			return false, nil
		}

		if nameKeywords[p.text] || len(prev) > 1 && prev[len(prev)-2].kind == 'p' && prev[len(prev)-2].text == "." {
			return false, errScript
		}

		return true, nil
	}

	return false, nil
}

// parenSlashIsRegex says whether a `/` after the `)` ending prev starts a regex: it does after the condition of an if,
// while, for or with, and is a division after any other parenthesis.
func parenSlashIsRegex(prev []jsTok) (bool, error) {
	o := opener(prev, len(prev)-1)
	if o < 0 || prev[o].text != "(" {
		return false, errScript
	}

	if o == 0 {
		return false, nil
	}

	k := prev[o-1]
	if k.kind != 'i' || isMemberName(prev, o-1) {
		return false, nil
	}

	if k.text == "await" {
		return isForAt(prev, o-1), nil
	}

	return slices.Contains([]string{"if", "while", "for", "with"}, k.text), nil
}

// isForAt says the token before the one at i is the keyword `for`.
func isForAt(toks []jsTok, i int) bool {
	return i >= 1 && toks[i-1].kind == 'i' && toks[i-1].text == "for" && !isMemberName(toks, i-1)
}

func (l *jsLexer) quoted(q rune) (jsTok, error) {
	l.pos++

	var b strings.Builder

	plain := true

	for l.pos < len(l.src) {
		c := l.src[l.pos]
		l.pos++

		switch c {
		case q:
			return jsTok{kind: 's', text: b.String(), plain: plain}, nil
		case '\n':
			return jsTok{}, errScript
		case '\\':
			plain = false

			b.WriteRune(c)

			if l.pos < len(l.src) {
				b.WriteRune(l.src[l.pos])
				l.pos++
			}
		default:
			b.WriteRune(c)
		}
	}

	return jsTok{}, errScript
}

func (l *jsLexer) regex() (jsTok, error) {
	start := l.pos
	l.pos++
	class := false

	for l.pos < len(l.src) {
		c := l.src[l.pos]
		l.pos++

		switch {
		case isLineEnd(c):
			return jsTok{}, errScript
		case c == '\\':
			l.pos++
		case c == '[':
			class = true
		case c == ']':
			class = false
		case c == '/' && !class:
			for l.pos < len(l.src) && unicode.IsLetter(l.src[l.pos]) {
				l.pos++
			}

			return jsTok{kind: 'r', text: string(l.src[start:min(l.pos, len(l.src))])}, nil
		}
	}

	return jsTok{}, errScript
}

// copyNext copies the rune at the cursor, if any, to b.
func (l *jsLexer) copyNext(b *strings.Builder) {
	if l.pos < len(l.src) {
		b.WriteRune(l.src[l.pos])
		l.pos++
	}
}

// template reads a backtick string; each `${}` becomes `+ ( expr ) +` between non-plain chunks.
func (l *jsLexer) template() ([]jsTok, error) {
	start := l.pos
	l.pos++

	var (
		out     []jsTok
		cur     strings.Builder
		escaped bool
		interp  bool
	)

	chunk := func() jsTok { return jsTok{kind: 's', text: cur.String()} }

	for l.pos < len(l.src) {
		c := l.src[l.pos]
		l.pos++

		switch {
		case c == '`':
			if !interp {
				return []jsTok{{kind: 's', text: cur.String(), plain: !escaped}}, nil
			}

			return append(out, chunk()), nil
		case c == '\\':
			escaped = true

			cur.WriteRune(c)
			l.copyNext(&cur)
		case c == '$' && l.peek(0) == '{':
			l.pos++

			inner, err := l.run(true)
			if errors.Is(err, errTemplate) {
				l.tok = start
			}

			if err != nil {
				return nil, err
			}

			interp = true

			out = append(out, chunk(), jsTok{kind: 'p', text: "+"}, jsTok{kind: 'p', text: "("})
			out = append(out, inner...)
			out = append(out, jsTok{kind: 'p', text: ")"}, jsTok{kind: 'p', text: "+"})

			cur.Reset()
		default:
			cur.WriteRune(c)
		}
	}

	l.tok = start

	return nil, errScript
}

const (
	msgBrackets = "unbalanced brackets"
	msgRedecl   = "names of the REPL's globals are not redeclared"

	msgUndeclared = "each eval is judged alone, so declare a function or value in the eval that uses it, even if an " +
		"earlier call declared it; no name is predefined for a directory such as the shots dir, so write its path as a " +
		"literal string; use a browser global in a function literal passed straight to `page.evaluate`"
)

var gotoOrigin = regexp.MustCompile(`^https?://(\[::1\]|[^/?#:@\\]+)(:\d+)?([/?#]|$)`)

// declaredGlobal is the first, alphabetically, name the script declares that is a REPL global, or "".
func declaredGlobal(d *declSet) string {
	for _, name := range slices.Sorted(maps.Keys(d.all)) {
		if _, ok := roots[name]; ok || replGlobals[name] || name == "tabs" {
			return name
		}
	}

	return ""
}

// judgeScript is why a REPL eval is outside the allowed shapes, or "". A function literal passed to `page.evaluate`
// and its kin runs in the page and is held only to the REPL's own names.
func judgeScript(code string) string {
	toks, err := lexJS(code)
	if err != nil {
		return err.Error()
	}

	toks = indexAsMember(toks)

	skip, ok := pageFunctions(toks)
	if !ok {
		return msgBrackets
	}

	declared := declaredNames(toks)
	if name := declaredGlobal(declared); name != "" {
		return msgRedecl + ": " + name
	}

	for i := range toks {
		var why string

		if skip[i] {
			why = judgePageTok(toks[i])
		} else {
			why = judgeMemberWrite(toks, i)
			if why == "" {
				why = judgeTok(toks, i, declared)
			}
		}

		if why != "" {
			return why
		}
	}

	return ""
}

// indexAsMember rewrites `x['name']` to `x.name` so one rule reads both.
func indexAsMember(toks []jsTok) []jsTok {
	out := make([]jsTok, 0, len(toks))

	for i := 0; i < len(toks); i++ {
		if isPunct(toks, i, "[") && isValueEnd(out) && i+1 < len(toks) &&
			toks[i+1].kind == 's' && toks[i+1].plain && closer(toks, i) == i+len("[]") {
			out = append(out, jsTok{kind: 'p', text: "."}, jsTok{kind: 'i', text: toks[i+1].text})
			i += 2

			continue
		}

		out = append(out, toks[i])
	}

	return out
}

func isValueEnd(prev []jsTok) bool {
	if len(prev) == 0 {
		return false
	}

	p := prev[len(prev)-1]

	switch p.kind {
	case 'i':
		return isValueName(prev, len(prev)-1)
	case 'p':
		return p.text == ")" || p.text == "]" || p.text == "}" || p.text == "++" || p.text == "--"
	}

	return true
}

// isValueName is whether the name at i is a value: no keyword, or a keyword that names a property or a variable.
func isValueName(toks []jsTok, i int) bool {
	name := toks[i].text

	return !exprKeywords[name] || isMemberName(toks, i) || nameableKeywords[name] && !isForOf(toks, i)
}

// isForOf is whether the token at i is surely the operator of a `for ... of` head and no variable.
func isForOf(toks []jsTok, i int) bool {
	return i > 0 && toks[i].kind == 'i' && toks[i].text == "of" && inForHead(toks, i) && endsBinding(toks, i-1)
}

// inForHead is whether the nearest bracket still open at i is the `(` of a `for`.
func inForHead(toks []jsTok, i int) bool {
	open, depth := i-1, 0
	for ; open >= 0; open-- {
		if depth += nesting(toks[open]); depth > 0 {
			break
		}
	}

	f := open - 1
	if f >= 0 && toks[f].kind == 'i' && toks[f].text == "await" {
		f--
	}

	return isPunct(toks, open, "(") && f >= 0 && toks[f].kind == 'i' && toks[f].text == "for"
}

// endsBinding is whether the token at i can end the binding or target of a `for ... of`.
func endsBinding(toks []jsTok, i int) bool {
	switch p := toks[i]; p.kind {
	case 'p':
		return p.text == "]" || p.text == "}" || p.text == ")"
	case 'i':
		// `await`, `yield` and `of` may be operators before a variable named `of`.
		return isMemberName(toks, i) || !exprKeywords[p.text] ||
			p.text == "get" || p.text == "set" || p.text == "static" || p.text == "async"
	}

	return false
}

// closer is the index of the bracket closing the one at i, or -1.
func closer(toks []jsTok, i int) int {
	depth := 0

	for j := i; j < len(toks); j++ {
		if toks[j].kind != 'p' {
			continue
		}

		switch toks[j].text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--

			if depth == 0 {
				return j
			}
		}
	}

	return -1
}

// opener is the index of the bracket opening the one at i, or -1.
func opener(toks []jsTok, i int) int {
	depth := 0

	for j := i; j >= 0; j-- {
		if toks[j].kind != 'p' {
			continue
		}

		switch toks[j].text {
		case ")", "]", "}":
			depth++
		case "(", "[", "{":
			depth--

			if depth == 0 {
				return j
			}
		}
	}

	return -1
}

// argEnd is the index of the `,` or `)` that ends the argument starting at i.
func argEnd(toks []jsTok, i int) int {
	depth := 0

	for j := i; j < len(toks); j++ {
		if toks[j].kind != 'p' {
			continue
		}

		switch toks[j].text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			if depth == 0 {
				return j
			}

			depth--
		case ",":
			if depth == 0 {
				return j
			}
		}
	}

	return len(toks)
}

// funcEnd is the end of a function literal starting at i, or -1 when none starts there.
func funcEnd(toks []jsTok, i int) int {
	is := func(j int, text string) bool { return j < len(toks) && toks[j].text == text && toks[j].kind != 's' }

	if is(i, "async") {
		i++
	}

	var body int

	switch {
	case is(i, "function"):
		j := i + 1
		for j < len(toks) && !is(j, "(") {
			j++
		}

		m := closer(toks, j)
		if m < 0 || !is(m+1, "{") {
			return -1
		}

		return closer(toks, m+1) + 1
	case is(i, "("):
		m := closer(toks, i)
		if m < 0 || !is(m+1, "=>") {
			return -1
		}

		body = m + len("()")
	case i < len(toks) && toks[i].kind == 'i' && is(i+1, "=>"):
		body = i + len("()")
	default:
		return -1
	}

	if is(body, "{") {
		return closer(toks, body) + 1
	}

	return argEnd(toks, body)
}

// fromPage is whether the call chain ending at the `.` at dot starts at `page`.
func fromPage(toks []jsTok, dot int) bool {
	for j := dot - 1; j >= 0; {
		switch t := toks[j]; {
		case t.kind == 'p' && (t.text == ")" || t.text == "]"):
			j = opener(toks, j) - 1
		case t.kind == 'i' && isPunct(toks, j-1, "."):
			j -= len("x.")
		case t.kind == 'i':
			return t.text == "page"
		default:
			return false
		}
	}

	return false
}

// onLocatorCall is whether the `.` at dot follows a call of a locator function, as in `.locator('a').`.
func onLocatorCall(toks []jsTok, dot int) bool {
	if !isPunct(toks, dot-1, ")") {
		return false
	}

	o := opener(toks, dot-1)

	name := o - 1

	return name >= 0 && toks[name].kind == 'i' && locatorFns[toks[name].text] && isPunct(toks, name-1, ".")
}

// pageFunctions marks the function literals handed to `page.evaluate` and its kin, which run in the page; false for
// unbalanced brackets.
func pageFunctions(toks []jsTok) ([]bool, bool) {
	skip := make([]bool, len(toks))

	for i, t := range toks {
		if t.kind != 'i' || !pageFns[t.text] || !isPunct(toks, i-1, ".") || !isPunct(toks, i+1, "(") || !fromPage(toks, i-1) {
			continue
		}

		if t.text == "evaluateAll" && !onLocatorCall(toks, i-1) {
			continue
		}

		if closer(toks, i+1) < 0 {
			return nil, false
		}

		j := i + len("()")
		if strings.HasPrefix(t.text, "$") {
			j = argEnd(toks, j) + 1
			if !isPunct(toks, j-1, ",") {
				continue
			}
		}

		end := funcEnd(toks, j)
		if end < 0 {
			continue
		}

		if end <= j {
			return nil, false
		}

		if end != argEnd(toks, j) {
			continue
		}

		for k := j; k < end && k < len(toks); k++ {
			skip[k] = true
		}
	}

	return skip, true
}

func isPunct(toks []jsTok, i int, text string) bool {
	return i >= 0 && i < len(toks) && toks[i].kind == 'p' && toks[i].text == text
}

// after is the index past the tokens of pat at i, or -1.
func after(toks []jsTok, i int, pat ...string) int {
	for k, p := range pat {
		if i+k >= len(toks) || toks[i+k].kind == 's' || toks[i+k].text != p {
			return -1
		}
	}

	return i + len(pat)
}

// declSet holds the declared names with the token ranges each is visible in.
type declSet struct {
	all map[string]bool
	rs  map[string][][2]int
}

func (d *declSet) add(name string, lo, hi int) {
	d.all[name] = true
	d.rs[name] = append(d.rs[name], [2]int{lo, hi})
}

func (d *declSet) has(name string, i int) bool {
	for _, r := range d.rs[name] {
		if i >= r[0] && i < r[1] {
			return true
		}
	}

	return false
}

// blockRange is the range of the innermost `{...}` around i, or the whole script.
func blockRange(toks []jsTok, i int) (lo, hi int) {
	depth := 0

	for j := i - 1; j >= 0; j-- {
		if toks[j].kind != 'p' {
			continue
		}

		switch toks[j].text {
		case ")", "]", "}":
			depth++
		case "(", "[", "{":
			if depth > 0 {
				depth--

				continue
			}

			if toks[j].text != "{" {
				continue
			}

			if e := closer(toks, j); e >= 0 {
				return j, e + 1
			}

			return 0, len(toks)
		}
	}

	return 0, len(toks)
}

func fnRange(toks []jsTok, start int) (lo, hi int) {
	if e := funcEnd(toks, start); e > start {
		return start, e
	}

	return start, len(toks)
}

// declaredNames are the names the script binds, each with the tokens it is visible in.
func declaredNames(toks []jsTok) *declSet { //nolint:gocyclo // token patterns
	d := &declSet{all: map[string]bool{}, rs: map[string][][2]int{}}

	for i, t := range toks {
		block := func(name string) {
			lo, hi := blockRange(toks, i)
			d.add(name, lo, hi)
		}

		switch {
		case t.kind == 'p' && t.text == "=>" && isPunct(toks, i-1, ")"):
			lo, hi := fnRange(toks, opener(toks, i-1))
			groupNames(toks, opener(toks, i-1), func(n string) { d.add(n, lo, hi) })
		case t.kind == 'p' && t.text == "=>" && i > 0 && toks[i-1].kind == 'i':
			lo, hi := fnRange(toks, i-1)
			d.add(toks[i-1].text, lo, hi)
		case t.kind != 'i' || isPunct(toks, i-1, "."):
		case t.text == "const" || t.text == wordLet:
			if lo, hi := forRange(toks, i); hi > lo {
				bindings(toks, i+1, func(n string) { d.add(n, lo, hi) })
			} else {
				bindings(toks, i+1, block)
			}
		case t.text == "var":
			bindings(toks, i+1, block)
		case t.text == "class" && i+1 < len(toks) && toks[i+1].kind == 'i':
			if isStatement(toks, i) {
				block(toks[i+1].text)
			} else {
				d.add(toks[i+1].text, i, classEnd(toks, i+1))
			}
		case t.text == "catch" && isPunct(toks, i+1, "("):
			lo, hi := i+1, len(toks)
			if e := closer(toks, i+1); e >= 0 && isPunct(toks, e+1, "{") {
				hi = closer(toks, e+1) + 1
			}

			groupNames(toks, i+1, func(n string) { d.add(n, lo, hi) })
		case t.text == "function":
			lo, hi := fnRange(toks, i)
			stmt := isStatement(toks, i)

			j := i + 1
			for ; j < len(toks) && !isPunct(toks, j, "("); j++ {
				switch {
				case toks[j].kind != 'i':
				case stmt:
					block(toks[j].text)
				default:
					d.add(toks[j].text, lo, hi)
				}
			}

			groupNames(toks, j, func(n string) { d.add(n, lo, hi) })
		}
	}

	return d
}

// isStatement is whether the `function` or `class` at i starts a statement, so its name binds in the block.
func isStatement(toks []jsTok, i int) bool {
	if i > 0 && toks[i-1].kind == 'i' && toks[i-1].text == "async" {
		i--
	}

	if i == 0 {
		return true
	}

	p := toks[i-1]

	if p.kind == 'p' {
		return slices.Contains([]string{";", "{", "}", ")"}, p.text)
	}

	return toks[i].nl && !regexKeywords[p.text] && !exprKeywords[p.text] && p.text != "extends"
}

// classEnd is the end of the class expression whose name is at i.
func classEnd(toks []jsTok, i int) int {
	for j := i + 1; j < len(toks); j++ {
		switch {
		case isPunct(toks, j, "{"):
			if e := closer(toks, j); e >= 0 {
				return e + 1
			}

			return len(toks)
		case isPunct(toks, j, "(") || isPunct(toks, j, "["):
			if e := closer(toks, j); e >= 0 {
				j = e
			}
		}
	}

	return len(toks)
}

// forRange is the range of the `for (` loop whose head declares at i, else an empty range.
func forRange(toks []jsTok, i int) (lo, hi int) {
	if !isPunct(toks, i-1, "(") {
		return 0, 0
	}

	f := i - len("f(")
	if f >= 0 && toks[f].kind == 'i' && toks[f].text == "await" {
		f--
	}

	if f < 0 || toks[f].kind != 'i' || toks[f].text != "for" {
		return 0, 0
	}

	e := closer(toks, i-1)
	if e < 0 {
		return i - 1, len(toks)
	}

	if !isPunct(toks, e+1, "{") {
		return i - 1, stmtEnd(toks, e+1)
	}

	if b := closer(toks, e+1); b >= 0 {
		return i - 1, b + 1
	}

	return i - 1, len(toks)
}

// stmtEnd is the index past the statement starting at i: its `;` or the token that starts a new line.
func stmtEnd(toks []jsTok, i int) int {
	depth := 0

	for j := i; j < len(toks); j++ {
		if depth == 0 && j > i && toks[j].nl {
			return j
		}

		if toks[j].kind != 'p' {
			continue
		}

		switch toks[j].text {
		case "{", "[", "(":
			depth++
		case "}", "]", ")":
			depth--

			if depth < 0 {
				return j
			}
		case ";":
			if depth == 0 {
				return j + 1
			}
		}
	}

	return len(toks)
}

// groupNames adds the names bound by the parameter list or catch clause at open.
func groupNames(toks []jsTok, open int, add func(string)) {
	if end := closer(toks, open); open >= 0 && end >= 0 {
		patternList(toks, open+1, end, false, add)
	}
}

// patternList adds the targets of the elements in toks[i:end]; a default value or computed key adds none.
func patternList(toks []jsTok, i, end int, obj bool, add func(string)) {
	for i < end {
		if isPunct(toks, i, ",") {
			i++

			continue
		}

		i = patternElem(toks, i, end, obj, add)

		if isPunct(toks, i, "=") {
			i = min(argEnd(toks, i+1), end)
		}
	}
}

func patternElem(toks []jsTok, i, end int, obj bool, add func(string)) int {
	for isPunct(toks, i, ".") {
		i++
	}

	if !obj {
		return pattern(toks, i, end, add)
	}

	key := i

	if isPunct(toks, i, "[") {
		i = min(max(closer(toks, i), i)+1, end)
	} else {
		i++
	}

	switch {
	case isPunct(toks, i, ":"):
		return pattern(toks, i+1, end, add)
	case key < len(toks) && toks[key].kind == 'i':
		add(toks[key].text)
	}

	return i
}

// pattern adds the names of the binding target at i and returns the index past it.
func pattern(toks []jsTok, i, end int, add func(string)) int {
	switch {
	case i >= end:
		return i + 1
	case isPunct(toks, i, "[") || isPunct(toks, i, "{"):
		e := closer(toks, i)
		if e < 0 || e > end {
			return end
		}

		patternList(toks, i+1, e, toks[i].text == "{", add)

		return e + 1
	case toks[i].kind == 'i':
		add(toks[i].text)
	}

	return i + 1
}

// bindings reads the declarators of a `const`, `let` or `var` from i.
func bindings(toks []jsTok, i int, add func(string)) {
	for i < len(toks) {
		i = pattern(toks, i, len(toks), add)

		if isPunct(toks, i, "=") {
			i = skipInit(toks, i+1)
		}

		if !isPunct(toks, i, ",") {
			return
		}

		i++
	}
}

// skipInit returns the index of the `,`, `;` or closer that ends the initializer starting at i.
func skipInit(toks []jsTok, i int) int {
	depth := 0

	for ; i < len(toks); i++ {
		t := toks[i]

		if t.kind == 'i' && depth == 0 && (t.text == "of" || t.text == "in") {
			return i
		}

		if t.kind != 'p' {
			continue
		}

		switch t.text {
		case "{", "[", "(":
			depth++
		case "}", "]", ")":
			depth--

			if depth < 0 {
				return i
			}
		case ",", ";":
			if depth == 0 {
				return i
			}
		}
	}

	return i
}

const msgWrite = "an eval writes no properties outside a page function; build an object literal or use `push`"

// judgeMemberWrite is why the token at i writes a member, or "". It follows no aliases, so any base is refused.
func judgeMemberWrite(toks []jsTok, i int) string {
	t := toks[i]

	switch {
	case t.kind == 'p' && t.text == "=":
		return judgeAssign(toks, i)
	case t.kind == 'p' && (t.text == "++" || t.text == "--"):
		return judgeStep(toks, i)
	case t.kind != 'i' || isMemberName(toks, i) || isKey(toks, i):
	case t.text == "delete":
		return msgWrite
	// `with` turns a bare name into a member; a derived class defines its fields on what the base returns.
	case t.text == "with" && isPunct(toks, i+1, "("), t.text == "extends":
		return msgWrite
	// `let` as a variable would make `let[k]` read as a declaration.
	case t.text == wordLet && isLetVariable(toks, i):
		return "`let` is used only to declare"
	case t.text == "for":
		return judgeForHead(toks, i)
	}

	return ""
}

// isLetVariable is whether the `let` at i may name a variable; a `for` head binds one before `in` or `of`.
func isLetVariable(toks []jsTok, i int) bool {
	if i > 0 && toks[i-1].kind == 'i' && toks[i-1].text == "var" {
		return true
	}

	if isPunct(toks, i+1, "[") || isPunct(toks, i+1, "{") {
		return false
	}

	return i+1 >= len(toks) || toks[i+1].kind != 'i' || toks[i+1].text == "in" || toks[i+1].text == "instanceof"
}

// isMemberName is whether the name at i follows a `.` that is not part of a `...`.
func isMemberName(toks []jsTok, i int) bool {
	return isPunct(toks, i-1, ".") && !isPunct(toks, i-len(".."), ".")
}

// nesting is how the token changes the bracket depth.
func nesting(t jsTok) int {
	if t.kind != 'p' {
		return 0
	}

	switch t.text {
	case "(", "[", "{":
		return 1
	case ")", "]", "}":
		return -1
	}

	return 0
}

// judgeAssign judges the target of the `=` at i, unless that `=` is part of a comparison.
func judgeAssign(toks []jsTok, i int) string {
	if isPunct(toks, i+1, "=") || isPunct(toks, i-1, "=") || isPunct(toks, i-1, "!") {
		return ""
	}

	for _, c := range []string{"<", ">"} {
		if isPunct(toks, i-1, c) && !isPunct(toks, i-len("<<"), c) {
			return ""
		}
	}

	last := i - 1
	for last >= 0 && toks[last].kind == 'p' && assignOps[toks[last].text] {
		last--
	}

	switch {
	case isPunct(toks, last, ")"):
		return msgWrite
	case isPunct(toks, last, "]") || isPunct(toks, last, "}"):
		o := opener(toks, last)

		switch {
		case o < 0:
			return msgBrackets
		case toks[o].text == "[" && !opensPattern(toks, o):
			return msgWrite
		}

		return judgePattern(toks, o)
	case last >= 0 && toks[last].kind == 'i' && isPunct(toks, last-1, "."):
		return msgWrite
	}

	return ""
}

// opensPattern is whether the `[` at o is surely no index; a contextual keyword such as `of` may name a variable.
func opensPattern(toks []jsTok, o int) bool {
	if o > 0 && toks[o-1].kind == 'i' {
		return declKeywords[toks[o-1].text] && !isMemberName(toks, o-1)
	}

	return !isValueEnd(toks[:o])
}

// judgePattern refuses a destructuring pattern at open with a target other than a name or a nested pattern.
func judgePattern(toks []jsTok, open int) string {
	end := closer(toks, open)
	if end < 0 {
		return msgBrackets
	}

	for i := open + 1; i < end; {
		e := min(argEnd(toks, i), end)

		for isPunct(toks, i, ".") {
			i++
		}

		if toks[open].text == "{" {
			key := i + 1
			if isPunct(toks, i, "[") {
				key = closer(toks, i) + 1
			}

			if key > i && isPunct(toks, key, ":") {
				i = key + 1
			}
		}

		if why := judgeTarget(toks, i, defaultStart(toks, i, e)); why != "" {
			return why
		}

		i = e + 1
	}

	return ""
}

// defaultStart is the index of the `=` before a pattern element's default, or end.
func defaultStart(toks []jsTok, i, end int) int {
	for depth := 0; i < end; i++ {
		if depth == 0 && isPunct(toks, i, "=") {
			return i
		}

		depth += nesting(toks[i])
	}

	return end
}

// judgeTarget allows toks[lo:hi] as a target only when it is empty, a name or a pattern.
func judgeTarget(toks []jsTok, lo, hi int) string {
	switch {
	case hi <= lo, hi == lo+1 && toks[lo].kind == 'i':
		return ""
	case (isPunct(toks, lo, "[") || isPunct(toks, lo, "{")) && closer(toks, lo) == hi-1:
		return judgePattern(toks, lo)
	}

	return msgWrite
}

// judgeStep allows `++` and `--` on a bare name only.
func judgeStep(toks []jsTok, i int) string {
	if i > 0 && !toks[i].nl {
		// A name on the same line after `)` or `}` is a prefix operand.
		prefixNext := i+1 < len(toks) && !toks[i+1].nl && toks[i+1].kind == 'i'

		switch p := toks[i-1]; {
		case isPunct(toks, i-1, "]") || p.kind == 'i' && isPunct(toks, i-len("x."), "."):
			return msgWrite
		case p.kind == 'i' && !jsKeywords[p.text]:
			return ""
		case (isPunct(toks, i-1, ")") || isPunct(toks, i-1, "}")) && !prefixNext:
			return msgWrite
		}
	}

	return judgePrefixOperand(toks, i+1)
}

// judgePrefixOperand allows a bare name at j as what a prefix `++` or `--` writes.
func judgePrefixOperand(toks []jsTok, j int) string {
	if j >= len(toks) || toks[j].kind != 'i' || jsKeywords[toks[j].text] ||
		isPunct(toks, j+1, ".") || isPunct(toks, j+1, "[") || isPunct(toks, j+1, "(") ||
		j+1 < len(toks) && toks[j+1].kind == 's' {
		return msgWrite
	}

	return ""
}

// judgeForHead judges the target of a `for ... of` or `for ... in` that declares nothing.
func judgeForHead(toks []jsTok, i int) string {
	open := i + 1
	if open < len(toks) && toks[open].text == "await" {
		open++
	}

	if !isPunct(toks, open, "(") {
		return ""
	}

	head := open + 1
	if head < len(toks) && toks[head].kind == 'i' && declKeywords[toks[head].text] {
		return ""
	}

	depth := 0

	for j := head; j < len(toks) && depth >= 0; j++ {
		if depth == 0 {
			t := toks[j]
			if t.kind == 'i' && j > head && (t.text == "of" || t.text == "in") && !isMemberName(toks, j) {
				return judgeTarget(toks, head, j)
			}

			if isPunct(toks, j, ";") {
				break
			}
		}

		depth += nesting(toks[j])
	}

	return ""
}

// judgePageTok holds a token of a function the page runs to the REPL's own names and the ways to code.
func judgePageTok(t jsTok) string {
	if t.kind == 'i' && pageBanned[t.text] {
		return "`" + t.text + "` is not allowed in a page function"
	}

	return ""
}

func isKey(toks []jsTok, i int) bool {
	return (isPunct(toks, i-1, "{") || isPunct(toks, i-1, ",")) && isPunct(toks, i+1, ":")
}

// enclosing is the index of the bracket that holds the token at i, or -1.
func enclosing(toks []jsTok, i int) int {
	depth := 0

	for j := i - 1; j >= 0; j-- {
		if toks[j].kind != 'p' {
			continue
		}

		switch toks[j].text {
		case ")", "]", "}":
			depth++
		case "(", "[", "{":
			if depth == 0 {
				return j
			}

			depth--
		}
	}

	return -1
}

// isDataKey is a `session` key of an object literal that holds data: not a pattern that reads the property, a switch
// body or a block.
func isDataKey(toks []jsTok, i int) bool {
	if !isKey(toks, i) {
		return false
	}

	o := enclosing(toks, i)
	if o < 0 || toks[o].text != "{" || !dataLiteralStart(toks, o) {
		return false
	}

	for ; o >= 0; o = enclosing(toks, o) {
		if makesPattern(toks, o) {
			return false
		}
	}

	return true
}

// makesPattern says the bracket at o is unclosed or is a binding or assignment pattern, or parameters, by what follows it.
func makesPattern(toks []jsTok, o int) bool {
	c := closer(toks, o)

	switch {
	case c < 0:
		return true
	case toks[o].text == "(":
		return isPunct(toks, c+1, "=>") || isPunct(toks, c+1, "{")
	}

	return isPunct(toks, c+1, "=") || isWord(toks, c+1, "of") || isWord(toks, c+1, "in")
}

func isWord(toks []jsTok, i int, text string) bool {
	return i >= 0 && i < len(toks) && toks[i].kind == 'i' && toks[i].text == text
}

// dataLiteralStart is whether the `{` at o can only open an object literal: an expression position.
func dataLiteralStart(toks []jsTok, o int) bool {
	for _, p := range []string{"(", "[", ",", "=", ":"} {
		if isPunct(toks, o-1, p) {
			return true
		}
	}

	return isWord(toks, o-1, "return") && !isMemberName(toks, o-1)
}

const sessionKeyMsg = "`session` is allowed only as a `session:` key of an object literal; reading it, a shorthand " +
	"`{session}`, a computed key and a destructuring are refused"

func judgeTok(toks []jsTok, i int, declared *declSet) string { //nolint:gocyclo // token patterns
	t := toks[i]

	switch {
	case t.text == "session" && (t.kind == 'i' || t.kind == 's' && t.plain) && isDataKey(toks, i):
		return ""
	case t.kind == 'i' && t.text == "session":
		return sessionKeyMsg
	case t.kind == 'i' && bannedNames[t.text]:
		return "`" + t.text + "` is not allowed"
	case t.kind == 's' && isKey(toks, i) && t.text == "session":
		return sessionKeyMsg
	case t.kind == 's' && isKey(toks, i) && (!t.plain || bannedNames[t.text]):
		return "a property key that is escaped or `" + t.text + "` is not allowed"
	case t.kind == 'i' && t.text == "tabs":
		return judgeTabs(toks, i)
	case t.kind == 'i' && t.text == "goto" && isMemberName(toks, i) && isPunct(toks, i+1, "("):
		return judgeGoto(toks, i+len("()"))
	case t.kind == 'i':
		return judgeName(toks, i, declared)
	case t.kind == 'p' && t.text == "[":
		return judgeBracket(toks, i)
	}

	return ""
}

// judgeName allows an undeclared name only as a root of the allowed list.
func judgeName(toks []jsTok, i int, declared *declSet) string {
	name := toks[i].text

	if isMemberName(toks, i) || isKey(toks, i) || jsKeywords[name] || declared.has(name, i) {
		return ""
	}

	members, ok := roots[name]

	switch {
	case !ok:
		return "`" + name + "` is not a name the eval may use: " + msgUndeclared
	case name == "page" && !isPunct(toks, i+1, "."):
		return "`page` is used only as `page.method`"
	case members == nil:
		return ""
	case !isPunct(toks, i+1, ".") || i+2 >= len(toks) || !members[toks[i+2].text]:
		return "`" + name + "` takes only " + strings.Join(sortedKeys(members), ", ")
	}

	return ""
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}

	slices.Sort(out)

	return out
}

func judgeTabs(toks []jsTok, i int) string {
	const use = "`tabs` takes only new(url) and open(url)"

	if isPunct(toks, i-1, ".") {
		return use
	}

	for _, fn := range []string{"new", "open"} {
		if j := after(toks, i, "tabs", ".", fn, "("); j >= 0 {
			return judgeGoto(toks, j)
		}
	}

	return use
}

func judgeGoto(toks []jsTok, i int) string {
	const why = "`goto` takes a string that starts with a full origin: the argument begins with a quoted or template " +
		"string whose literal text starts with http:// or https://, the host and a literal port if any, followed by / " +
		"before anything is appended or interpolated; a complete origin alone in a plain string also passes. A variable " +
		"holding the start of the URL is refused. To walk routes, loop in one eval over a list of suffixes and call " +
		"page.goto(`http://127.0.0.1:PORT/patrol${route}`) with the real port written literally"

	if i >= len(toks) || toks[i].kind != 's' {
		return why
	}

	u := toks[i]
	rest := strings.TrimPrefix(strings.TrimPrefix(u.text, "https://"), "http://")

	switch {
	case !gotoOrigin.MatchString(u.text):
		return why
	case !u.plain && !strings.ContainsAny(rest, "/?#"):
		return why
	case !strings.ContainsAny(rest, "/?#") && !isPunct(toks, i+1, ")") && !isPunct(toks, i+1, ","):
		return why
	}

	return ""
}

// judgeBracket lets `x[n]` through for a number literal n; any other index, and a computed key after `{` or `,`, builds
// a name at runtime.
func judgeBracket(toks []jsTok, i int) string {
	end := closer(toks, i)
	if end < 0 {
		return msgBrackets
	}

	switch {
	case isValueEnd(toks[:i]):
		if end == i+len("[]") && toks[i+1].kind == 'n' {
			return ""
		}

		return "a computed property name is not allowed"
	case (isPunct(toks, i-1, "{") || isPunct(toks, i-1, ",")) && isPunct(toks, end+1, ":"):
		return "a computed property key is not allowed"
	}

	return ""
}

// JudgeLaneBrowser is JudgeTesterBrowser for an eval a coder runs on its lane's page at laneAddr, the only origin it names:
// patrol's own page, by its ports in webPorts, is refused first, and so is any `tabs`, which would list the user's tabs.
func JudgeLaneBrowser(code string, webPorts []int, laneAddr string) Decision {
	if ReachesWeb(code, webPorts) {
		return Decision{Verdict: Deny, Reason: WebMsg}
	}

	if toks, err := lexJS(code); err == nil && slices.ContainsFunc(toks, func(t jsTok) bool { return t.kind == 'i' && t.text == "tabs" }) {
		return Decision{Verdict: Deny, Reason: "patrol policy: `tabs` is not allowed in a lane eval: it would list the user's tabs"}
	}

	host, portText, err := net.SplitHostPort(laneAddr)
	port, perr := strconv.Atoi(portText)

	if err != nil || perr != nil {
		return Decision{Verdict: Deny, Reason: fmt.Sprintf("patrol policy: the lane's page address %q has no port", laneAddr)}
	}

	if host == "::1" { // the live page's host alone: patrol's page and the other lanes' previews are on 127.0.0.1
		origin := "http://" + laneAddr

		return judgeOrigins(code, origin, func(named, _ string) bool { return named == origin })
	}

	return JudgeTesterBrowser(code, port, port)
}
