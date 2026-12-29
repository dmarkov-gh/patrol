package gate

import (
	"cmp"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

func xargsValue() []string {
	return []string{"-n", "-I", "-L", "-P", "-d", "-E", "-s", "-a"}
}

func writeInPlace() []string {
	return []string{"sed", "perl", "ruby"}
}

func writeLast() []string {
	return []string{"cp", "ln", "install", "rsync"}
}

func writeAll() []string {
	return []string{"rm", "rmdir", "mv", "touch", "truncate", "tee", "chmod", "unlink", "shred"}
}

func wrappers() []string {
	return []string{"xargs", "env", "command", "nice", "nohup", "time", "sudo", "timeout", "exec", "stdbuf", wordBuiltin, wordNoglob}
}

const relativeMsg = "; name every written file by its absolute path, a cd in the call does not count"

// target is a path a command writes, resolved against base; lost: an earlier cd to an unknown dir; tmp: still in $TMPDIR.
type target struct {
	text, base string
	pathspec   bool
	lost, tmp  bool
	patch      bool // a patch run in the dir base
	dir        bool // text may be a dir: tested as a file inside it

	sources []string // what cp, ln, install, rsync or mv put into text when it is a dir
}

const patchMsg = "patrol policy: patch, git apply and git am are refused in a repo: edit the files" + guide

// writesProtected reports a shell write to a protected path under the repos dir or, for an issue coder, in an issue
// lane, or a write outside env.Scope.
func writesProtected(c *call, env *Env, cands []string) Decision {
	targets, d := writeTargets(c, cands, shellState{tmpSet: env.tmpdirSet, site: env.Protected})
	if d.Verdict == Deny {
		return d
	}

	if scriptWritesProtected(c, env, cands) {
		return Decision{Verdict: Deny, Reason: scriptProtectMsg}
	}

	// Before the scope, whose refusal of another candidate dir would not name propose.
	if d := heldWrite(targets, env); d.Verdict == Deny {
		return d
	}

	for _, t := range targets {
		if d := checkTarget(t, env); d.Verdict == Deny {
			return d
		}
	}

	return Decision{}
}

const lanePatchMsg = "patrol policy: patch, git apply and git am are refused in an issue worktree: edit with Edit " +
	"or Write; a protected file changes only through `" + proposeCmd + "`" + guide

const laneContentsMsg = "patrol policy: a source ending in /, . or .. may copy protected files into the issue " +
	"worktree's root: name each copied file; a protected one changes only through `" + proposeCmd + "`" + guide

// heldWrite refuses an issue coder's shell write of a protected lane file.
func heldWrite(targets []target, env *Env) Decision {
	if !env.HoldLane {
		return Decision{}
	}

	for _, t := range targets {
		if d := heldTarget(t, env.Root); d.Verdict == Deny {
			return d
		}
	}

	return Decision{}
}

// heldTarget judges one target; judgeGit judges a git pathspec, and the scope refuses an expanding word.
func heldTarget(t target, root string) Decision {
	if t.pathspec || strings.ContainsAny(t.text, "$`") || strings.HasPrefix(t.text, "~") {
		return Decision{}
	}

	full := joinBase(t.base, t.text)

	if t.patch {
		if within(full, lanesDir(root)) {
			return Decision{Verdict: Deny, Reason: lanePatchMsg}
		}

		return Decision{}
	}

	if t.tmp && !filepath.IsAbs(t.text) {
		return Decision{}
	}

	return heldFile(t, full, root)
}

// heldFile judges what a target that is no patch writes at full.
func heldFile(t target, full, root string) Decision {
	if copiesContents(t.sources) && laneTop(full, root) {
		return Decision{Verdict: Deny, Reason: laneContentsMsg}
	}

	for _, p := range writtenPaths(t, full) {
		if d := heldPath(p, root); d.Verdict == Deny {
			return d
		}
	}

	return Decision{}
}

// copiesContents: a source ending in /, . or .. may put what it holds, not itself, into the destination.
func copiesContents(sources []string) bool {
	return slices.ContainsFunc(sources, func(s string) bool {
		last := s[strings.LastIndex(s, "/")+1:]

		return last == "" || last == "." || last == ".."
	})
}

// laneTop reports that dir is the root of an issue lane.
func laneTop(dir, root string) bool {
	return filepath.Dir(realPath(dir)) == realPath(lanesDir(root))
}

// writtenPaths are full,a file inside it for a dir target, and what its sources become in a dir.
func writtenPaths(t target, full string) []string {
	out := []string{full}
	if t.dir {
		out = append(out, filepath.Join(full, "x"))
	}

	if fi, err := os.Stat(full); strings.HasSuffix(t.text, "/") || err == nil && fi.IsDir() {
		for _, s := range t.sources {
			out = append(out, filepath.Join(full, filepath.Base(s)))
		}
	}

	return out
}

// heldPath refuses a protected lane file, the lane's .claude and local dirs, and a word that could expand to one.
func heldPath(p, root string) Decision {
	rel, ok := laneRel(p, root)
	if !ok {
		return Decision{}
	}

	if mayExpandToHeld(rel) {
		return Decision{Verdict: Deny, Reason: "patrol policy: " + rel + " may name a protected file: name each written " +
			"file literally; a protected one changes only through `" + proposeCmd + "`" + guide}
	}

	if strings.EqualFold(rel, ".claude") || strings.EqualFold(rel, "local") {
		return Decision{Verdict: Deny, Reason: laneProtectMsg(rel)}
	}

	if file, held := protectedInLane(p, root); held {
		return Decision{Verdict: Deny, Reason: laneProtectMsg(file)}
	}

	return Decision{}
}

// mayExpandToHeld: the lane path rel holds braces or parens, or a glob that could match a protected path.
func mayExpandToHeld(rel string) bool {
	if strings.ContainsAny(rel, "{(") {
		return true
	}

	first, _, nested := strings.Cut(strings.ToLower(rel), "/") // case-insensitive filesystems
	if !strings.ContainsAny(first, "*?[") {
		return false
	}

	could := func(name string) bool { return matchName(first, name, false) }

	return could(".claude") || could("local") || !nested && could("claude.md")
}

func checkPatch(t target, env *Env) Decision {
	if within(filepath.Join(t.base, t.text), env.Repos) {
		return Decision{Verdict: Deny, Reason: patchMsg}
	}

	t.text = fileIn(t.text) // the dir itself is not in scope
	if env.Scope != nil && outOfScope(t, env) {
		return Decision{Verdict: Deny, Reason: env.ScopeMsg}
	}

	return Decision{}
}

// inside is t with a dir target replaced by a file inside it: the dir itself is not in scope.
func inside(t target) target {
	if t.dir {
		t.text = fileIn(t.text)
	}

	return t
}

// fileIn is a file inside dir, uncleaned: cleaning drops a glob or brace component before a .. .
func fileIn(dir string) string { return cmp.Or(dir, ".") + "/x" }

func checkTarget(t target, env *Env) Decision {
	switch {
	case t.patch:
		return checkPatch(t, env)
	case protected(t.text, t.base, env, t.pathspec):
		return Decision{Verdict: Deny, Reason: protectMsg}
	case env.Scope != nil && outOfScope(inside(t), env) && (!t.dir || outOfScope(t, env)):
		return Decision{Verdict: Deny, Reason: scopeReason(t, env.ScopeMsg)}
	}

	return Decision{}
}

const expandMsg = "; the gate cannot expand $VAR, ~ or a backtick in a written path or a go -C dir: use the literal absolute path"

// scopeReason is msg plus the expand or absolute-path clause before the guide suffix, unless msg asks already.
func scopeReason(t target, msg string) string {
	clause := relativeMsg

	switch {
	case t.text == unnamedTarget:
		return msg
	case strings.ContainsAny(t.text, "$`") || strings.HasPrefix(t.text, "~"):
		clause = expandMsg
		if strings.Contains(msg, expandMsg) {
			return msg
		}
	case filepath.IsAbs(t.text) || strings.Contains(msg, "absolute path"):
		return msg
	}

	body, had := strings.CutSuffix(msg, guide)
	body += clause

	if had {
		body += guide
	}

	return body
}

// writeTargets walks the commands and their shell -c scripts and collects what they write; the Deny is what the walk
// itself refuses.
func writeTargets(c *call, cands []string, from shellState) ([]target, Decision) {
	out, _, d := walkWrites(c, cands, from)

	return out, d
}

// shellState is what a script starts with: lost and tmp of the command running it, tmpSet when an enclosing call sets
// TMPDIR, depth of the nesting.
type shellState struct {
	lost, tmp bool
	entered   bool // the shell may have entered $TMPDIR
	tmpSet    bool
	depth     int
	site      []string // the security.gate.protected names
}

// walkEnd is what an eval script leaves to the later commands; moved: it holds a cd, pushd or popd.
type walkEnd struct {
	cands                []string
	lost, moved, entered bool
}

const nestMsg = "patrol policy: shell -c scripts and their substitutions nest too deep for the gate to read: write the " +
	"script to a file" + guide

const escapeMsg = "patrol policy: bash and zsh may read an escape in this $'…' shell -c or eval script differently: " +
	"drop the escape or write the script to a file" + guide

// scriptWrites is walkWrites of the text of a script or of a substitution in one.
func scriptWrites(text string, cands []string, from shellState) ([]target, walkEnd, Decision) {
	if from.depth > maxApplyDepth {
		return nil, walkEnd{}, Decision{Verdict: Deny, Reason: nestMsg}
	}

	if strings.Contains(text, unreadEscape) {
		return nil, walkEnd{}, Decision{Verdict: Deny, Reason: escapeMsg}
	}

	c := split(text)

	switch {
	case c.DashDup:
		return nil, walkEnd{}, Decision{Verdict: Deny, Reason: dashDupMsg}
	case c.NulEscape:
		return nil, walkEnd{}, Decision{Verdict: Deny, Reason: nulMsg}
	case c.CrudeUnread:
		return nil, walkEnd{}, Decision{Verdict: Deny, Reason: crudeReason(text)}
	}

	return walkWrites(&c, cands, from)
}

const crudeSubMsg = "patrol policy: a backtick or `$(` inside double quotes opens a substitution; " +
	"single-quote such a pattern" + guide

// crudeReason is the refusal of a text the gate cannot read.
func crudeReason(text string) string {
	if quotedSub(text) {
		return crudeSubMsg
	}

	return crudeMsg
}

// quotedSub reports a backtick or `$(` inside double quotes.
func quotedSub(text string) bool {
	var quote byte

	for i := 0; i < len(text); i++ {
		switch ch := text[i]; {
		case ch == '\\' && quote != '\'':
			i++
		case ch == quote:
			quote = 0
		case quote == 0 && (ch == '\'' || ch == '"'):
			quote = ch
		case quote == '"' && (ch == '`' || strings.HasPrefix(text[i:], "$(")):
			return true
		}
	}

	return false
}

func walkWrites(c *call, cands []string, from shellState) ([]target, walkEnd, Decision) { //nolint:gocyclo,gocognit // one walk
	var out []target

	lost, tmp, bare, moved := from.lost, false, false, false
	entered := from.entered || from.tmp
	held := from.tmp // the caller's stay in $TMPDIR, until the script changes dir
	tmpSet := from.tmpSet || setsTmpdir(c)

	var tmps []bool // tmp as each command starts

	for i, sc := range c.Cmds {
		if i > 0 && sc.Sep != sepAnd && (sc.Sep != "\n" || !bare) {
			tmp = false
		}

		at := tmp || held
		tmps = append(tmps, at)

		dirs, tool, expands, d := wrapperDirs(sc.Words, cands)
		if d.Verdict == Deny {
			return nil, walkEnd{}, d
		}

		inner, end, d := shellWrites(sc.Words, dirs,
			shellState{lost: lost, tmp: at, entered: entered, tmpSet: tmpSet, depth: from.depth + 1, site: from.site})
		if d.Verdict == Deny {
			return nil, walkEnd{}, d
		}

		if expands && (writesFrom(sc.Words, tool) || len(inner) > 0) {
			return nil, walkEnd{}, Decision{Verdict: Deny, Reason: envDirMsg}
		}

		marked := sc
		marked.Words = markWords(sc.Words, tmpSet)

		for _, dir := range dirs {
			for _, t := range toolTargets(marked.Words, dir, from.site) {
				t.lost, t.tmp = lost, at
				out = append(out, t)
			}
		}

		out = append(out, inner...)

		var ok bool
		if cands, ok = cdThenEval(sc, cands, end.cands); !ok {
			return nil, walkEnd{}, Decision{Verdict: Deny, Reason: cdMsg}
		}

		changes := dirChange(sc) || end.moved
		moved = moved || changes
		lost = lost || unknownCd(marked) || end.lost || entered && leavesTmpdir(marked)
		entered = entered || entersTmpdir(marked) || end.entered
		bare = bare || (i == 0 && bareTmpdirCd(marked))
		held = held && !changes

		tmp = (i == 0 && tmpdirCd(marked) && !c.Group) || (tmp && !changes)
	}

	for _, w := range markWords(c.Targets, tmpSet) {
		wt := false
		if w.Owner < len(tmps) {
			wt = tmps[w.Owner]
		}

		for _, d := range cands {
			out = append(out, target{text: w.Text, base: d, lost: lost, tmp: wt})
		}
	}

	end := walkEnd{cands: cands, lost: lost, moved: moved, entered: entered}

	for _, sub := range c.Subs {
		inner, _, d := scriptWrites(sub, cands,
			shellState{lost: lost, tmp: held, entered: entered, tmpSet: tmpSet, depth: from.depth + 1, site: from.site})
		if d.Verdict == Deny {
			return nil, walkEnd{}, d
		}

		out = append(out, inner...)
	}

	return out, end, Decision{}
}

// markWords copies words, breaking each $TMPDIR the shell does not expand to the real one: in a FakeVar word, or in
// every word when the call sets TMPDIR. The $ stays, so a scope refuses the word.
func markWords(words []word, tmpSet bool) []word {
	broken := strings.NewReplacer("$TMPDIR", "$$TMPDIR", "${TMPDIR}", "$${TMPDIR}")
	out := slices.Clone(words)

	for i := range out {
		if tmpSet || out[i].FakeVar {
			out[i].Text = broken.Replace(out[i].Text)
		}
	}

	return out
}

const tmpdirVar = "TMPDIR"

// setsTmpdir: the call may set, unset or read into TMPDIR.
func setsTmpdir(c *call) bool { return callSetsTmpdir(c, 0) }

func callSetsTmpdir(c *call, depth int) bool {
	return c.NamesTmpdir || slices.ContainsFunc(c.Cmds, func(sc command) bool { return wordsSetTmpdir(sc.Words, depth) })
}

// attachedTmpdir is the name attached to a short option, as in `read -aTMPDIR`, which call.NamesTmpdir does not see.
var attachedTmpdir = regexp.MustCompile(`^-[A-Za-z]+TMPDIR(?:[^A-Za-z0-9_]|$)`)

// wordsSetTmpdir is what setsTmpdir reads in one command's words, behind its wrappers and keywords.
func wordsSetTmpdir(words []word, depth int) bool {
	search, pre := searchCall(words)
	if (!search || pre) && slices.ContainsFunc(words, func(w word) bool { return attachedTmpdir.MatchString(w.Text) }) {
		return true
	}

	for i := 0; i < len(words); {
		t := words[i].Text
		name := filepath.Base(t)

		switch {
		case isAssign(t):
			i++
		case slices.Contains(wrappers(), name):
			if name == "env" && envSetsTmpdir(words[i:], depth) {
				return true
			}

			i = skipOptions(words, i+1, name)
		case keywords()[name]:
			i++
		default:
			return toolSetsTmpdir(name, words[i+1:], depth)
		}
	}

	return false
}

func toolSetsTmpdir(name string, args []word, depth int) bool {
	if declaresNameref(name, args) || declaresPattern(name, args) {
		return true
	}

	switch name {
	case "find":
		return slices.ContainsFunc(findCommands(args), func(cmd []word) bool { return wordsSetTmpdir(cmd, depth) })
	case wordEval: // it runs in the current shell
		return evalSetsTmpdir(args, depth)
	}

	return false
}

func evalSetsTmpdir(args []word, depth int) bool {
	if depth > maxApplyDepth {
		return true
	}

	c := split(evalScript(args).Text)

	return callSetsTmpdir(&c, depth+1)
}

// declaresNameref: any later assignment may name a nameref's target or set it, so the call may set any variable.
func declaresNameref(name string, args []word) bool {
	return name == "nameref" || slices.Contains([]string{wordDecl, wordTypeset, wordLocal}, name) &&
		slices.ContainsFunc(args, func(w word) bool { return strings.HasPrefix(w.Text, "-") && strings.Contains(w.Text, "n") })
}

// declaresPattern: with -m a declaration's operand is a pattern, which may match any variable.
func declaresPattern(name string, args []word) bool {
	return slices.Contains([]string{wordExport, wordDecl, wordTypeset, wordRO, wordLocal}, name) &&
		slices.ContainsFunc(args, func(w word) bool {
			return (strings.HasPrefix(w.Text, "-") || strings.HasPrefix(w.Text, "+")) && strings.Contains(w.Text, "m")
		})
}

// envSetsTmpdir: the env command words starts with empties the environment, or its -S line may set TMPDIR.
func envSetsTmpdir(words []word, depth int) bool {
	args := words[1:]
	if slices.ContainsFunc(args[:min(envOpts(args).cmd, len(args))], envEmpties) {
		return true
	}

	line, d, ok := envSplit(words)
	if !ok {
		return false
	}

	if d.Verdict == Deny || depth > maxApplyDepth {
		return true
	}

	c := split(line)

	return callSetsTmpdir(&c, depth+1)
}

// envEmpties: an env option that empties the environment.
func envEmpties(w word) bool {
	t := w.Text

	switch {
	case t == "-":
		return true
	case strings.HasPrefix(t, "--"):
		name, _, _ := strings.Cut(t, "=")

		return abbrevOf(name, "--ignore-environment")
	case strings.HasPrefix(t, "-"):
		for k := 1; k < len(t); k++ {
			if t[k] == 'i' {
				return true
			}

			if strings.IndexByte(envValueLetters, t[k]) >= 0 {
				return false
			}
		}
	}

	return false
}

// shellWrites are the writes of the shell -c or eval script words run, or a find's shell -c, started in one of dirs;
// the walkEnd is zero unless words run eval.
func shellWrites(words []word, dirs []string, from shellState) ([]target, walkEnd, Decision) {
	if s, ok := innerScript(words); ok {
		out, end, d := scriptWrites(s.Text, dirs, from)
		if !isEval(words) {
			end = walkEnd{}
		}

		return out, end, d
	}

	i := skipWrappers(words)
	if i >= len(words) || filepath.Base(words[i].Text) != wordFind {
		return nil, walkEnd{}, Decision{}
	}

	var out []target

	args := words[i+1:]

	for _, cmd := range findCommands(args) {
		s, ok := shellScript(cmd)
		if !ok {
			continue
		}

		cmdDirs, _, _, d := wrapperDirs(cmd, dirs)
		if d.Verdict == Deny {
			return nil, walkEnd{}, d
		}

		for _, text := range foundScripts(s.Text, args, from.site) {
			inner, _, d := scriptWrites(text, cmdDirs, from)
			if d.Verdict == Deny {
				return nil, walkEnd{}, d
			}

			out = append(out, inner...)
		}
	}

	return out, walkEnd{}, Decision{}
}

// foundScripts is script with its `{}` read as findTargets reads it.
func foundScripts(script string, args []word, site []string) []string {
	if !strings.Contains(script, "{}") {
		return []string{script}
	}

	var out []string

	for _, s := range findStarts(args) {
		for _, n := range foundNames(site) {
			out = append(out, strings.ReplaceAll(script, "{}", s+"/"+n))
		}
	}

	return out
}

// foundNames are the files a find's `{}` is read as.
func foundNames(site []string) []string {
	return append([]string{"x.mk", ".claude/x", "x"}, protectedNames(site)...)
}

func isCd(sc command) bool {
	return len(sc.Words) == 2 && (sc.Words[0].Text == "cd" || sc.Words[0].Text == "pushd")
}

// dirOp is the dir change of sc behind its wrappers: its verb and operands, the options skipped.
func dirOp(sc command) (verb string, ops []word, ok bool) {
	i := toolIndex(sc.Words)
	if i >= len(sc.Words) || !slices.Contains([]string{"cd", "pushd", "popd", "chdir"}, sc.Words[i].Text) {
		return "", nil, false
	}

	end := false

	for _, w := range sc.Words[i+1:] {
		switch {
		case end || w.Text == "-" || !strings.HasPrefix(w.Text, "-"):
			ops = append(ops, w)
		case w.Text == "--":
			end = true
		}
	}

	return sc.Words[i].Text, ops, true
}

// unknownCd is a cd, pushd or chdir to a dir the walk cannot resolve (an expansion, `-`, no operand or several) that is
// not under $TMPDIR.
func unknownCd(sc command) bool {
	verb, ops, ok := dirOp(sc)
	if !ok || verb == "popd" {
		return false
	}

	return len(ops) != 1 || ops[0].Text == "-" || ops[0].Expands && !tmpdirPath(ops[0].Text)
}

// entersTmpdir is a dir change with an operand that starts with $TMPDIR, which may leave the shell there.
func entersTmpdir(sc command) bool {
	_, ops, ok := dirOp(sc)

	return ok && slices.ContainsFunc(ops, func(w word) bool {
		return strings.HasPrefix(w.Text, "$TMPDIR") || strings.HasPrefix(w.Text, "${TMPDIR}")
	})
}

// leavesTmpdir is a dir change to a place that is neither absolute nor under $TMPDIR; after the shell may have entered
// $TMPDIR, the walk does not know where it is.
func leavesTmpdir(sc command) bool {
	_, ops, ok := dirOp(sc)

	return ok && !entersTmpdir(sc) && (len(ops) != 1 || ops[0].Expands || !filepath.IsAbs(ops[0].Text))
}

// dirChange is a cd, pushd, popd or chdir, which ends the first command's stay in $TMPDIR.
func dirChange(sc command) bool {
	_, _, ok := dirOp(sc)

	return ok
}

// bareTmpdirCd is a cd to $TMPDIR itself, which exists: only then a later line starts in $TMPDIR.
func bareTmpdirCd(sc command) bool {
	return isCd(sc) && (sc.Words[1].Text == "$TMPDIR" || sc.Words[1].Text == "${TMPDIR}")
}

func tmpdirCd(sc command) bool { return isCd(sc) && tmpdirPath(sc.Words[1].Text) }

// tmpdirPath is a path inside $TMPDIR, as the shell would expand it.
func tmpdirPath(t string) bool {
	rest, ok := strings.CutPrefix(t, "$TMPDIR")
	if !ok {
		rest, ok = strings.CutPrefix(t, "${TMPDIR}")
	}

	// A brace may span a /, so no component holds it whole.
	return ok && (rest == "" || rest[0] == '/') && !strings.ContainsAny(rest, "$`~{(") &&
		!slices.ContainsFunc(strings.Split(rest, "/"), mayBeDotDot)
}

// mayBeDotDot: the path component is .. or a glob that may match it.
func mayBeDotDot(s string) bool {
	if s == ".." {
		return true
	}

	if !strings.ContainsAny(s, "*?[") {
		return false
	}

	return s[0] == '[' || len(s) > 1 && s[0] == '.' && strings.IndexByte(".*?[", s[1]) >= 0
}

// unresolvable says the path text expands, starts at the home or names a component the shell may read as `..`.
func unresolvable(text string) bool {
	return strings.ContainsAny(text, "$`{(") || strings.HasPrefix(text, "~") ||
		slices.ContainsFunc(strings.Split(text, "/"), func(c string) bool { return c != ".." && mayBeDotDot(c) })
}

// outOfScope: the target lands under the root or the repos dir, or cannot be resolved, and Scope refuses it.
func outOfScope(t target, env *Env) bool {
	if tmpdirPath(t.text) {
		return false
	}

	if unresolvable(t.text) {
		return true
	}

	p := filepath.Clean(t.text)

	if !filepath.IsAbs(t.text) {
		if t.lost || strings.Contains(t.base, "$") {
			return true
		}

		if t.tmp {
			return !tmpdirPath("$TMPDIR/" + t.text)
		}

		p = filepath.Join(t.base, t.text)
	}

	return (within(p, env.Root) || within(p, env.Repos)) && !env.Scope(p)
}

// wrapperDirs walks the leading wrappers of words like skipWrappers and joins the -C dirs of each env onto cands; it
// returns the dirs, the index of the tool, whether an env option or dir expands, and a Deny past the dir limit.
func wrapperDirs(words []word, cands []string) (dirs []string, tool int, expands bool, d Decision) {
	dirs = cands

	for tool < len(words) {
		name := filepath.Base(words[tool].Text)

		switch {
		case slices.Contains(wrappers(), name):
			if name == "env" {
				o := envOpts(words[tool+1:])
				expands = expands || o.expands

				for _, dir := range o.dirs {
					if dir.Expands {
						continue
					}

					var ok bool
					if dirs, ok = joinDirs(dirs, dir.Text); !ok {
						return cands, tool, expands, Decision{Verdict: Deny, Reason: cdMsg}
					}
				}
			}

			tool = skipOptions(words, tool+1, name)
		case keywords()[name]:
			tool++
		default:
			return dirs, tool, expands, Decision{}
		}
	}

	return dirs, tool, expands, Decision{}
}

// writesFrom reports a writing tool at words[i], or after an expanding word at i that env may have taken as its option.
func writesFrom(words []word, i int) bool {
	if writesTool(words, i) {
		return true
	}

	if i >= len(words) || !words[i].Expands {
		return false
	}

	for j := i + 1; j < len(words); j++ {
		if writesTool(words, j) {
			return true
		}
	}

	return false
}

// writesTool reports whether the tool at words[i] writes files: a write tool or git with a write verb.
func writesTool(words []word, i int) bool {
	if i >= len(words) {
		return false
	}

	tool := filepath.Base(words[i].Text)

	if tool != "git" {
		return tool == "dd" || slices.Contains(writeAll(), tool) || slices.Contains(writeLast(), tool) || slices.Contains(writeInPlace(), tool)
	}

	args := words[i+1:]

	for j := 0; j < len(args); j++ {
		switch {
		case args[j].Text == "-C":
			j++
		case !strings.HasPrefix(args[j].Text, "-"):
			return slices.Contains(writeGit(), args[j].Text)
		}
	}

	return false
}

// addCd adds the dirs a literal cd or pushd may reach to the candidates a later command can run in: the cd may not
// run, not persist or be undone, so the earlier dirs stay; an unknown operand adds none.
func addCd(sc command, cands []string) ([]string, bool) {
	verb, ops, ok := dirOp(sc)
	if !ok || verb == "popd" || len(ops) != 1 || ops[0].Expands || ops[0].Text == "-" {
		return cands, true
	}

	return joinDirs(cands, ops[0].Text)
}

// cdThenEval is cands after sc's cd, joined by the dirs an eval script of sc ended with.
func cdThenEval(sc command, cands, evaled []string) ([]string, bool) {
	out, ok := addCd(sc, cands)
	if !ok {
		return cands, false
	}

	for _, d := range evaled {
		if slices.Contains(out, d) {
			continue
		}

		if len(out) >= candidatesMax {
			return cands, false
		}

		out = append(slices.Clip(out), d)
	}

	return out, true
}

// joinDirs resolves t against every dir, keeping the dirs; false when the set would pass 256.
func joinDirs(cands []string, t string) ([]string, bool) {
	out := slices.Clone(cands)

	for _, d := range cands {
		n := filepath.Clean(t)
		if !filepath.IsAbs(t) {
			n = filepath.Join(d, t)
		}

		if slices.Contains(out, n) {
			continue
		}

		if len(out) >= candidatesMax {
			return cands, false
		}

		out = append(out, n)
	}

	return out, true
}

const cdMsg = "patrol policy: too many cd in one call; split it" + guide

func isGitVar(s string) bool { return strings.HasPrefix(s, "GIT_") && isAssign(s) }

// setsGitEnv reports a command that leaves a GIT_* variable set for the rest of the call.
func setsGitEnv(sc command) bool {
	if len(sc.Words) == 0 {
		return slices.ContainsFunc(sc.Vars, isGitVar)
	}

	switch sc.Words[0].Text {
	case "export", "declare", "typeset", "readonly", "local":
		return slices.ContainsFunc(sc.Words[1:], func(w word) bool { return strings.HasPrefix(w.Text, "GIT_") })
	}

	return false
}

// skipWrappers returns the index of the tool behind leading keywords and wrappers with their options.
func skipWrappers(words []word) int {
	i := 0

	for i < len(words) {
		name := filepath.Base(words[i].Text)

		switch {
		case slices.Contains(wrappers(), name):
			i = skipOptions(words, i+1, name)
		case keywords()[name]:
			i++
		default:
			return i
		}
	}

	return i
}

func envValueNext(t string) bool {
	opt, rest := envShort(t, envValueLetters)

	return opt != 0 && rest == ""
}

func envLongValue(t string) bool {
	name, _, eq := strings.Cut(t, "=")

	return strings.HasPrefix(t, "--") && !eq && envLong(name) != 0
}

func skipOptions(words []word, i int, wrapper string) int { //nolint:gocyclo // one walk over wrapper options
	for i < len(words) {
		t := words[i].Text

		switch {
		case strings.HasPrefix(t, "-"):
			i++

			if (wrapper == "nice" && (t == "-n" || t == "--adjustment")) || (wrapper == "xargs" && slices.Contains(xargsValue(), t)) ||
				(wrapper == "sudo" && t == "-u") || (wrapper == "env" && (envLongValue(t) || envValueNext(t))) ||
				(wrapper == "sudo" && t == "-g") || (wrapper == "timeout" && slices.Contains([]string{"-s", "-k", "--signal", "--kill-after"}, t)) ||
				(wrapper == "exec" && t == "-a") ||
				(wrapper == "stdbuf" && slices.Contains([]string{"-i", "-o", "-e", "--input", "--output", "--error"}, t)) {
				i++ // the option's value
			}
		case wrapper == "env" && isAssign(t):
			i++
		default:
			if wrapper == "timeout" {
				i++ // the duration
			}

			return i
		}
	}

	return i
}

func toolTargets(words []word, dir string, site []string) []target { //nolint:gocyclo // one tool table
	i := skipWrappers(words)
	if i >= len(words) {
		return nil
	}

	tool, args := filepath.Base(words[i].Text), words[i+1:]

	var (
		out      []target
		base     = dir
		pathspec bool
		ops      []string
		sources  []string
		format   bool
	)

	switch {
	case tool == "git":
		base, ops = gitTargets(args, dir)
		pathspec = true

		if dirExpands(args, "-C") {
			base = unknownArg
		}

		if b, ok := patchGit(args, dir); ok {
			out = append(out, target{text: ".", base: b, patch: true})
		}
	case tool == "patch":
		if b, ok := patchCmd(args, dir); ok {
			if dirExpands(args, "-d", "--directory") {
				b = unknownArg
			}

			out = append(out, target{text: ".", base: b, patch: true})

			for _, p := range patchFiles(args) {
				out = append(out, target{text: p, base: b})
			}
		}
	case tool == "find":
		return findTargets(args, dir, site)
	case slices.Contains(writeAll(), tool):
		ops = operands(args)
		sources = mvSources(tool, ops)
	case slices.Contains(writeLast(), tool):
		if t, ok := targetDirOps(args); ok && tool != "rsync" {
			ops = t
		} else if all := operands(args); len(all) > 0 {
			sources, ops = all[:len(all)-1], all[len(all)-1:]
		}
	case slices.Contains(writeInPlace(), tool):
		if inPlace(tool, args) {
			ops = inPlaceFiles(tool, args)
		}
	case tool == "dd":
		for _, a := range args {
			if p, ok := strings.CutPrefix(a.Text, "of="); ok {
				ops = append(ops, p)
			}
		}
	default:
		ops, format = formatTargets(words[i:]), true
	}

	for _, p := range ops {
		out = append(out, target{text: p, base: base, pathspec: pathspec, dir: format})
	}

	return withSources(out, sources)
}

// dirExpands: an option of flags takes an expanding word, apart or attached.
func dirExpands(args []word, flags ...string) bool {
	for i, w := range args {
		for _, f := range flags {
			if w.Text == f && i+1 < len(args) && args[i+1].Expands || strings.HasPrefix(w.Text, f) && len(w.Text) > len(f) && w.Expands {
				return true
			}
		}
	}

	return false
}

// mvSources are the operands mv moves into its last one.
func mvSources(tool string, ops []string) []string {
	if tool != "mv" || len(ops) == 0 {
		return nil
	}

	return ops[:len(ops)-1]
}

// withSources sets sources on the last target, the destination.
func withSources(out []target, sources []string) []target {
	if len(sources) > 0 {
		out[len(out)-1].sources = sources
	}

	return out
}

// formatTargets are the paths a formatter run rewrites.
func formatTargets(words []word) []string { //nolint:gocyclo,gocognit // one tool table
	tool, args := filepath.Base(words[0].Text), words[1:]

	switch tool {
	case "npx", "pnpm", "bunx", "yarn":
		if tool == "pnpm" || tool == "yarn" {
			flags := "--cwd"
			if tool == "pnpm" {
				flags = "--dir"
			}

			if dir := runFormat(args, flags, "-C"); dir != nil {
				return dir
			}
		}

		for len(args) > 0 && (strings.HasPrefix(args[0].Text, "-") || args[0].Text == "exec" || args[0].Text == "dlx") {
			args = args[1:]
		}

		if len(args) > 0 && isFormatter(args[0].Text) {
			return formatTargets(args)
		}
	case "eslint", "oxlint":
		if slices.ContainsFunc(args, func(a word) bool {
			return a.Text == "--fix" || a.Text == "--fix-suggestions" || a.Text == "--fix-dangerously"
		}) {
			return orDot(operands(args))
		}
	case "go":
		return goTargets(args)
	case "curl":
		return curlOutputs(args)
	case "prettier":
		if slices.ContainsFunc(args, func(a word) bool { return a.Text == "--write" || a.Text == optWFlag }) {
			return operands(args)
		}
	case "gofmt", "goimports":
		if slices.ContainsFunc(args, func(a word) bool { return a.Text == optWFlag }) {
			return operands(args)
		}
	case "golangci-lint":
		ops := operands(args)
		if len(ops) > 0 && ops[0] == "fmt" {
			return []string{"."}
		}

		if len(ops) > 0 && ops[0] == "run" && slices.ContainsFunc(args, func(a word) bool { return a.Text == "--fix" }) {
			return orDot(ops[1:])
		}
	case "npm":
		return npmFormat(args)
	case "lint":
		if ops := operands(args); len(ops) > 0 && ops[0] == "fmt" && filepath.Base(filepath.Dir(words[0].Text)) == "scripts" {
			return []string{filepath.Join(filepath.Dir(words[0].Text), "..", "app")}
		}
	}

	return nil
}

// isFormatter reports a node tool formatTargets knows behind npx or npm exec.
func isFormatter(tool string) bool { return tool == "prettier" || tool == "eslint" || tool == "oxlint" }

func orDot(ops []string) []string {
	if len(ops) == 0 {
		return []string{"."}
	}

	return ops
}

// npmFormat is `npm run[-script] format` or `npm exec prettier …`, with --prefix anywhere.
func npmFormat(args []word) []string {
	dir, pos := scriptArgs(args, "--prefix", "-C")
	if len(pos) < 2 { //nolint:mnd // a command and its script
		return nil
	}

	switch args[pos[0]].Text {
	case "run", "run-script":
		if args[pos[1]].Text == "format" {
			return []string{dir}
		}
	case "exec", "x":
		if isFormatter(args[pos[1]].Text) {
			rest := slices.DeleteFunc(slices.Clone(args[pos[1]:]), func(w word) bool { return w.Text == "--" })

			return formatTargets(rest)
		}
	}

	return nil
}

// runFormat is `pnpm run format` or `yarn [run] format`: the dir it runs in.
func runFormat(args []word, dirFlags ...string) []string {
	dir, pos := scriptArgs(args, dirFlags...)
	if len(pos) > 1 && args[pos[0]].Text == "run" {
		pos = pos[1:]
	}

	if len(pos) > 0 && args[pos[0]].Text == "format" {
		return []string{dir}
	}

	return nil
}

// scriptArgs is the last dir option before `--` (default ".") and the indexes of the other words.
func scriptArgs(args []word, dirFlags ...string) (dir string, pos []int) {
	dir = "."

	for i := 0; i < len(args); i++ {
		t := args[i].Text

		switch {
		case t == "--":
			return dir, pos
		case slices.Contains(dirFlags, t) && i+1 < len(args):
			i++
			dir = args[i].Text
		case strings.HasPrefix(t, "-"):
			for _, f := range dirFlags {
				if v, ok := strings.CutPrefix(t, f+"="); ok {
					dir = v
				}
			}
		default:
			pos = append(pos, i)
		}
	}

	return dir, pos
}

func gitTargets(args []word, base string) (dir string, ops []string) {
	j := 0

	for ; j < len(args) && strings.HasPrefix(args[j].Text, "-"); j++ {
		if args[j].Text == "-C" && j+1 < len(args) {
			j++

			if filepath.IsAbs(args[j].Text) {
				base = args[j].Text
			} else {
				base = filepath.Join(base, args[j].Text)
			}
		}
	}

	if j >= len(args) || !slices.Contains(writeGit(), args[j].Text) {
		return base, nil
	}

	return base, operands(args[j+1:])
}

// operands are the words that are not options: none starting with -, and all after --.
func operands(args []word) []string {
	var ops []string

	rest := false

	for _, a := range args {
		switch {
		case rest:
			ops = append(ops, a.Text)
		case a.Text == "--":
			rest = true
		case !strings.HasPrefix(a.Text, "-"):
			ops = append(ops, a.Text)
		}
	}

	return ops
}

// inPlaceFiles are the operands of an in-place edit that are files: not the script, nor the BSD empty -i suffix.
func inPlaceFiles(tool string, args []word) []string {
	var ops []string

	script, rest := false, false

	for i := 0; i < len(args); i++ {
		t := args[i].Text
		long, attached := scriptLong(t)

		switch {
		case rest:
			ops = append(ops, t)
		case t == "--":
			rest = true
		case t == "-e" || (long && !attached) || (t == "-E" && tool != "sed") || (t == "-f" && tool == "sed"):
			script = true
			i++
		case strings.HasPrefix(t, "--"):
			script = script || long
		case strings.HasPrefix(t, "-"):
			k := scriptFlag(tool, t)
			script = script || k >= 0

			if k == len(t)-1 {
				i++
			}
		case t != "":
			ops = append(ops, t)
		}
	}

	if !script && len(ops) > 0 {
		ops = ops[1:]
	}

	return ops
}

// scriptFlag is the index of the script flag in a short option cluster (-es/a/b/, -pe), or -1; the script is attached
// unless the flag ends the cluster. It stops at -i, -M and -I, whose rest is an argument.
func scriptFlag(tool, t string) int {
	for k := 1; k < len(t); k++ {
		switch c := t[k]; {
		case c == 'e' || strings.IndexByte(scriptFlags(tool), c) >= 0:
			return k
		case c == 'i' || (tool != "sed" && (c == 'M' || c == 'I')):
			return -1
		}
	}

	return -1
}

func scriptFlags(tool string) string {
	if tool == "sed" {
		return "f"
	}

	return "E"
}

// scriptLong says t is --expression or --file, abbreviated or not; attached: its script follows an =.
func scriptLong(t string) (long, attached bool) {
	name, _, eq := strings.Cut(t, "=")

	return abbrevOf(name, "--expression") || abbrevOf(name, "--file"), eq
}

func perlOption(t string) bool {
	return strings.HasPrefix(t, "-M") || strings.HasPrefix(t, "-I") || strings.HasPrefix(t, "-e") || strings.HasPrefix(t, "-E")
}

func inPlace(tool string, args []word) bool {
	for _, a := range args {
		t := a.Text

		switch {
		case t == "--":
			return false
		case abbrevOf(optName(t), "--in-place"):
			return true
		case !strings.HasPrefix(t, "-") || strings.HasPrefix(t, "--"):
		case tool != "sed" && perlOption(t):
		case strings.Contains(t, "i"):
			return true
		}
	}

	return false
}

// protected reports whether text, resolved against base, names a Makefile, *.mk, .gitlab-ci.yml, CLAUDE.md or .claude/
// path in a repo; a glob counts when it could match one. A git pathspec glob also matches dot-names.
func protected(text, base string, env *Env, pathspec bool) bool {
	left, ok := repoParts(text, base, env)
	if !ok {
		return false
	}

	for _, c := range left {
		if strings.Trim(c, "*") != "" && matchName(c, ".claude", pathspec) {
			return true
		}
	}

	orig := left[len(left)-1]
	last := strings.ToLower(orig) // case-insensitive filesystems

	if protectedName(last, env.Protected) {
		return true
	}

	if strings.Trim(last, "*") == "" || !strings.ContainsAny(last, "*?[") {
		return false // a bare * is a directory argument
	}

	return slices.ContainsFunc(append([]string{"x.mk"}, protectedNames(env.Protected)...), func(n string) bool {
		return matchName(orig, n, pathspec) || matchName(last, strings.ToLower(n), pathspec)
	})
}

// ProtectedPath reports whether rel, a worktree-relative slash path, is one a worker may not write.
func (c *Config) ProtectedPath(rel string) bool { return protectedPath(rel, c.Protected) }

func protectedPath(rel string, site []string) bool {
	parts := strings.Split(rel, "/")

	return slices.ContainsFunc(parts, func(c string) bool { return strings.EqualFold(c, ".claude") }) ||
		protectedName(strings.ToLower(parts[len(parts)-1]), site)
}

// protectedName: name, lowercase, is a protected file name or ends in .mk.
func protectedName(name string, site []string) bool {
	return slices.ContainsFunc(protectedNames(site), func(n string) bool { return strings.EqualFold(n, name) }) ||
		strings.HasSuffix(name, ".mk")
}

// repoParts splits text, resolved against base, into the path components under the repos dir, past a worker worktree.
func repoParts(text, base string, env *Env) ([]string, bool) {
	if env.Repos == "" || strings.ContainsAny(text, "$`") || strings.HasPrefix(text, "~") {
		return nil, false
	}

	p := filepath.Join(base, text)
	if filepath.IsAbs(text) {
		p = filepath.Clean(text)
	}

	rel, err := filepath.Rel(realPath(env.Repos), filepath.Join(realPath(filepath.Dir(p)), filepath.Base(p)))
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return nil, false
	}

	return pastWorktree(strings.Split(rel, string(filepath.Separator)))
}

