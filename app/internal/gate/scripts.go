package gate

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func isScript(w string, env *Env) bool {
	return strings.HasPrefix(w, "scripts/") || strings.HasPrefix(w, "./scripts/") || slices.Contains(env.Gateways, strings.TrimPrefix(w, "./"))
}

// scriptsPlain refuses a scripts/* or gateway call that is not one plain command: it would miss excludedCommands.
func scriptsPlain(c *call, cmd string, env *Env, nested bool) (Decision, bool) {
	for _, sc := range c.Cmds {
		if len(sc.Words) == 0 {
			continue
		}

		if t := skipWrappers(sc.Words); t > 0 && t < len(sc.Words) && rootTool(sc.Words[t].Text, env) {
			return plainDeny(c, cmd, sc, env), false
		}

		if !isScript(sc.Words[0].Text, env) {
			continue
		}

		d := scriptDecision(c, cmd, sc, env, nested)
		if d.Verdict == Deny {
			return d, false
		}
	}

	return Decision{}, true
}

func scriptDecision(c *call, cmd string, sc command, env *Env, nested bool) Decision {
	plain := !nested && len(c.Cmds) == 1 && !c.AnyRedirect && !sc.Assigns && !strings.HasPrefix(sc.Words[0].Text, "./")
	if plain && len(c.Subs) == 0 && (strings.Contains(cmd, "$") || sandboxMarked(cmd)) {
		return Decision{Verdict: Deny, Reason: sandboxReason(cmd)}
	}

	if !plain || c.Complex {
		return plainDeny(c, cmd, sc, env)
	}

	return outsideRoot(sc.Words[0].Text, env)
}

// workerPlain refuses a call of the worker's bin/patrol that is not one plain command, in cmd or in a substitution.
func workerPlain(cmd string, env *Env, depth int) Decision {
	if depth > maxApplyDepth {
		return Decision{Verdict: Deny, Reason: plainMsg}
	}

	c := split(cmd)

	for _, sub := range c.Subs {
		if d := workerPlain(sub, env, depth+1); d.Verdict == Deny {
			return d
		}
	}

	for _, sc := range c.Cmds {
		if d := workerCmd(&c, cmd, sc, env, depth); d.Verdict == Deny {
			return d
		}
	}

	return Decision{}
}

// workerCmd is the verdict on one command of a call: only a bin/patrol command can be refused.
func workerCmd(c *call, cmd string, sc command, env *Env, depth int) Decision {
	t := skipWrappers(sc.Words)
	if t >= len(sc.Words) || sc.Words[t].Text != env.Root+"/bin/"+patrolBin {
		return Decision{}
	}

	single := len(c.Cmds) == 1 && !c.AnyRedirect && !sc.Assigns

	return workerDecision(c, cmd, single, single && depth == 0 && t == 0)
}

// workerDecision refuses a bin/patrol command; single: nothing else in the call, plain: also unwrapped at its top.
func workerDecision(c *call, cmd string, single, plain bool) Decision {
	switch {
	case plain && len(c.Subs) == 0 && (strings.Contains(cmd, "$") || sandboxMarked(cmd)):
		return Decision{Verdict: Deny, Reason: sandboxReason(cmd)}
	case plain && !c.Complex:
		return Decision{}
	case single && len(c.Subs) > 0:
		return Decision{Verdict: Deny, Reason: substReason(cmd)}
	}

	return Decision{Verdict: Deny, Reason: plainMsg}
}

// rootTool reports scripts/patrol or a gateway, the tools that run unsandboxed from the root.
func rootTool(w string, env *Env) bool {
	w = strings.TrimPrefix(w, "./")

	return w == "scripts/patrol" || slices.Contains(env.Gateways, w)
}

