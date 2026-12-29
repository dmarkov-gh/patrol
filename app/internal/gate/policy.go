// Package gate is the Bash policy of patrol sessions: it reads one tool call, allows the read-only shapes the skills
// use, refuses what only patrol or the user may do, and leaves the rest to Claude Code's own rules.
package gate

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/proc"
	"patrol/internal/repocfg"
	"patrol/internal/roles"
)

const (
	Allow = "allow"
	Deny  = "deny"

	DefaultMetricsServices = "*-metrics"
)

// Decision: Verdict is Allow, Deny or "" for no opinion; Reason is what the session reads; Command, when set, is the
// text the allowed call runs instead of its own.
type Decision struct {
	Verdict string
	Reason  string
	Command string
}

// Env is what a policy call runs against.
type Env struct {
	Roles *roles.Table // the grant table the judge reads

	Cwd   string
	Root  string   // the repo root
	Repos string   // the repos dir
	Prod  []string // kube contexts that are production
	Other []string // the other known kube contexts
	Web   string   // patrol's page, host:port

	WebPorts []int    // the ports a call or a browser eval may not name: the page's, its dump previews' and the phone entries'
	WebHosts []string // the names of the tailnet and LAN entries with their short names and this Mac's addresses, which a call may not name

	GitLabHost string // the configured GitLab host; glab --hostname of it is the default host

	Start time.Time // when the hook began; zero: the run time is not recorded

	Proc *proc.Host // the Host of the hook's process, which the git calls of a judge run under

	Scratch string // Claude's scratchpad a worker may write; empty: /tmp/claude-<uid>

	State string // patrol's state dir, which no session writes with a tool; empty: not checked

	Worktree string // a worker's own worktree from its session row; empty: rebuilt from its name

	CwdMoved bool // the command holds a cd, pushd or popd, so a relative path no longer starts at Cwd

	Lane string // an issue coder's own lane worktree; empty for any other session

	HoldLane bool // an issue coder: no shell write of a protected file in an issue lane

	DesignLane string // an issue designer step's own lane worktree; empty for any other session

	DesignSweep string // the preview sweep dir of an issue designer step's issue; empty for any other session

	DesignDump  string // the dump dir of an issue designer step's issue; empty for any other session
	ToolResults string // the running session's own saved-outputs dir; empty when unknown

	StepLane string // an issue step's own lane worktree, any role; empty when it has none

	Gateways []string // repo-relative commands that run plain like scripts/*

	BashDenies []string // the `Bash(…)` deny rules of the root's .claude/settings.json

	MakeTargets     []string // targets `patrol make` runs; a bare `make T` of one is refused
	MakeAfterReview []string // targets only patrol runs, through `patrol make`, after a part's review

	Repositories repocfg.Config // per-repo settings; a repo's tasks.make.targets are refused bare in that repo and its worktrees

	MetricsPorts    []int  // remote ports a prod port-forward may reach
	MetricsServices string // glob of the service names a prod port-forward may reach; empty: DefaultMetricsServices

	Scope    func(string) bool // when set, a write under Root or Repos is refused unless Scope allows the absolute path
	ScopeMsg string

	// Denied names the Claude settings rule and its source that keep the session from writing an absolute path.
	Denied    func(abs string) (rule, source string, ok bool)
	ClaudeDir string // the session's Claude config dir

	Item int64 // the item of a step session; 0 for any other

	Drafts string // a part coder's own drafts dir under its task's card dir; empty for any other session

	Sketch string // the ui dir of an agent chat's open sketch, the only place but its agent's folder it writes; empty for any other session

	ChatTree string // the worktree of the coder's open worktree chat run, which it writes; empty for any other session

	ChatTrees []string // the REPOS worktrees of the coder's open repos chat run, which it writes; empty for any other session

	ChatRun string // the absolute run dir of an agent chat's open chat run; empty for any other session

	Frozen bool // a worker's task is shipping: its worktree takes no edit

	NoHistory bool // the step writes no git history, not even a commit in its own worktree

	RootStep bool // an issue step session, whose cwd is the root and stays there

	Unsandboxed bool // the call's tool input holds dangerouslyDisableSandbox

	Protected  []string            // the security.gate.protected names, over BuiltinProtected
	KubeGrants map[string][]string // the rollouts.kube.clusters classes by non-prod context

	tmpdirSet bool // an enclosing call sets TMPDIR
}