func pastWorktree(left []string) ([]string, bool) {
	for k := 0; k+3 <= len(left); k++ {
		if left[k] == ".claude" && left[k+1] == "worktrees" {
			left = left[k+3:] // worker worktrees live at <repo>/.claude/worktrees/<name>

			break
		}
	}

	return left, len(left) > 0
}

// matchName matches a glob component; outside git a leading wildcard skips dot-names, as the shell does.
func matchName(pattern, name string, pathspec bool) bool {
	if !pathspec && strings.HasPrefix(name, ".") && strings.ContainsRune("*?[", rune(pattern[0])) {
		return false
	}

	ok, _ := filepath.Match(pattern, name)

	return ok
}

// targetDir is the DIR of cp|ln|install -t DIR, -tDIR or --target-directory[=]DIR; sep: DIR is a separate word.
func targetDir(args []word) (dir string, sep, ok bool) {
	for i, a := range args {
		t := a.Text

		switch {
		case t == "--":
			return "", false, false
		case strings.HasPrefix(t, "--"):
			if v, sep, ok := longValue(args, i, "--target-directory"); ok {
				return v, sep, true
			}
		case strings.HasPrefix(t, "-"):
			if d, s, found := clusterDir(args, i); found {
				return d, s, true
			}
		}
	}

	return "", false, false
}

