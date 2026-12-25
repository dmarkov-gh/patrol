package gate

import (
	"cmp"
	"path"
	"regexp"
	"slices"
	"strings"
)

// word is one argument after quote removal; Expands marks text the shell would still change, so a policy cannot
// trust it: $var, `…`, an unquoted glob or tilde. Glob: the only expansion is an unquoted `*`, `?` or `[`.
type word struct {
	Text    string
	Expands bool
	Glob    bool
	FakeVar bool // a $ in Text is quoted or escaped, or a literal runs on into a $name
	Owner   int  // a redirect target: the index in Cmds of the command it follows
}

// command is one simple command of a call; Sep is the operator before it: "" for the first, "|", "&&", "||", ";",
// "&" or "\n".
type command struct {
	Sep       string
	Assigns   bool     // leading VAR=value words
	Redirects bool     // a redirect target belongs to it, even with no words
	Redir     bool     // any redirect follows it, `2>&1` and /dev/null included
	Vars      []string // the texts of Assigns
	Words     []word
}

// call is a Bash tool command split into simple commands. Complex marks constructs the splitter does not follow
// (substitution, subshells, heredocs, control flow); Redirect, any redirect of a stream to a file.
type call struct {
	Cmds        []command
	Complex     bool
	Redirect    bool
	Targets     []word            // the files Redirect names
	AnyRedirect bool              // /dev/null and 2>&1 included
	CrudeUnread bool              // a crudeSplit text has a redirect, paren, brace, backtick, or quote or `\` plus a separator or newline
	Background  bool              // a command ends in &
	DashDup     bool              // an unquoted `-word` follows `>&` or `<&`
	NulEscape   bool              // a $'…' escape is or may be a NUL
	Group       bool              // a paren subshell or brace group
	Loop        bool              // holds a for, select, while or until loop
	NamesTmpdir bool              // the identifier TMPDIR occurs other than as $TMPDIR or ${TMPDIR}
	HiddenSub   bool              // a substitution kept as text in a subscript or arithmetic that a builtin evaluates
	ArithAssign bool              // arithmetic that assigns a trusted variable
	Coprocs     []word            // the names of coproc clauses
	Subs        []string          // the commands of $(…) and `…`, judged on their own
	CmdDocs     map[int]string    // the index in Cmds of a command split out of a heredoc body to that heredoc's reader
	SubDocs     map[string]string // the same for a Subs entry
	Text        string            // the source without the data heredoc bodies
}

func keywords() map[string]bool {
	return map[string]bool{
		"if": true, "then": true, "elif": true, "else": true, "fi": true, "for": true, "while": true, "until": true,
		"do": true, "done": true, "case": true, "esac": true, "select": true, "function": true, "time": true, "!": true,
		"coproc": true, "in": true,
	}
}

const (
	maxHeredocDepth = 2 // heredoc bodies split on the way to one
	sepAnd          = "&&"
)

// unescapeBody drops the backslashes the shell removes from an unquoted heredoc body: before $, ` , \ and a newline.
func unescapeBody(s string, quoted bool) string {
	if quoted {
		return s
	}

	var b strings.Builder

	rs := []rune(s)

	for i := 0; i < len(rs); i++ {
		switch {
		case rs[i] != '\\' || i+1 == len(rs):
			b.WriteRune(rs[i])
		case rs[i+1] == '\n':
			i++
		case strings.ContainsRune("$`\\", rs[i+1]):
			i++

			b.WriteRune(rs[i])
		default:
			b.WriteRune(rs[i])
		}
	}

	return b.String()
}

// dataOwner says the command reads its heredoc as data: a heredocReaders word, or git commit with its message on
// stdin.
func dataOwner(ws []word) bool {
	if len(ws) == 0 || ws[0].Expands {
		return false
	}

	if heredocReaders()[ws[0].Text] {
		return true
	}

	return ws[0].Text == "git" && len(ws) >= 2 && ws[1].Text == "commit" && !ws[1].Expands && messageFromStdin(ws)
}