const (
	candidatesMax       = 256 // path candidates one call may collect
	diffNoIndexOperands = 2   // git diff --no-index compares exactly two paths
)

// unnamedTarget stands for a write the walk cannot name; a scope refuses it.
const unnamedTarget = "$UNNAMED"

const guide = " (`scripts/patrol audit` lists refusals)"

// WebMsg refuses a call or a browser eval that reaches patrol's page, which merges and deploys on a click.
const WebMsg = "patrol policy: the page runs only the user's clicks; ask the user, or use the scripts/patrol command" + guide

const plainMsg = "Run scripts/*, the gateways and a part step's bin/patrol as one plain command: no pipes, redirects (2>&1 included), " +
	";/&& chains, $(…), env prefixes, wrappers such as nohup or timeout, or ./. " +
	"Anything else misses excludedCommands and fails in the sandbox. Rerun it plain; never unsandboxed."

const substMsg = "patrol policy: a backtick or $( in a text runs a command; " +
	"write the text to a file in the card dir and pass -f FILE" + guide

const dollarMsg = "patrol policy: a $ in a scripts/*, gateway or part step bin/patrol call, quoted too, runs it in the sandbox; " +
	"drop the $, or, for a command that takes a text, write it to a file in the card dir and pass -f FILE" + guide

const devkubeSQLDollarMsg = "patrol policy: a $ in a scripts/*, gateway or part step bin/patrol call, quoted too, " +
	"runs it in the sandbox; `devkube sql` without --write takes one SQL argument and no file: " +
	"write the SELECT in shell double quotes with no $ literal " +
	"(`\"… data ? 'signing_key'\"`), or run a script with `--write --file FILE`" + guide

const sandboxMsg = "patrol policy: a backtick, <( or >( in a scripts/*, gateway or part step bin/patrol call, quoted too, " +
	"runs it in the sandbox; drop them, or, for a command that takes a text, write it to a file in the card dir and pass -f FILE" + guide

const replaceMsg = "patrol policy: a $, a backtick, <( or >( in a `worktree replace` call, quoted too, keeps it from running: " +
	"make this change with the Edit tool (`replace_all` for every occurrence in a file)" + guide

// sandboxMarked: cmd holds a text that makes Claude Code skip excludedCommands, quoted or not.
func sandboxMarked(cmd string) bool {
	return strings.Contains(cmd, "`") || strings.Contains(cmd, "<(") || strings.Contains(cmd, ">(")
}

// sandboxReason is the refusal for a $ or a sandboxMarked text in the plain call cmd.
func sandboxReason(cmd string) string {
	switch {
	case replaceCall(cmd):
		return replaceMsg
	case strings.Contains(cmd, "$"):
		return dollarReason(cmd)
	}

	return sandboxMsg
}

// substReason is the refusal for a substitution in a text of the one command cmd.
func substReason(cmd string) string {
	if replaceCall(cmd) {
		return replaceMsg
	}

	return substMsg
}

// markedReplace: a `worktree replace` call holding a $ or a sandboxMarked text.
func markedReplace(cmd string) bool {
	return replaceCall(cmd) && (strings.Contains(cmd, "$") || sandboxMarked(cmd))
}

func replaceCall(cmd string) bool {
	f := strings.Fields(cmd)

	return len(f) > 2 && f[1] == "worktree" && f[2] == "replace"
}

const protectMsg = "patrol policy: Makefile, *.mk, .gitlab-ci.yml, .claude/ and CLAUDE.md in a repo change only on the " +
	"user's tap: write the whole new file under _work/tasks/KEY/ and run `" + proposeCmd + "`" + guide