// rootCd refuses a cd, pushd or popd of an issue step unless it is a cd or pushd to the root by a literal absolute path.
func rootCd(c *call, env *Env) Decision {
	if !env.RootStep {
		return Decision{}
	}

	for i, sc := range c.Cmds {
		if !dirChange(sc) {
			continue
		}

		if sc.Words[0].Text != "popd" && len(sc.Words) == 2 && !sc.Words[1].Expands &&
			filepath.IsAbs(sc.Words[1].Text) && realPath(sc.Words[1].Text) == realPath(env.Root) {
			continue
		}

		return cdRefusal(c, i, env)
	}

	return Decision{}
}

// cwdRefusal is the cwd refusal for the scope refusal d of a cd chain or relative `go -C`; d stays when the call's own target was refused.
func cwdRefusal(c *call, env *Env, d Decision) Decision {
	if !env.RootStep || env.ScopeMsg == "" || d.Reason == protectMsg || !strings.HasPrefix(d.Reason, strings.TrimSuffix(env.ScopeMsg, guide)) {
		return Decision{}
	}

	if namedRefused(c, env) {
		return Decision{}
	}

	if r := rootCd(c, env); r.Verdict == Deny {
		return r
	}

	if len(c.Cmds) == 1 && !c.Complex {
		return goDirRefusal(c.Cmds[0].Words, env)
	}

	return Decision{}
}

// namedRefused: the scope refuses a target named by an absolute path or a cd dir, not one left relative to the cwd.
func namedRefused(c *call, env *Env) bool {
	targets, _ := writeTargets(c, []string{env.Cwd}, shellState{tmpSet: env.tmpdirSet, site: env.Protected})

	return slices.ContainsFunc(targets, func(t target) bool {
		return checkTarget(t, env).Verdict == Deny && (filepath.IsAbs(t.text) || t.base != env.Cwd)
	})
}

// goDirRefusal is the cwd refusal of `go -C DIR …` with a relative DIR, with the call in the lane as its Rerun.
func goDirRefusal(w []word, env *Env) Decision {
	if len(w) < 4 || w[0].Text != "go" || w[1].Text != "-C" || w[2].Expands || filepath.IsAbs(w[2].Text) {
		return Decision{}
	}

	d := Decision{Verdict: Deny, Reason: "patrol policy: an issue step's cwd stays " + env.Root +
		": name the worktree by its literal absolute path, `go -C ABS build ./...`, or use `make -C W`" + guide}

	if env.StepLane == "" || slices.ContainsFunc(w[3:], func(x word) bool { return x.Expands }) {
		return d
	}

	text := "go -C " + hintQuote(filepath.Join(env.StepLane, w[2].Text)) + " " + quoteWords(w[3:])
	d.Reason = strings.TrimSuffix(d.Reason, guide) + rerunLine(text, drops{}) + guide

	return d
}

const loopCause = ". A for or while loop cannot be restated without `cd`: use absolute paths or `git -C W`"

// cdRefusal refuses the cd of Cmds[i] with the format check for Prettier, else its Rerun or a loop as the cause of none.
func cdRefusal(c *call, i int, env *Env) Decision {
	var hint string

	if prettierCall(c.Cmds) {
		hint = prettierHint(env)
	} else {
		hint = rerunLine(rerunText(c, i, env))
		if hint == "" && c.Loop {
			hint = loopCause
		}
	}

	return Decision{Verdict: Deny, Reason: "patrol policy: an issue step's cwd stays " + env.Root +
		": read the worktree with `git -C W`, `make -C W`, `npm --prefix W` and absolute paths, never `cd`" +
		hint + guide}
}

// cdDir is the absolute dir of a plain cd; false for a `~/` one when the home dir is unknown.
func cdDir(sc command, env *Env) (string, bool) {
	w := sc.Words[1]
	dir := w.Text

	switch {
	case homeDir(w):
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", false
		}

		dir = filepath.Join(home, w.Text[2:])
	case !filepath.IsAbs(dir):
		dir = filepath.Join(env.Cwd, dir)
	}

	return filepath.Clean(dir), true
}

// homeDir: w is `~/` followed by literal path characters.
func homeDir(w word) bool {
	return w.Expands && !w.Glob && strings.HasPrefix(w.Text, "~/") && hintSafe(w.Text[2:], "")
}