// clusterDir reads a short cluster: t takes the rest as DIR (-rtDIR) or the next word; S, g, m, o end the scan.
func clusterDir(args []word, i int) (dir string, sep, ok bool) {
	t := args[i].Text

	p := strings.IndexAny(t[1:], "tSgmo")
	if p >= 0 {
		p++
		if t[p] != 't' {
			p = -1
		}
	}

	switch {
	case p <= 0:
		return "", false, false
	case p < len(t)-1:
		return t[p+1:], false, true
	case i+1 < len(args):
		return args[i+1].Text, true, true
	}

	return "", false, false
}

// targetDirOps are DIR and DIR/<base of each other operand>.
func targetDirOps(args []word) ([]string, bool) {
	dir, sep, ok := targetDir(args)
	if !ok {
		return nil, false
	}

	ops := []string{dir}
	skipped := !sep

	for _, o := range operands(args) {
		if !skipped && o == dir {
			skipped = true

			continue
		}

		ops = append(ops, filepath.Join(dir, filepath.Base(o)))
	}

	return ops, true
}

// findTargets are what the -exec|-execdir|-ok|-okdir commands and -delete of a find write, `{}` read as every
// protected candidate under each start dir.
func findTargets(args []word, dir string, site []string) []target {
	names := foundNames(site)

	starts := findStarts(args)
	out := make([]target, 0, len(starts)*len(names))

	for _, s := range starts {
		for _, n := range names {
			for _, inner := range findCommands(args) {
				sub := make([]word, len(inner))
				for k, w := range inner {
					sub[k] = word{Text: strings.ReplaceAll(w.Text, "{}", s+"/"+n), Expands: w.Expands}
				}

				out = append(out, toolTargets(sub, dir, site)...)
			}
		}
	}

	return out
}