const scriptProtectMsg = "patrol policy: an interpreter script in a repo names a protected path, and the gate cannot " +
	"tell a read from a write inside a script. To read, use `cat FILE`, `grep` (e.g. " +
	"`grep -nP '[\\x{0400}-\\x{04FF}]' CLAUDE.md`) or `git show REF:FILE`. Only to change the file, write the whole " +
	"new file under _work/tasks/KEY/ and run `" + proposeCmd + "`" + guide

// proposeCmd is how a session hands the user a file it may not write.
const proposeCmd = "scripts/patrol propose PATH -f FILE -m WHY"

const dashDupMsg = "patrol policy: zsh and bash read `>&-word` and `<&-word` differently: zsh opens a file of that name, " +
	"bash closes the descriptor and passes the word as an argument; to close it, put a space after `>&-` before the " +
	"next word; to write such a file, use `> ./-name`" + guide

const crudeMsg = "patrol policy: in a text with a control character or one no parser takes, the gate cannot read a " +
	"redirect, paren, brace or backtick, or a `;`, `|`, `&` or line break next to a quote or backslash; remove the " +
	"control characters (such as CR) or fix the syntax, or write the script to a file" + guide

const nulMsg = "patrol policy: the gate, bash and zsh may cut a $'…' text at a NUL differently: drop the NUL escape, " +
	"or write the script to a file" + guide

// Evaluate judges one Bash tool call.
func Evaluate(cmd string, env Env) Decision { //nolint:gocritic // exported, called with a value
	return evaluate(cmd, &env, false, []string{env.Cwd})
}

// evaluate judges cmd; nested marks the text of a $(…) or backtick substitution, cands the dirs it may run in.
func evaluate(cmd string, env *Env, nested bool, cands []string) Decision { //nolint:funlen,gocyclo // one walk over the checks
	c := split(cmd)

	if c.DashDup {
		return Decision{Verdict: Deny, Reason: dashDupMsg}
	}

	if c.NulEscape {
		return Decision{Verdict: Deny, Reason: nulMsg}
	}

	if setsTmpdir(&c) {
		marked := *env
		marked.tmpdirSet = true
		env = &marked
	}

	if callReachesWeb(&c, env.WebPorts, env.WebHosts) {
		return Decision{Verdict: Deny, Reason: WebMsg}
	}

	if d := writesProtected(&c, env, cands); d.Verdict == Deny {
		if r := cwdRefusal(&c, env, d); r.Verdict == Deny {
			return r
		}

		return d
	}

	if d := laneReadDecision(&c, env, nested); d.Verdict == Allow {
		return d
	}

	if d := rootCd(&c, env); d.Verdict == Deny {
		return d
	}

	if d, ok := scriptsPlain(&c, cmd, env, nested); !ok {
		return d
	}

	verdicts := make([]Decision, len(c.Cmds))
	gitEnv, evalGit := false, false
	pipeline := onlyPipes(&c)

	for i, sc := range c.Cmds {
		verdicts[i] = judge(sc, env, cands, gitEnv, pipeline)
		if verdicts[i].Verdict == Deny {
			return verdicts[i]
		}

		after, d := judgeScripts(sc, env, scriptEnv{cands: cands, gitEnv: gitEnv}, 1)
		if d.Verdict == Deny {
			return d
		}

		var ok bool

		if cands, ok = cdThenEval(sc, cands, after.cands); !ok {
			return Decision{Verdict: Deny, Reason: cdMsg}
		}

		gitEnv = gitEnv || setsGitEnv(sc) || after.exported
		evalGit = evalGit || after.exported
	}

	if d := judgeSubs(c.Subs, env, cands, evalGit); d.Verdict == Deny {
		return d
	}

	if c.CrudeUnread {
		return Decision{Verdict: Deny, Reason: crudeReason(cmd)}
	}

	if c.Complex || c.Redirect || len(c.Cmds) == 0 {
		return Decision{} // a redirect could overwrite a file the sandbox lets it write
	}

	for i, sc := range c.Cmds {
		switch {
		case sc.Assigns:
			return Decision{}
		case verdicts[i].Verdict == Allow:
		case i > 0 && sc.Sep == "|" && filterOK(sc):
		default:
			return Decision{}
		}
	}

	if c.Background {
		return Decision{}
	}

	return Decision{Verdict: Allow, Reason: "patrol policy: read-only"}
}