func messageFromStdin(ws []word) bool {
	for k, w := range ws {
		if w.Text == "--file=-" || w.Text == "-F" && k+1 < len(ws) && ws[k+1].Text == "-" {
			return true
		}
	}

	return false
}

func heredocReaders() map[string]bool {
	return map[string]bool{"cat": true, "tee": true, "python": true, "python3": true}
}

func isAssign(s string) bool {
	name, _, ok := strings.Cut(s, "=")

	name = strings.TrimSuffix(name, "+")
	if !ok || name == "" {
		return false
	}

	return asciiName(name)
}

// isDigits: a shell reads only ASCII digits as a descriptor; any other script's digit names a command.
func isDigits(s string) bool {
	if s == "" {
		return false
	}

	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}

	return true
}

// unknownArg stands for a word the shell expands or a wrapper supplies.
const unknownArg = "$UNKNOWN"

// unwrap peels the wrappers that run the command after them: the commands they run, an env -S line to split again,
// or drops when env takes PATROL_SESSION away; unnamed, for a session with no name, peels that env too.
func unwrap(texts []string, unnamed bool) (bodies [][]string, line string, drops bool) {
	for len(texts) > 0 {
		base, rest := path.Base(texts[0]), texts[1:]

		switch base {
		case wordCmd, wordExec, wordNohup, wordBuiltin, wordTime, wordSudo, "nice", "timeout", "stdbuf", wordNoglob:
			if base == wordCmd && len(rest) > 0 && (rest[0] == "-v" || rest[0] == "-V") {
				return nil, "", false
			}

			texts = texts[skipOptions(asWords(texts), 1, base):]
		case "ionice":
			texts = texts[ioniceCmd(rest)+1:]
		case cmdEnv:
			if !unnamed && envDrops(rest) {
				return nil, "", true
			}

			ws := asWords(texts)
			if l, _, ok := envSplit(ws); ok && l != "" {
				return nil, l, false
			}

			texts = rest[envOpts(ws[1:]).cmd:]
		case "xargs":
			texts = xargsCmd(rest)
		case "find":
			return findBodies(rest, unnamed)
		default:
			return [][]string{texts}, "", false
		}
	}

	return nil, "", false
}

func asWords(texts []string) []word {
	ws := make([]word, len(texts))
	for i, t := range texts {
		ws[i] = word{Text: t}
	}

	return ws
}

// ioniceCmd is the index in args of ionice's command.
func ioniceCmd(args []string) int {
	i := 0
	for i < len(args) && strings.HasPrefix(args[i], "-") {
		if slices.Contains([]string{"-c", "-n", "--class", "--classdata"}, args[i]) {
			i++
		}

		i++
	}

	return min(i, len(args))
}

// xargsCmd is the command xargs runs: its replace string and the words it appends are unknown.
//

func xargsCmd(args []string) []string {
	repl := ""
	i := 0

	for i < len(args) && strings.HasPrefix(args[i], "-") && args[i] != "-" {
		a := args[i]
		i++

		switch {
		case a == "--":
			i = len(args) + 1
		case a == "-I" || a == "-J":
			if i < len(args) {
				repl = args[i]
			}

			i++
		case strings.HasPrefix(a, "-I") || strings.HasPrefix(a, "-J"):
			repl = a[2:]
		case strings.HasPrefix(a, "-i"):
			repl = cmp.Or(a[2:], "{}")
		case strings.HasPrefix(a, "--replace"):
			_, v, _ := strings.Cut(a, "=")
			repl = cmp.Or(v, "{}")
		case slices.Contains(xargsValue(), a) || slices.Contains([]string{"-R", "-S", "--arg-file", "--delimiter",
			"--max-args", "--max-procs", "--max-chars", "--max-lines", "--process-slot-var"}, a):
			i++
		}
	}

	if i > len(args) {
		i = slices.Index(args, "--") + 1
	}

	return withUnknown(args[i:], repl)
}