// drops are the redirects a Rerun leaves out besides `2>/dev/null`: merged is `2>&1`, stdout one to /dev/null.
type drops struct {
	merged, stdout bool
}

// rerunText is the call without the cd of Cmds[i], the rest restated, "" when one cannot be.
func rerunText(c *call, i int, env *Env) (string, drops) {
	rc, dropped, ok := restateCall(c, i)
	if !ok {
		return "", drops{}
	}

	cc := *rc
	cc.Cmds = withVars(rc.Cmds)

	if !rerunnable(&cc, i) {
		return "", drops{}
	}

	return restateChain(&cc, i, env), dropped
}

// prettierCall: a command of cmds runs the Prettier binary, directly or as node's script.
func prettierCall(cmds []command) bool {
	return slices.ContainsFunc(cmds, func(sc command) bool {
		if len(sc.Words) == 0 {
			return false
		}

		switch filepath.Base(sc.Words[0].Text) {
		case "prettier":
			return true
		case "node":
			i := slices.IndexFunc(sc.Words[1:], func(w word) bool { return !strings.HasPrefix(w.Text, "-") })

			return i >= 0 && filepath.Base(sc.Words[i+1].Text) == "prettier.cjs"
		}

		return false
	})
}

func prettierHint(env *Env) string {
	ui := "W/ui"
	if env.StepLane != "" {
		ui = hintQuote(filepath.Join(env.StepLane, "ui"))
	}

	return ". Prettier resolves its plugin from the cwd: run `npm --prefix " + ui + " run format:check`"
}

// restateChain is the commands of c without its cds, each later cd changing the dir the rest is restated for; "" when one cannot be.
func restateChain(c *call, i int, env *Env) string {
	var out strings.Builder

	cur := i

	for j, sc := range c.Cmds {
		if j == i || droppable(c.Cmds, j) {
			continue
		}

		if j > i && dirChange(sc) {
			if !laterCd(c.Cmds, j) {
				return ""
			}

			cur = dirAfter(c.Cmds, cur, j)

			continue
		}

		sep := lead(c.Cmds, cur, j)

		text := restateCmd(c, cur, j, env)
		if text == "" || !restateSep(sep, sc) {
			return ""
		}

		if out.Len() > 0 {
			out.WriteString(sepText(sep))
		}

		out.WriteString(text)
	}

	return out.String()
}

// dirAfter is the cd in force after Cmds[j]: a cd to /dev/null fails and keeps Cmds[cur].
func dirAfter(cmds []command, cur, j int) int {
	if cmds[j].Words[1].Text == devNull {
		return cur
	}

	return j
}

// lead is the separator before Cmds[j] in the restated call: the cd's own for the command right after it.
func lead(cmds []command, cur, j int) string {
	if j == cur+1 {
		return cmds[cur].Sep
	}

	return cmds[j].Sep
}

// laterCd: Cmds[j] is a plain cd to an absolute or `~/` dir, chained in order with the command after it; a restated call drops it.
func laterCd(cmds []command, j int) bool {
	sc := cmds[j]

	return plainCd(sc) && (filepath.IsAbs(sc.Words[1].Text) || homeDir(sc.Words[1])) && !sc.Redir && chainSep(sc.Sep) &&
		(j+1 == len(cmds) || chainSep(cmds[j+1].Sep))
}

// restateSep: sep chains or pipes sc in order, or is the `||` of a literal echo.
func restateSep(sep string, sc command) bool {
	return chainSep(sep) || sep == "|" || sep == "||" && literalEcho(sc)
}

// rerunLine is the Rerun text of a restated call, "" when nothing is left of it.
func rerunLine(text string, dropped drops) string {
	var names []string

	if dropped.merged {
		names = append(names, "`2>&1`")
	}

	if dropped.stdout {
		names = append(names, "`>/dev/null`")
	}

	switch {
	case text == "":
		return ""
	case len(names) > 0:
		return ". Rerun without " + strings.Join(names, " and ") + ": `" + text + "`"
	}

	return ". Rerun: `" + text + "`"
}