// judgeSubs evaluates a call's substitutions; evalGit: an eval before them exported a GIT_* variable.
func judgeSubs(subs []string, env *Env, cands []string, evalGit bool) Decision {
	for _, sub := range subs {
		if d := evaluate(sub, env, true, cands); d.Verdict == Deny {
			return d
		}

		if !evalGit {
			continue
		}

		if _, d := judgeText(sub, env, scriptEnv{cands: cands, gitEnv: true}, 1); d.Verdict == Deny {
			return d
		}
	}

	return Decision{}
}

func onlyPipes(c *call) bool {
	return !c.Complex && !slices.ContainsFunc(c.Cmds, func(sc command) bool { return sc.Sep != "" && sc.Sep != "|" })
}

// scriptEnv is the shell a command runs in; dirUnknown: an env option or dir around it expands; exported: an eval
// script set a GIT_* variable.
type scriptEnv struct {
	cands                        []string
	gitEnv, dirUnknown, exported bool
}

// judgeScripts runs only the verb judge over sc's inner scripts, so it never allows. The state it returns differs from
// in only after an eval, which runs in the current shell.
func judgeScripts(sc command, env *Env, in scriptEnv, depth int) (scriptEnv, Decision) {
	inner, d := wrappedEnv(sc.Words, in)
	if d.Verdict == Deny {
		return in, d
	}

	inner.gitEnv = inner.gitEnv || slices.ContainsFunc(sc.Vars, isGitVar)

	s, ok := innerScript(sc.Words)
	if !ok {
		return in, judgeFound(sc.Words, env, inner, depth)
	}

	end, d := judgeText(s.Text, env, inner, depth)
	if d.Verdict == Deny || !isEval(sc.Words) {
		return in, d
	}

	return scriptEnv{
		cands: end.cands, gitEnv: in.gitEnv || end.exported, dirUnknown: in.dirUnknown, exported: end.exported,
	}, Decision{}
}

// wrappedEnv is in as the wrappers of words change it.
func wrappedEnv(words []word, in scriptEnv) (scriptEnv, Decision) {
	dirs, tool, expands, d := wrapperDirs(words, in.cands)
	gitWord := slices.ContainsFunc(words[:min(tool, len(words))], func(w word) bool { return isGitVar(w.Text) })

	return scriptEnv{cands: dirs, gitEnv: in.gitEnv || gitWord, dirUnknown: in.dirUnknown || expands}, d
}

// judgeFound judges the shell -c scripts a find runs.
func judgeFound(words []word, env *Env, in scriptEnv, depth int) Decision {
	i := skipWrappers(words)
	if i >= len(words) || filepath.Base(words[i].Text) != wordFind {
		return Decision{}
	}

	args := words[i+1:]

	for _, cmd := range findCommands(args) {
		s, ok := shellScript(cmd)
		if !ok {
			continue
		}

		inner, d := wrappedEnv(cmd, in)
		if d.Verdict == Deny {
			return d
		}

		for _, text := range foundScripts(s.Text, args, env.Protected) {
			if _, d := judgeText(text, env, inner, depth); d.Verdict == Deny {
				return d
			}
		}
	}

	return Decision{}
}

// judgeText judges the commands of a script, its nested scripts and its substitutions, and returns the state the
// commands end in.
func judgeText(text string, env *Env, at scriptEnv, depth int) (scriptEnv, Decision) {
	if depth > maxApplyDepth {
		return at, Decision{Verdict: Deny, Reason: nestMsg}
	}

	c := split(text)
	pipeline := onlyPipes(&c)
	exported := false

	for _, sc := range c.Cmds {
		next, d := judgeLine(sc, env, at, pipeline, depth)
		if d.Verdict == Deny {
			return at, d
		}

		exported = exported || next.exported
		at.cands, at.gitEnv = next.cands, next.gitEnv
	}

	for _, sub := range c.Subs {
		if _, d := judgeText(sub, env, at, depth+1); d.Verdict == Deny {
			return at, d
		}
	}

	at.exported = exported

	return at, Decision{}
}