// findStarts are the operands before the first expression word, "." when none.
func findStarts(args []word) []string {
	var starts []string

	i := 0
	for i < len(args) && slices.Contains([]string{"-H", "-L", "-P"}, args[i].Text) {
		i++
	}

	for ; i < len(args) && !strings.HasPrefix(args[i].Text, "-") && args[i].Text != "!" && args[i].Text != "("; i++ {
		starts = append(starts, args[i].Text)
	}

	if len(starts) == 0 {
		return []string{"."}
	}

	return starts
}

// findCommands are the words of each -exec|-execdir|-ok|-okdir command, and `rm {}` for -delete.
func findCommands(args []word) [][]word {
	var out [][]word

	for i := 0; i < len(args); i++ {
		switch args[i].Text {
		case "-delete":
			out = append(out, []word{{Text: "rm"}, {Text: "{}"}})
		case "-exec", "-execdir", "-ok", "-okdir":
			j := i + 1
			for j < len(args) && args[j].Text != ";" && args[j].Text != "+" {
				j++
			}

			out = append(out, args[i+1:j])
			i = j
		}
	}

	return out
}

// scriptTexts are the inline scripts of a python, node, perl or ruby call.
func scriptTexts(words []word) []string {
	i := skipWrappers(words)
	if i >= len(words) {
		return nil
	}

	tool, args := filepath.Base(words[i].Text), words[i+1:]
	py := strings.HasPrefix(tool, "python")

	var out []string

	for k := 0; k < len(args); k++ {
		t := args[k].Text

		var script string

		switch {
		case !strings.HasPrefix(t, "-") || t == "--":
			if endsOptions(py, tool, t) {
				return out // the script file; the rest are its arguments
			}
		case py && slices.Contains([]string{"-W", "-X", "-Q", "--check-hash-based-pycs"}, t):
			k++ // the option's value
		case py:
			if c := strings.IndexByte(t, 'c'); !strings.HasPrefix(t, "--") && c > 0 {
				script, k = attached(args, k, c)
			} else if !strings.HasPrefix(t, "--") && strings.ContainsRune("WXQ", rune(t[len(t)-1])) {
				k++ // a cluster ending in an option that takes a value
			}
		case tool == "node":
			script, k = nodeScript(args, k)
		case tool == "perl" || tool == "ruby":
			if c := scriptFlag(tool, t); c >= 0 && !strings.HasPrefix(t, "--") {
				script, k = attached(args, k, c)
			}
		}

		if script != "" {
			out = append(out, script)
		}
	}

	return out
}