// withUnknown marks the words holding repl, `{}` included, and appends one for the arguments a runner adds.
func withUnknown(args []string, repl string) []string {
	out := make([]string, 0, len(args)+1)

	for _, a := range args {
		if strings.Contains(a, "{}") || strings.HasPrefix(a, ":::") || repl != "" && strings.Contains(a, repl) {
			a = unknownArg
		}

		out = append(out, a)
	}

	return append(out, unknownArg)
}

// findBodies unwraps each command find runs.
func findBodies(args []string, unnamed bool) (bodies [][]string, line string, drops bool) {
	for _, e := range findExecs(args) {
		b, l, d := unwrap(e, unnamed)
		if d || l != "" {
			return nil, l, d
		}

		bodies = append(bodies, b...)
	}

	return bodies, "", false
}

// findExecs are the commands of find's -exec, -execdir, -ok and -okdir.
func findExecs(args []string) [][]string {
	var out [][]string

	for i := 0; i < len(args); i++ {
		if !slices.Contains([]string{"-exec", "-execdir", "-ok", "-okdir"}, args[i]) {
			continue
		}

		j := i + 1
		for j < len(args) && args[j] != ";" && args[j] != "+" {
			j++
		}

		out = append(out, withUnknown(args[i+1:j], ""))
		i = j
	}

	return out
}

// readers take a patrol path as data: they neither run nor copy it.
func readers() []string {
	return []string{"grep", "egrep", "fgrep", "rg", "ls", "stat", "file", "wc", "which", "git", wordGo, "make", wordEcho, wordPrintf}
}

// readsWrapper is a bare cat, head or tail whose every patrol path is the scripts/patrol wrapper.
func readsWrapper(cmd string, rest []string) bool {
	if cmd != "cat" && cmd != "head" && cmd != "tail" {
		return false
	}

	return !slices.ContainsFunc(rest, func(t string) bool {
		p := path.Clean(t)

		return isPatrolPath(t) && (path.Base(p) != patrolBin || path.Base(path.Dir(p)) != "scripts")
	})
}

// scriptPackage is the index in rest of a `./internal/patrol` PKG operand of scripts/withdrafts or scripts/onbase, -1
// otherwise.
func scriptPackage(cmd string, rest []string) int {
	i := 0

	switch cmd {
	case "scripts/withdrafts":
		for i < len(rest) && rest[i] == "--draft" {
			i += 2
		}
	case "scripts/onbase":
	default:
		return -1
	}

	i++ // W precedes PKG

	if i < len(rest) && rest[i] == "./internal/patrol" {
		return i
	}

	return -1
}

// patrolPathArg is the index of the first patrol path in cmd's arguments, scriptPackage's operand aside, -1 for none.
func patrolPathArg(cmd string, rest []string) int {
	pkg := scriptPackage(cmd, rest)

	for i, t := range rest {
		if i != pkg && isPatrolPath(t) {
			return i
		}
	}

	return -1
}

var urlSchemeRE = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.-]*)://`)

// isURL is a scheme:// word other than file whose `scheme:` element survives path.Clean, so `..` cannot reach a file.
func isURL(t string) bool {
	m := urlSchemeRE.FindStringSubmatch(t)
	if len(m) < 2 || strings.EqualFold(m[1], "file") {
		return false
	}

	first, _, _ := strings.Cut(path.Clean(t), "/")

	return first == m[1]+":"
}

// isPatrolPath is a path word naming the binary; a URL, a `pages/patrol` or `features/patrol` directory and a word ending in `/` are not.
func isPatrolPath(t string) bool {
	if t == unknownArg || isURL(t) || !strings.Contains(t, "/") || strings.HasSuffix(t, "/") {
		return false
	}

	parent := path.Base(path.Dir(t))

	return isPatrolName(path.Base(t)) && parent != "pages" && parent != "features"
}

func isPatrolName(base string) bool {
	pid, next := strings.CutPrefix(base, patrolNext)

	return slices.Contains([]string{patrolBin, patrolPrev, patrolPreview, patrolBase, patrolLanded}, base) || next && isDigits(pid)
}