// judgeLine judges one command of a script and returns the state after it; exported: this command set a GIT_* variable.
func judgeLine(sc command, env *Env, at scriptEnv, pipeline bool, depth int) (scriptEnv, Decision) {
	if at.dirUnknown && !searchOnly(sc, pipeline) && slices.ContainsFunc(sc.Words, isGitTool) {
		return at, Decision{Verdict: Deny, Reason: envDirMsg}
	}

	if d := judge(sc, env, at.cands, at.gitEnv, pipeline); d.Verdict == Deny {
		return at, d
	}

	after, d := judgeScripts(sc, env, at, depth+1)
	if d.Verdict == Deny {
		return at, d
	}

	cands, ok := cdThenEval(sc, at.cands, after.cands)
	if !ok {
		return at, Decision{Verdict: Deny, Reason: cdMsg}
	}

	set := setsGitEnv(sc) || after.exported

	return scriptEnv{cands: cands, gitEnv: at.gitEnv || set, dirUnknown: at.dirUnknown, exported: set}, Decision{}
}

func isGitTool(w word) bool { return w.Text == "git" || !w.Expands && filepath.Base(w.Text) == "git" }

// ReachesWeb says text names `:PORT` of any of ports, the port not followed by a digit.
func ReachesWeb(text string, ports []int) bool {
	for _, p := range ports {
		needle := ":" + strconv.Itoa(p)

		for rest := text; ; {
			i := strings.Index(rest, needle)
			if i < 0 {
				break
			}

			rest = rest[i+len(needle):]
			if rest == "" || rest[0] < '0' || rest[0] > '9' {
				return true
			}
		}
	}

	return false
}

// ReachesHost says text names one of hosts: a name with a dot or an IP anywhere with no letter or digit beside it, a
// short name only where a host stands (at the start, after `//` or `@`) and before `/`, `:` or the end. Case is ignored.
func ReachesHost(text string, hosts []string) bool {
	text = strings.ToLower(text)

	for _, h := range hosts {
		h = strings.ToLower(h)
		if h == "" {
			continue
		}

		short := !strings.ContainsAny(h, ".:")

		for from := 0; ; {
			i := strings.Index(text[from:], h)
			if i < 0 {
				break
			}

			i += from
			end := i + len(h)
			from = i + 1

			if short && shortHostAt(text, i, end) || !short && !alnumAt(text, i-1) && !alnumAt(text, end) {
				return true
			}
		}
	}

	return false
}

// shortHostAt says text[i:end] stands where a URL or curl puts a host.
func shortHostAt(text string, i, end int) bool {
	before := i == 0 || strings.HasSuffix(text[:i], "//") || text[i-1] == '@' || !hostByte(text[i-1])
	after := end == len(text) || text[end] == '/' || text[end] == ':' || !hostByte(text[end])

	return before && after
}

func alnumAt(text string, i int) bool { return i >= 0 && i < len(text) && alnum(text[i]) }