// endsOptions: a python script file or node's "--" ends the option scan.
func endsOptions(py bool, tool, t string) bool {
	return py || (tool == "node" && t == "--")
}

func nodeScript(args []word, k int) (script string, next int) {
	t := args[k].Text

	for _, f := range []string{"--eval", "--print"} {
		if v, ok := strings.CutPrefix(t, f+"="); ok {
			return v, k
		}
	}

	if slices.Contains([]string{"-e", "--eval", "-pe"}, t) && k+1 < len(args) {
		return args[k+1].Text, k + 1
	}

	// -p/--print is a bare flag when the next word is an option.
	if (t == optPFlag || t == "--print") && k+1 < len(args) && !strings.HasPrefix(args[k+1].Text, "-") {
		return args[k+1].Text, k + 1
	}

	return "", k
}

// attached is the script of a short cluster whose script flag is at index c: the rest of the word, else the next word.
func attached(args []word, k, c int) (script string, next int) {
	if t := args[k].Text; c < len(t)-1 {
		return t[c+1:], k
	}

	if k+1 < len(args) {
		return args[k+1].Text, k + 1
	}

	return "", k
}

// namesProtected says a script text holds a protected name, .claude, or a .mk suffix.
func namesProtected(text string, site []string) bool {
	low := strings.ToLower(text)

	if strings.Contains(low, ".claude") {
		return true
	}

	for _, n := range protectedNames(site) {
		if strings.Contains(low, strings.ToLower(n)) {
			return true
		}
	}

	for rest := low; ; {
		i := strings.Index(rest, ".mk")
		if i < 0 {
			return false
		}

		rest = rest[i+3:]
		if rest == "" || !strings.ContainsRune("abcdefghijklmnopqrstuvwxyz0123456789_", rune(rest[0])) {
			return true
		}
	}
}