// restateCall is c with bare `$`s escaped and its redirects to /dev/null and `2>&1` dropped while its words stay,
// a stdout one only when nothing less will do.
func restateCall(c *call, i int) (*call, drops, bool) {
	rc := c
	if c.Complex {
		cc := split(escapeDollars(c.Text))
		if cc.Complex || !sameWords(c, &cc) {
			return nil, drops{}, false
		}

		rc = &cc
	}

	if !otherRedir(rc, i) {
		return rc, drops{}, true
	}

	quiet := strings.ReplaceAll(rc.Text, "2>/dev/null", "")
	mute := quiet

	for _, r := range []string{"&>", "1>", ">"} {
		mute = strings.ReplaceAll(strings.ReplaceAll(mute, r+devNull, ""), r+" "+devNull, "")
	}

	for _, try := range []struct {
		text    string
		dropped drops
	}{
		{quiet, drops{}},
		{strings.ReplaceAll(quiet, "2>&1", ""), drops{merged: true}},
		{mute, drops{stdout: true}},
		{strings.ReplaceAll(mute, "2>&1", ""), drops{merged: true, stdout: true}},
	} {
		cc := split(try.text)
		if !cc.Complex && sameWords(rc, &cc) && !otherRedir(&cc, i) {
			return &cc, try.dropped, true
		}
	}

	return nil, drops{}, false
}

// otherRedir: a command of c but Cmds[i] has a redirect.
func otherRedir(c *call, i int) bool {
	for j, sc := range c.Cmds {
		if j != i && sc.Redir {
			return true
		}
	}

	return false
}

// escapeDollars puts a backslash before each `$` that no name, brace or parenthesis follows: text in a double quote.
func escapeDollars(s string) string {
	var b strings.Builder

	for k := range len(s) {
		if s[k] == '$' && (k == 0 || s[k-1] != '\\') && (k+1 == len(s) || strings.IndexByte("|\" )/.,]\t", s[k+1]) >= 0) {
			b.WriteByte('\\')
		}

		b.WriteByte(s[k])
	}

	return b.String()
}

// sameWords: a and b split into the same commands, separators, assignments and words.
func sameWords(a, b *call) bool {
	return slices.EqualFunc(a.Cmds, b.Cmds, func(x, y command) bool {
		return x.Sep == y.Sep && x.Assigns == y.Assigns && slices.Equal(x.Vars, y.Vars) &&
			slices.EqualFunc(x.Words, y.Words, func(v, w word) bool {
				return v.Text == w.Text && v.Expands == w.Expands && v.Glob == w.Glob
			})
	})
}

// rerunnable: Cmds[i] is a plain cd chained in order with the command after it; only the cd may redirect.
func rerunnable(c *call, i int) bool {
	if c.Complex || i+1 >= len(c.Cmds) || !plainCd(c.Cmds[i]) {
		return false
	}

	for j, sc := range c.Cmds {
		if j != i && sc.Redir {
			return false
		}
	}

	return chainSep(c.Cmds[i].Sep) && chainSep(c.Cmds[i+1].Sep)
}

// droppable: Cmds[j] is a bare `true` or a bare literal assignment, chained in order, with no redirect.
func droppable(cmds []command, j int) bool {
	sc := cmds[j]
	if sc.Redir || sc.Redirects || !chainSep(sc.Sep) || j+1 < len(cmds) && !chainSep(cmds[j+1].Sep) {
		return false
	}

	if sc.Assigns {
		return bareVars(sc) != nil
	}

	return len(sc.Words) == 1 && sc.Words[0].Text == "true" && !sc.Words[0].Expands
}