func alnum(c byte) bool { return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' }

// hostByte is a byte a word joins a host name with: a letter, a digit, `.`, `-`, `_` or `/`.
func hostByte(c byte) bool { return alnum(c) || strings.IndexByte(".-_/", c) >= 0 }

// callReachesWeb reads the words a call runs, so a data heredoc body may quote the page; a complex call is read whole.
func callReachesWeb(c *call, ports []int, hosts []string) bool {
	if c.Complex {
		return ReachesWeb(c.Text, ports) || ReachesHost(c.Text, hosts)
	}

	searches := !c.Redirect && onlySearches(c) && !slices.ContainsFunc(c.Cmds, func(sc command) bool {
		return slices.ContainsFunc(sc.Words, func(w word) bool { return w.Expands && strings.Contains(w.Text, "$") })
	})

	for _, sc := range c.Cmds {
		var patterns map[int]bool
		if searches {
			patterns = patternWords(sc.Words)
		}

		for i, w := range sc.Words {
			if !patterns[i] && (ReachesWeb(w.Text, ports) || ReachesHost(w.Text, hosts)) {
				return true
			}
		}
	}

	return false
}

// BuiltinProtected are the names a worker may never write, whatever the config says.
func BuiltinProtected() []string {
	return []string{"Makefile", "GNUmakefile", "makefile", "CLAUDE.md", "CLAUDE.local.md"}
}

func protectedNames(site []string) []string { return append(BuiltinProtected(), site...) }

// judge is the verdict on one simple command: its first word decides, and a judged tool behind a wrapper such as
// xargs or env can still refuse it; the arguments of scripts/patrol and the gateways in the root are data.
func judge(sc command, env *Env, cands []string, gitEnv, pipeline bool) Decision { //nolint:gocyclo // dispatch over the judged tools
	var d Decision

	for i, w := range sc.Words {
		if w.Expands {
			continue
		}

		cmd, v, ok := envSplit(sc.Words[i:])
		if !ok {
			continue
		}

		switch {
		case v.Verdict == Deny:
			return v
		case strings.Contains(cmd, "GIT_"):
			return Decision{Verdict: Deny, Reason: gitEnvMsg}
		}

		if ed := evaluate(cmd, env, true, cands); ed.Verdict == Deny {
			return ed
		}
	}

	if len(sc.Words) > 0 && !sc.Words[0].Expands &&
		rootTool(sc.Words[0].Text, env) &&
		realPath(env.Cwd) == realPath(env.Root) {
		return Decision{}
	}

	if searchOnly(sc, pipeline) {
		return d
	}

	for i, w := range sc.Words {
		var (
			v      Decision
			strict bool
		)

		name := w.Text
		if !w.Expands {
			name = filepath.Base(name)
		}

		switch name {
		case "git":
			strict = i == skipWrappers(sc.Words)
			envSet := gitEnv || slices.ContainsFunc(sc.Vars, isGitVar) ||
				slices.ContainsFunc(sc.Words[:i], func(w word) bool { return isGitVar(w.Text) })
			v = judgeGitIn(sc.Words[:i], sc.Words[i+1:], env, cands, envSet, strict)
		case "kubectl":
			strict = i == skipWrappers(sc.Words)
			v = judgeKubectl(sc.Words[i+1:], env, strict)
		case "glab":
			v = judgeGlab(sc.Words[i+1:], env.GitLabHost)
		case "make":
			if i != skipWrappers(sc.Words) {
				continue
			}

			v = judgeMake(sc.Words[i+1:], env)
		default:
			continue
		}

		switch {
		case v.Verdict == Deny:
			return v
		case i == 0 && w.Text == name:
			d = v
		}
	}

	return d
}

// judgeMake refuses a bare make of a `patrol make` target (its Makefile includes a writable .env) or of an after-review one.
func judgeMake(args []word, env *Env) Decision {
	targets := env.MakeTargets

	if repo, ok := env.Repositories.At(realPath(env.Repos), realPath(env.Cwd)); ok {
		targets = slices.Concat(targets, env.Repositories.Of(repo).Make.Targets)
	}

	for _, a := range args {
		if a.Expands {
			continue
		}

		atRoot := realPath(env.Cwd) == realPath(env.Root)

		if slices.Contains(env.MakeAfterReview, a.Text) {
			if atRoot {
				return Decision{Verdict: Deny, Reason: "patrol policy: make " + a.Text +
					" runs the branch's code on the host: run `scripts/patrol make W " + a.Text + "` once the branch is reviewed" + guide}
			}

			return Decision{Verdict: Deny, Reason: "patrol policy: make " + a.Text +
				" runs the branch's code on the host, so patrol runs it after the review: name it in your report" + guide}
		}

		if !slices.Contains(targets, a.Text) {
			continue
		}

		use := env.Root + "/bin/patrol make " + a.Text
		if atRoot {
			use = "scripts/patrol make W " + a.Text
		}

		return Decision{Verdict: Deny, Reason: "patrol policy: make " + a.Text + " runs a .env the worker can write: run `" + use + "`" + guide}
	}

	return Decision{}
}

const gitEnvMsg = "patrol policy: GIT_* variables are not allowed: they change which repo or config git runs with" + guide

const envDirMsg = "patrol policy: env with an expanding option or -C dir is not allowed before git or a file write: pass the dir as a " +
	"literal" + guide

const envSplitMsg = "patrol policy: env -S with a backslash, $ or a control character is not allowed: env -S has its own escapes and " +
	"expansion" + guide

const envValueLetters = "uCPSaLU"

// envLong maps a long env option word, abbreviated to 3+ characters, to its short letter; 0 when it takes no value.
func envLong(name string) byte {
	for _, l := range []struct {
		name   string
		letter byte
	}{{"--chdir", 'C'}, {"--split-string", 'S'}, {"--unset", 'u'}, {"--argv0", 'a'}} {
		if len(name) >= 3 && strings.HasPrefix(l.name, name) {
			return l.letter
		}
	}

	return 0
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// envShort finds the first of letters in a bundled single-dash env option word and returns the rest of the word.
func envShort(t, letters string) (opt byte, rest string) {
	if len(t) < 2 || t[0] != '-' || t[1] == '-' {
		return 0, ""
	}

	for k := 1; k < len(t); k++ {
		if strings.IndexByte(letters, t[k]) >= 0 {
			return t[k], t[k+1:]
		}
	}

	return 0, ""
}

// envSplit returns an env command line that has the -S value parsed as env arguments, with the -C dirs and the words after it quoted.
func envSplit(words []word) (string, Decision, bool) {
	if len(words) == 0 || filepath.Base(words[0].Text) != "env" {
		return "", Decision{}, false
	}

	o := envOpts(words[1:])
	if o.splitAt < 0 {
		return envNoSplit(words, &o)
	}

	if strings.ContainsAny(o.split, "\\$\n\r\v\f") {
		return "", Decision{Verdict: Deny, Reason: envSplitMsg}, true
	}

	var prefix, rest strings.Builder

	for _, d := range o.dirs[:o.dirsBeforeSplit] {
		if d.Text != "" {
			prefix.WriteString("-C " + shellQuote(d.Text) + " ")
		}
	}

	for _, w := range words[o.splitAt+2:] {
		rest.WriteString(" " + shellQuote(w.Text))
	}

	return "env " + prefix.String() + o.split + rest.String(), Decision{}, true
}

func envNoSplit(words []word, o *envOptions) (string, Decision, bool) {
	if o.cmd < len(words)-1 && words[1+o.cmd].Expands && slices.ContainsFunc(words[2+o.cmd:], splitShaped) {
		return "", Decision{Verdict: Deny, Reason: envDirMsg}, true
	}

	return "", Decision{}, false
}

// splitShaped reports a word that env would take as -S.
func splitShaped(w word) bool {
	if opt, _ := envShort(w.Text, envValueLetters); opt == 'S' {
		return true
	}

	name, _, _ := strings.Cut(w.Text, "=")

	return strings.HasPrefix(name, "--") && envLong(name) == 'S'
}

// envOptions is what envOpts read from the words after env.
type envOptions struct {
	dirs            []word // every -C dir, keeping its Expands flag
	dirsBeforeSplit int
	split           string // the first -S value
	splitAt         int    // index of its last word, -1 without -S
	cmd             int    // index of the command word, len(words) without one
	expands         bool   // an option word or a dir expands
}

func envOpts(words []word) envOptions {
	o := envOptions{splitAt: -1, cmd: len(words)}

	for j := 0; j < len(words); j++ {
		t := words[j].Text

		next := func() word {
			if j+1 < len(words) {
				j++

				return words[j]
			}

			return word{}
		}

		var (
			opt byte
			val word
		)

		switch {
		case t == "--":
			o.cmd = j + 1

			return o
		case strings.HasPrefix(t, "--"):
			name, v, eq := strings.Cut(t, "=")
			o.expands = o.expands || words[j].Expands

			if opt = envLong(name); opt != 0 {
				val = word{Text: v, Expands: words[j].Expands}
				if !eq {
					val = next()
				}
			}
		case strings.HasPrefix(t, "-"):
			o.expands = o.expands || words[j].Expands

			var rest string
			if opt, rest = envShort(t, envValueLetters); opt != 0 {
				val = word{Text: rest, Expands: words[j].Expands}
				if rest == "" {
					val = next()
				}
			}
		case isAssign(t):
		default:
			o.expands = o.expands || words[j].Expands
			o.cmd = j

			return o
		}

		switch opt {
		case 'C':
			o.dirs = append(o.dirs, val)
			o.expands = o.expands || val.Expands
		case 'S':
			if o.splitAt < 0 {
				o.split, o.splitAt, o.dirsBeforeSplit = val.Text, j, len(o.dirs)
			}
		}
	}

	return o
}

func within(dir, root string) bool {
	if root == "" {
		return false
	}

	rel, err := filepath.Rel(realPath(root), realPath(dir))

	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
}

// realPath resolves symlinks in the longest existing prefix of p.
func realPath(p string) string {
	p = filepath.Clean(p)

	var tail []string

	for {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(append([]string{r}, tail...)...)
		}

		parent, base := filepath.Split(p)
		if parent == "" || parent == p {
			return p
		}

		tail = append([]string{base}, tail...)
		p = filepath.Clean(parent)
	}
}

func always([]string) bool { return true }

func noArgs(bad ...string) func([]string) bool {
	return func(args []string) bool {
		for _, a := range args {
			for _, b := range bad {
				if a == b || strings.HasPrefix(a, b+"=") || (len(b) == 2 && strings.HasPrefix(a, b)) {
					return false
				}
			}
		}

		return true
	}
}

// noArgsAbbrev is noArgs for parse-options commands, which accept a unique prefix of a long option; exact lists those prefixing a bad one.
func noArgsAbbrev(exact []string, bad ...string) func([]string) bool {
	base := noArgs(bad...)

	return func(args []string) bool {
		if !base(args) {
			return false
		}

		for _, a := range args {
			name, _, _ := strings.Cut(a, "=")
			if len(name) <= 2 || !strings.HasPrefix(name, "--") || slices.Contains(exact, name) {
				continue
			}

			for _, b := range bad {
				if strings.HasPrefix(b, "--") && len(name) < len(b) && strings.HasPrefix(b, name) {
					return false
				}
			}
		}

		return true
	}
}

// bundledO reports a short-option bundle whose first argument-taking letter is O, which runs a pager program.
func bundledO(a string) bool {
	if !strings.HasPrefix(a, "-") || strings.HasPrefix(a, "--") {
		return false
	}

	for _, c := range a[1:] {
		if strings.ContainsRune("efABCmO", c) {
			return c == 'O'
		}
	}

	return false
}

func hasAny(args []string, names ...string) bool {
	for _, a := range args {
		name, _, _ := strings.Cut(a, "=")
		if slices.Contains(names, name) {
			return true
		}
	}

	return false
}

func positional(args []string) []string {
	var p []string

	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			p = append(p, a)
		}
	}

	return p
}

// firstIn allows the subcommand when its first positional argument is one of these.
func firstIn(ok ...string) func([]string) bool {
	return func(args []string) bool {
		p := positional(args)

		return len(p) > 0 && slices.Contains(ok, p[0])
	}
}

// listingOption reports an option that selects what to list, not how to show it.
func listingOption(name string) bool {
	return name != "--show-current" && name != "--format" && name != "--sort" && name != "--column" && name != "--no-column" &&
		name != "--abbrev" && name != "--no-abbrev" && name != "--color" && name != "--no-color" && name != "-n"
}

// listOnly allows only the listing options; a positional pattern needs one of the options that list.
func listOnly(options ...string) func([]string) bool {
	return func(args []string) bool {
		lists := false

		for _, a := range args {
			name, _, _ := strings.Cut(a, "=")
			if !strings.HasPrefix(a, "-") {
				continue
			}

			if !slices.Contains(options, name) {
				return false
			}

			lists = lists || listingOption(name)
		}

		return lists || len(positional(args)) == 0
	}
}