// scriptWritesProtected says an interpreter script run in a repo names a protected path.
func scriptWritesProtected(c *call, env *Env, cands []string) bool {
	if !slices.ContainsFunc(cands, func(d string) bool { return within(d, env.Repos) }) {
		return false
	}

	return interpreterNames(c, 0, env.Protected)
}

// interpreterNames is scriptWritesProtected over c, its shell -c scripts and their substitutions.
func interpreterNames(c *call, depth int, site []string) bool {
	if depth > maxApplyDepth {
		return false // writeTargets refused the nesting
	}

	for _, sc := range c.Cmds {
		if commandNames(sc.Words, depth, site) {
			return true
		}

		i := skipWrappers(sc.Words)
		if i >= len(sc.Words) || filepath.Base(sc.Words[i].Text) != wordFind {
			continue
		}

		for _, inner := range findCommands(sc.Words[i+1:]) {
			if commandNames(inner, depth, site) || shellScriptNames(inner, site) {
				return true
			}
		}
	}

	// evaluate judges the call's own substitutions
	return depth > 0 && slices.ContainsFunc(c.Subs, func(sub string) bool { return textNames(sub, depth+1, site) })
}

// commandNames says words run an interpreter script naming a protected path, directly or from a shell -c or eval script.
func commandNames(words []word, depth int, site []string) bool {
	if slices.ContainsFunc(scriptTexts(words), func(text string) bool { return namesProtected(text, site) }) {
		return true
	}

	s, ok := innerScript(words)

	return ok && textNames(s.Text, depth+1, site)
}