// bareVars are the NAME=value pairs of a command that is only literal assignments, nil otherwise.
func bareVars(sc command) map[string]string {
	if !sc.Assigns || len(sc.Words) > 0 || sc.Redir || sc.Redirects {
		return nil
	}

	out := make(map[string]string, len(sc.Vars))

	for _, v := range sc.Vars {
		name, val, ok := strings.Cut(v, "=")
		if !ok || !asciiName(name) || !hintSafe(val, "") {
			return nil
		}

		out[name] = val
	}

	return out
}

// withVars is cmds with each `$NAME` of a later word replaced by its literal value; an unknown name stays expanded.
func withVars(cmds []command) []command {
	out := slices.Clone(cmds)
	known := map[string]string{}

	for j := range out {
		if vars := bareVars(out[j]); vars != nil {
			maps.Copy(known, vars)

			continue
		}

		for _, v := range out[j].Vars {
			name, _, _ := strings.Cut(v, "=")
			delete(known, strings.TrimSuffix(name, "+"))
		}

		ws := slices.Clone(out[j].Words)

		for k, w := range ws {
			if t, ok := substVars(w, known); ok {
				ws[k].Text, ws[k].Expands = t, false
			}
		}

		out[j].Words = ws
	}

	return out
}

// substVars is the text of a `$NAME` word with every name known and the result safe to restate.
func substVars(w word, known map[string]string) (string, bool) {
	if !w.Expands || w.Glob || len(known) == 0 {
		return "", false
	}

	var b strings.Builder

	t := w.Text
	for t != "" {
		pre, rest, found := strings.Cut(t, "$")
		b.WriteString(pre)

		if !found {
			break
		}

		n := len(rest) - len(strings.TrimLeft(rest, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_"))

		val, ok := known[rest[:n]]
		if n == 0 || !ok {
			return "", false
		}

		b.WriteString(val)

		t = rest[n:]
	}

	return b.String(), hintSafe(b.String(), "")
}

// restateCmd is Cmds[j] of the call whose cd in force is Cmds[i], run without it.
func restateCmd(c *call, i, j int, env *Env) string {
	sc := c.Cmds[j]

	switch {
	case j > i && dirChange(sc):
		return ""
	case j > i && sc.Sep != "|":
		return segmentRerun(c.Cmds[i], &c.Cmds[j], env)
	case j > i && restatable(sc):
		return stageRerun(c.Cmds[i], sc, env)
	case restatable(sc):
		return quoteWords(sc.Words)
	}

	return ""
}

func chainSep(sep string) bool { return sep == "" || sep == "&&" || sep == ";" || sep == "\n" }

func sepText(sep string) string {
	switch sep {
	case "&&":
		return " && "
	case "|":
		return " | "
	case "||":
		return " || "
	}

	return "; "
}

// segmentRerun is a pipeline head without the cd: verbatim with an absolute -C, --prefix or path operands, else cdRerun.
func segmentRerun(cd command, next *command, env *Env) string {
	if !restatable(*next) {
		return ""
	}

	w := next.Words
	if len(w) > 2 && filepath.IsAbs(w[2].Text) &&
		(slices.Contains([]string{"git", "go", "make"}, w[0].Text) && w[1].Text == "-C" ||
			w[0].Text == "npm" && w[1].Text == "--prefix") || absoluteOnly(w[0].Text, w[1:]) {
		return quoteWords(w)
	}

	return cdRerun(cd, next, env)
}

// plainCd: `cd DIR` with a literal DIR or a `~/` one; its own redirects go with it.
func plainCd(sc command) bool {
	return len(sc.Words) == 2 && sc.Words[0].Text == "cd" && sc.Words[1].Text != "-" && !sc.Assigns &&
		(!sc.Words[1].Expands || homeDir(sc.Words[1]))
}

// restatable: a command with words, none expanded but a plain glob, no assignment or redirect.
func restatable(sc command) bool {
	return len(sc.Words) > 0 && !sc.Assigns && !sc.Redirects &&
		!slices.ContainsFunc(sc.Words, func(w word) bool { return w.Expands && (!w.Glob || !hintSafe(w.Text, "*?[]")) })
}

// cdRerun is next without the cd: git, go, make and npm take the directory as a flag, a cdFile tool before its
// relative operands, a cdPlain tool stays as written; "" for any other tool or an unrestatable next.
func cdRerun(cd command, next *command, env *Env) string {
	if next == nil || !restatable(*next) {
		return ""
	}

	dir, ok := cdDir(cd, env)
	if !ok {
		return ""
	}

	if dir == devNull || literalEcho(*next) { // a failed cd leaves the cwd the root
		return quoteWords(next.Words)
	}

	tool, args := next.Words[0].Text, next.Words[1:]

	if slices.Contains([]string{"git", "go", "make", "npm"}, tool) {
		return flagRerun(tool, args, dir)
	}

	switch cdToolKind(tool) {
	case cdPlain:
		return quoteWords(next.Words)
	case cdFile:
		return fileRerun(tool, args, dir)
	}

	return ""
}

// fileRerun is tool with dir before its relative path operands; "" when there is none to place.
func fileRerun(tool string, args []word, dir string) string {
	ops := prefixOperands(tool, args, dir)
	if ops == nil {
		return ""
	}

	return tool + " " + strings.Join(ops, " ")
}

const (
	cdOther = iota
	cdFile
	cdPlain
)

// cdToolKind: cdFile tools take file operands, which cdRerun prefixes with the cd directory; cdPlain tools ignore
// the cwd and stay as written; any other tool, a path to a binary included, has no Rerun.
func cdToolKind(tool string) int {
	switch tool {
	case "cat", "head", "tail", "wc", "nl", "ls", "grep", "egrep", "fgrep", "rg", "sed", "awk", "jq", "diff", "cmp",
		"comm", "find", "rm", "mv", "cp", "mkdir", "touch", "node":
		return cdFile
	case "date", "sleep", "printf", wordEcho, "tr":
		return cdPlain
	}

	return cdOther
}

// flagRerun is a git, go, make or npm command with dir as its -C or --prefix; "" when a glob would expand elsewhere.
func flagRerun(tool string, args []word, dir string) string {
	if hasGlob(args) {
		return ""
	}

	flag := "-C"
	if tool == "npm" {
		flag = "--prefix"
	}

	dir, args = joinC(dir, args, flag)

	return strings.TrimSpace(tool + " " + flag + " " + hintQuote(dir) + " " + quoteWords(args))
}

// joinC folds the leading literal `-C DIR` flags of args into dir in order; npm's `--prefix DIR` is relative to the cwd.
func joinC(dir string, args []word, flag string) (string, []word) {
	cwd := dir

	for len(args) >= 2 && args[0].Text == flag && !args[0].Expands && !args[1].Expands {
		switch {
		case filepath.IsAbs(args[1].Text):
			dir = filepath.Clean(args[1].Text)
		case flag == "-C":
			dir = filepath.Join(dir, args[1].Text)
		default:
			dir = filepath.Join(cwd, args[1].Text)
		}

		args = args[2:]
	}

	return dir, args
}

// argScan tracks which words of one tool's arguments are paths: search, a grep, rg, sed, awk or jq; pattern, its pattern or
// script still to come; value, the value of the previous option; expr, the expression of find; recursive, grep -r; operand, a path seen.
type argScan struct {
	tool      string
	search    bool
	pattern   bool
	value     bool
	expr      bool
	recursive bool
	operand   bool
}

func (op *argScan) walksCwd() bool {
	switch op.tool {
	case "rg", "ls":
		return !op.pattern
	case "grep", "egrep", "fgrep":
		return op.recursive && !op.pattern
	case "find":
		return true
	}

	return false
}

// hasGlob: a word of args is a glob, which a -C or --prefix would expand in the wrong directory.
func hasGlob(args []word) bool {
	return slices.ContainsFunc(args, func(w word) bool { return w.Glob })
}

func newScan(tool string) argScan {
	search := slices.Contains([]string{"grep", "egrep", "fgrep", "rg", "sed", "awk", "jq"}, tool)

	return argScan{tool: tool, search: search, pattern: search}
}

// absoluteOnly: a tool other than git, go, make and npm whose path operands are all absolute and at least one is given.
func absoluteOnly(tool string, args []word) bool {
	if slices.Contains([]string{"git", "go", "make", "npm"}, tool) {
		return false
	}

	op := newScan(tool)
	relative := false

	for _, a := range args {
		relative = op.isPath(a.Text) || relative
	}

	return op.operand && !relative
}

// stageRerun is a later stage of a pipeline: a file tool's relative path operands get the cd's dir, the rest stays.
func stageRerun(cd, sc command, env *Env) string {
	dir, ok := cdDir(cd, env)
	if !ok {
		return ""
	}

	stageTools := []string{"diff", "cmp", "comm", "cat", "head", "tail", "wc", "nl", "grep", "egrep", "fgrep", "rg", "awk"}

	tool := sc.Words[0].Text
	if dir == devNull || !slices.Contains(stageTools, tool) {
		return quoteWords(sc.Words)
	}

	ops, _, _ := prefixPaths(tool, sc.Words[1:], dir)

	return strings.Join(append([]string{hintQuote(tool)}, ops...), " ")
}

// prefixPaths puts dir before each relative path operand of args; prefixed: one was.
func prefixPaths(tool string, args []word, dir string) (out []string, op argScan, prefixed bool) {
	op = newScan(tool)
	out = make([]string, 0, len(args))

	for _, a := range args {
		t := a.Text
		if op.isPath(t) {
			t, prefixed = filepath.Join(dir, t), true
		}

		out = append(out, hintWord(a, t))
	}

	return out, op, prefixed
}

// prefixOperands puts dir before each relative path operand of args, or adds it to a path-less rg, ls, grep -r or find.
func prefixOperands(tool string, args []word, dir string) []string {
	out, op, prefixed := prefixPaths(tool, args, dir)

	switch {
	case prefixed:
	case op.operand || !op.walksCwd():
		return nil
	case tool == "find":
		out = append([]string{hintQuote(dir)}, out...)
	default:
		out = append(out, hintQuote(dir))
	}

	return out
}

// isPath reports whether t is a relative path operand and moves the state past it.
func (op *argScan) isPath(t string) bool {
	switch {
	case op.value:
		op.value = false
	case strings.HasPrefix(t, "-") && t != "-":
		op.option(t)
	case op.expr:
	case op.pattern:
		op.pattern = false
	case t == "-" || filepath.IsAbs(t):
		op.operand = true
	default:
		op.operand = true

		return true
	}

	return false
}

func (op *argScan) option(t string) {
	switch {
	case op.tool == "find":
		op.expr = op.expr || !slices.Contains([]string{"-H", "-L", "-P"}, t)
	case op.tool == "rg" && t == "--files":
		op.pattern = false
	case op.search && slices.Contains([]string{"-e", "-f", "--regexp", "--file"}, t):
		op.pattern, op.value = false, true
	default:
		op.recursive = op.recursive || op.grepRecursive(t)
		op.value = op.takesValue(t)
	}
}

func (op *argScan) takesValue(t string) bool {
	return slices.Contains([]string{"-m", "-A", "-B", "-C", "-g", "-t", "--include", "--exclude", "--glob"}, t) ||
		(op.tool == "head" || op.tool == "tail") && (t == "-n" || t == "-c") || op.tool == "awk" && (t == "-F" || t == "-v")
}

// grepRecursive: t is -r, -R, a short cluster holding one or a long recursive flag of a grep.
func (op *argScan) grepRecursive(t string) bool {
	if op.tool != "grep" && op.tool != "egrep" && op.tool != "fgrep" {
		return false
	}

	if strings.HasPrefix(t, "--") {
		return strings.HasSuffix(t, "recursive")
	}

	return strings.ContainsAny(t, "rR")
}

func quoteWords(ws []word) string {
	parts := make([]string, len(ws))
	for i, w := range ws {
		parts[i] = hintWord(w, w.Text)
	}

	return strings.Join(parts, " ")
}

// hintWord is t, the text of w, as written: a glob word bare but an --include= or --exclude= one, any other quoted when it needs it.
func hintWord(w word, t string) string {
	if w.Glob && !strings.HasPrefix(t, "--include=") && !strings.HasPrefix(t, "--exclude=") {
		return t
	}

	return hintQuote(t)
}

// hintSafe: s is not empty and holds only path and option characters and those of extra.
func hintSafe(s, extra string) bool {
	return s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_./:=@%+,-"+extra) == ""
}

// hintQuote quotes a word that holds anything but path and option characters.
func hintQuote(s string) string {
	if hintSafe(s, "") {
		return s
	}

	return shellQuote(s)
}

// outsideRoot refuses scripts/patrol and a gateway from a cwd other than the root: a copy elsewhere is not excluded from the sandbox.
func outsideRoot(w string, env *Env) Decision {
	if rootTool(w, env) && realPath(env.Cwd) != realPath(env.Root) {
		moved := ""
		if env.RootStep {
			moved = "; the cwd of this step has left the root by a `cd`"
		}

		return Decision{Verdict: Deny, Reason: "patrol policy: scripts/patrol and the gateways run only from " + env.Root +
			": a copy elsewhere would run outside the sandbox" + moved + "; `cd " + env.Root + "` as its own call first" + guide}
	}

	return Decision{}
}

// plainDeny refuses with substReason when the one command's fault is a substitution in a text.
func plainDeny(c *call, cmd string, sc command, env *Env) Decision {
	if len(c.Subs) > 0 && len(c.Cmds) == 1 && !c.AnyRedirect && !sc.Assigns {
		return Decision{Verdict: Deny, Reason: substReason(cmd)}
	}

	return Decision{Verdict: Deny, Reason: plainMsg + cdHint(c, env) + showHint(c)}
}

// cdHint tells how to drop the first cd of the call.
func cdHint(c *call, env *Env) string {
	for _, cc := range c.Cmds {
		if len(cc.Words) > 0 && cc.Words[0].Text == "cd" {
			if realPath(env.Cwd) == realPath(env.Root) {
				return " The cwd already is " + env.Root + ": drop the cd."
			}

			return " Run `cd " + env.Root + "` as its own call first."
		}
	}

	return ""
}

// showHint names the several-ID form when the call runs issue, part or review show.
func showHint(c *call) string {
	for _, cc := range c.Cmds {
		for i := 0; i+2 < len(cc.Words); i++ {
			group := cc.Words[i+1].Text
			if strings.TrimPrefix(cc.Words[i].Text, "./") == "scripts/patrol" &&
				slices.Contains([]string{wordIssue, wordPart, wordReview}, group) && cc.Words[i+2].Text == verbShow {
				return " `scripts/patrol " + group + " " + verbShow + "` takes several IDs in one call."
			}
		}
	}

	return ""
}

// literalEcho: a bare echo of words that expand to nothing.
func literalEcho(sc command) bool {
	return len(sc.Words) > 0 && sc.Words[0].Text == wordEcho && !sc.Assigns &&
		!slices.ContainsFunc(sc.Words, func(w word) bool { return w.Expands })
}

// searchOnly: a bare grep/rg in one plain pipeline: its words are data; rg --pre and --hostname-bin run a program.
func searchOnly(sc command, pipeline bool) bool {
	if !pipeline || sc.Assigns || len(sc.Words) == 0 ||
		!slices.Contains([]string{"grep", "egrep", "fgrep", "rg"}, sc.Words[0].Text) {
		return false
	}

	return !slices.ContainsFunc(sc.Words, func(w word) bool {
		return w.Expands || strings.HasPrefix(w.Text, "--pre") || strings.HasPrefix(w.Text, "--hostname-bin")
	})
}