func textNames(text string, depth int, site []string) bool {
	c := split(text)

	return interpreterNames(&c, depth, site)
}

func shellNames() []string { return []string{"bash", "sh", "zsh", "dash", "ksh"} }

// shellScript is the -c script of a shell command behind its wrappers: with a c in an option cluster, the first operand.
func shellScript(words []word) (word, bool) {
	i := skipWrappers(words)
	if i >= len(words) || !slices.Contains(shellNames(), filepath.Base(words[i].Text)) {
		return word{}, false
	}

	zsh := filepath.Base(words[i].Text) == "zsh"
	command := false

	for k := i + 1; k < len(words); k++ {
		switch t := words[k].Text; {
		case t == "--" || t == "-":
			if command && k+1 < len(words) {
				return words[k+1], true
			}

			return word{}, false
		case t == "--rcfile" || t == "--init-file" || t == "--emulate":
			k++
		case strings.HasPrefix(t, "--"):
		case strings.HasPrefix(t, "-") || strings.HasPrefix(t, "+"):
			command = command || strings.Contains(t, "c")
			k += optionValues(t, zsh)
		default:
			return words[k], command
		}
	}

	return word{}, false
}

// innerScript is the script words run behind their wrappers: a shell's -c one, or eval's joined operands.
func innerScript(words []word) (word, bool) {
	if s, ok := shellScript(words); ok {
		return s, true
	}

	if !isEval(words) {
		return word{}, false
	}

	s := evalScript(words[skipWrappers(words)+1:])

	return s, s.Text != ""
}

// evalScript is the script eval makes of its operands.
func evalScript(args []word) word {
	if len(args) > 0 && args[0].Text == "--" {
		args = args[1:]
	}

	texts := make([]string, len(args))
	for i, a := range args {
		texts[i] = a.Text
	}

	expands := slices.ContainsFunc(args, func(w word) bool { return w.Expands })

	return word{Text: strings.Join(texts, " "), Expands: expands}
}

const wordEval = "eval"

func isEval(words []word) bool {
	i := skipWrappers(words)

	return i < len(words) && words[i].Text == wordEval
}

// optionValues counts the words a short option cluster takes: one per -o or -O; zsh attaches the rest of the word.
func optionValues(t string, zsh bool) int {
	if !zsh {
		return strings.Count(t, "o") + strings.Count(t, "O")
	}

	if strings.IndexByte(t, 'o') == len(t)-1 {
		return 1
	}

	return 0
}

// shellScriptNames says a shell -c script names a protected path.
func shellScriptNames(words []word, site []string) bool {
	s, ok := shellScript(words)

	return ok && namesProtected(s.Text, site)
}
