package gate

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/card"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/roles"
	"patrol/internal/sandboxset"
	"patrol/internal/tracker"
)

// applyMsg refuses the user's answer to an ask inside a session.
const applyMsg = "patrol policy: answering an ask is the user's tap on the page, a part's Ship and Post, a " +
	"design's approval, an intake and a feature's power too" + guide

// sessionMsg refuses a call that drops or reassigns PATROL_SESSION, the variable the session check reads.
const sessionMsg = "patrol policy: the call drops or reassigns PATROL_SESSION (`env -i`, `env -u`, `unset`, `export`, an " +
	"assignment), which no session may do; run the command without that" + guide

const coderScope = "patrol policy: the coder writes only under _work/issues/lanes/<lane>, proposed-<ID> " +
	"(a part's own: _work/tasks/<task>/proposed-<ID>) or a _work/issues/<kind>-<ID>… file; " +
	"a write whose target the gate cannot name is refused too"

const coderWriteMsg = coderScope + guide

// coderBashMsg is coderWriteMsg for a Bash call, which also says what to write with instead.
const coderBashMsg = coderScope + "; use Edit or Write with the file's absolute path" + guide

const writeMsg = "patrol policy: a step other than the coder writes only a _work/issues/<kind>-<ID>… file or inside its own " +
	"_work/shared/items/<item>/" + guide

const (
	optConfig   = "--config"
	optShort    = "-c"
	optAbbrev   = "--c"
	wordIssue   = "issue"
	wordPart    = "part"
	wordClose   = "close"
	wordReview  = "review"
	sessionVar  = "PATROL_SESSION"
	cmdEnv      = "env"
	optUnset    = "--unset"
	optNoExp    = "-n"
	optIgnore   = "-i"
	optUser     = "-u"
	wordIntake  = "intake"
	wordPower   = "power"
	wordFeature = "feature"
	wordReset   = "reset"
	wordAdd     = "add"
	wordEdit    = "edit"
	wordPost    = "post"
	wordShip    = "ship"
	wordApprove = "approve"
	wordCmd     = "command"
	wordDecl    = "declare"
	wordTime    = "time"
	wordSudo    = "sudo"
	wordTypeset = "typeset"
	wordNohup   = "nohup"
	wordBuiltin = "builtin"
	wordFor     = "for"
	wordDo      = "do"
	wordSelect  = "select"
	wordRO      = "readonly"
	wordCd      = "cd"
	wordPushd   = "pushd"
	wordExec    = "exec"
	wordAlias   = "alias"
	wordExport  = "export"
	wordLocal   = "local"
	agentCoder  = "coder"
	agentTester = "tester"
	agentLead   = "lead"
	wordDevkube = "devkube"
	wordMake    = "make"
	wordPrintf  = "printf"
	wordPrint   = "print"
	wordSetCmd  = "set"
	wordEcho    = "echo"
	wordGo      = "go"
	wordNoglob  = "noglob"
	wordLet     = "let"
	wordPreview = "preview"
	wordFind    = "find"
	wordWait    = "wait"
	wordAudit   = "audit"
	wordJudge   = "judge"
	optPFlag    = "-p"
	optWFlag    = "-w"
)

const agentReviewer = "reviewer"

func judgeCall(cmd, name string, env Env) Decision { //nolint:gocritic // value, as Evaluate
	if d, ok := designerCall(cmd, name, &env); ok {
		return d
	}

	if chatShotCall(cmd, name, &env) {
		return Decision{Verdict: Allow}
	}

	if name != "" {
		if d := judgeApply(env.Roles, cmd); d.Verdict == Deny {
			return d
		}

		if d := judgeAuditJudge(cmd); d.Verdict == Deny {
			return d
		}
	} else if d := judgeUnnamed(cmd); d.Verdict == Deny {
		return d
	}

	if d := judgeAsk(cmd, name, &env); d.Verdict != "" {
		return d
	}

	if role, ok := stepRole(name); ok {
		env.Item = stepItem(name)

		if d := judgeRole(cmd, role, &env); d.Verdict != "" {
			return d
		}
	}

	if role, ok := sessionRole(name, &env); ok {
		if d := judgeSession(cmd, name, role, &env); d.Verdict != "" {
			return d
		}
	}

	scopeWrites(name, &env)

	return Evaluate(cmd, env)
}

// sessionRole is SessionRole, but the worktree chat's for an agent chat on a worktree.
func sessionRole(name string, env *Env) (string, bool) {
	role, ok := SessionRole(name)

	switch {
	case !ok || role != roles.AgentChat:
	case len(env.ChatTrees) > 0:
		return roles.ReposChat, true
	case env.ChatTree != "":
		return roles.WorktreeChat, true
	}

	return role, ok
}

// scopeWrites keeps a plain agent chat to its agent's folder, a sketch chat to its ui dir, a worktree chat to its
// worktree and a shipping worktree unwritten.
func scopeWrites(name string, env *Env) {
	if plainAgentChat(name, env) {
		env.Scope = func(file string) bool { return sessionWrites(name, file, env) }
		env.ScopeMsg = agentChatWriteMsg
	}

	if env.Sketch != "" {
		env.Scope = func(file string) bool { return sketchMayWrite(name, file, env) }
		env.ScopeMsg = sketchWriteMsg
	}

	if env.ChatTree != "" {
		env.Scope = func(file string) bool { return chatTreeMayWrite(name, file, env) }
		env.ScopeMsg = worktreeChatWriteMsg
	}

	if len(env.ChatTrees) > 0 {
		env.Scope = func(file string) bool { return reposChatMayWrite(name, file, env) }
		env.ScopeMsg = reposChatWriteMsg
	}

	if env.Frozen && env.Worktree != "" {
		wt := realPath(env.Worktree)
		env.Scope = func(file string) bool { return !within(realPath(file), wt) }
		env.ScopeMsg = frozenMsg
	}
}

// plainAgentChat: name is an agent's chat with no sketch and no worktree.
func plainAgentChat(name string, env *Env) bool {
	s, ok := tracker.ParseSession(name)

	return ok && s.Kind == tracker.SessionAgentChat && sandboxset.Writer(name) != "" &&
		env.Sketch == "" && env.ChatTree == "" && len(env.ChatTrees) == 0
}

const agentChatWriteMsg = "patrol policy: an agent chat writes only its agent's folder under `" + sandboxset.AgentsDir +
	"/`; files for `-f` go there too" + guide

const sketchWriteMsg = "patrol policy: a sketch chat writes only its worktree's ui/, not the lock files there, " +
	"and its agent's folder under `" + sandboxset.AgentsDir + "/`" + guide

const worktreeChatWriteMsg = "patrol policy: a worktree chat writes only inside its worktree, not its `.git`, " +
	"`.claude/settings*.json`, `.mcp.json` or `local`, and its agent's folder under `" + sandboxset.AgentsDir + "/`" + guide

// chatTreeMayWrite: file, relative to env.Cwd, is under the chat's worktree but none of its locks, or in the session's own folder.
func chatTreeMayWrite(name, file string, env *Env) bool {
	if !filepath.IsAbs(file) {
		file = filepath.Join(env.Cwd, file)
	}

	tree, abs := realPath(env.ChatTree), realPath(file)
	if !within(abs, tree) {
		return sessionWrites(name, file, env)
	}

	for _, f := range sandboxset.TreeLocks() {
		if within(abs, filepath.Join(tree, f)) {
			return false
		}
	}

	return true
}

// sketchMayWrite: file, relative to env.Cwd, is under the sketch's ui dir but no lock file there, or in the session's own folder.
func sketchMayWrite(name, file string, env *Env) bool {
	if !filepath.IsAbs(file) {
		file = filepath.Join(env.Cwd, file)
	}

	ui, abs := realPath(env.Sketch), realPath(file)
	if !within(abs, ui) {
		return sessionWrites(name, file, env)
	}

	return !slices.Contains(sandboxset.UILockFiles(ui), abs)
}

const reposChatWriteMsg = "patrol policy: a repos chat writes only inside its worktrees, not their `.git`, `.claude` or " +
	"`.mcp.json`, its agent's folder under `" + sandboxset.AgentsDir + "/` and a new task's `_work/tasks/KEY/notes-origin.md`" + guide

// reposChatMayWrite: file, relative to env.Cwd, is in one of the chat's trees but its locks, the session's own folder or
// a task's notes-origin.md, which /task-new writes.
func reposChatMayWrite(name, file string, env *Env) bool {
	if !filepath.IsAbs(file) {
		file = filepath.Join(env.Cwd, file)
	}

	abs := realPath(file)

	for _, t := range env.ChatTrees {
		tree := realPath(t)
		if within(abs, tree) {
			return !slices.ContainsFunc(sandboxset.RepoTreeLocks(), func(f string) bool { return within(abs, filepath.Join(tree, f)) })
		}
	}

	rel, err := filepath.Rel(realPath(filepath.Join(env.Root, paths.WorkDir, "tasks")), abs)
	if key, base, ok := strings.Cut(filepath.ToSlash(rel), "/"); err == nil && ok && base == "notes-origin.md" && taskKey.MatchString(key) {
		return true
	}

	return sessionWrites(name, file, env)
}

// cwdMoved is a command that may leave the step's cwd: a cd, pushd or popd, a substitution or a text the gate cannot follow.
func cwdMoved(cmd string) bool {
	c := split(cmd)

	return c.Complex || len(c.Subs) > 0 || slices.ContainsFunc(c.Cmds, dirChange)
}

// judgeRole refuses a patrol verb or trusted variable the step role may not use, and scopes its writes; a part's step
// other than its coder loses the worktree's commit rules.
func judgeRole(cmd, role string, env *Env) Decision {
	if env.Worktree != "" {
		if d := workerPlain(cmd, env, 0); d.Verdict == Deny {
			return d
		}
	}

	env.CwdMoved = cwdMoved(cmd)

	m := roleMatcher(role, env)

	switch {
	case verbIn(cmd, 0, m):
		reason := stepRefusal(m, env.Roles, role, env.Worktree)
		if role == agentCoder && (reason == expandArgMsg || m.opaque) && markedReplace(cmd) {
			reason = replaceMsg
		}

		// the other reasons already name their cause
		if !m.opaque && !m.expandArg && !m.wrapped && quotedSub(cmd) {
			reason = crudeSubMsg
		}

		return Decision{Verdict: Deny, Reason: reason}
	case hidesSub(cmd, 0):
		return Decision{Verdict: Deny, Reason: hiddenSubMsg}
	case trustedAssigns(cmd, 0, false):
		return Decision{Verdict: Deny, Reason: trustedEnvMsg}
	case assignsTrusted(cmd, 0):
		return Decision{Verdict: Deny, Reason: envExpandsMsg}
	}

	scopeStep(role, env)

	return Decision{}
}

// scopeStep sets what the step role may write.
func scopeStep(role string, env *Env) {
	coder, devkube := role == agentCoder, role == agentTester
	env.HoldLane = coder && env.Worktree == ""

	if !coder && !devkube {
		env.Worktree = ""
	}

	env.NoHistory = devkube
	env.Scope = func(file string) bool { return stepMayWrite(file, role, env) }
	env.ScopeMsg = writeMsg

	if coder {
		env.ScopeMsg = coderBashMsg
	}

	if devkube {
		env.ScopeMsg = devkubeWriteMsg
	}
}

// roleMatcher refuses what stepMayRun refuses and notes a refused `preview serve` or call with an expanding argument.
func roleMatcher(role string, env *Env) *matcher {
	m := strictFor(nil, env)
	m.fn = func(args []string) bool {
		refused := !stepMayRun(role, args, env, !m.unparsed)
		words := args

		if m.wrapped && len(words) > 0 {
			words = words[:len(words)-1] // the marker withUnknown appends is no expanded word
		}

		m.expandArg = m.expandArg || refused && slices.Contains(words, unknownArg)
		m.previewServe = m.previewServe || refused && len(words) > 1 && words[0] == wordPreview && words[1] == "serve"

		return refused
	}

	return m
}

// stepRefusal is the reason m refused a step's patrol call.
func stepRefusal(m *matcher, tb *roles.Table, role, worktree string) string {
	if m.expandArg && !m.opaque {
		return expandArgMsg
	}

	if m.wrapped && !m.opaque {
		return wrappedPatrolMsg
	}

	msg := stepVerbMsg(tb, role, worktree)
	// only a part step has a worktree here, and its repo is not patrol's
	if m.previewServe && role == agentCoder && worktree == "" {
		msg = strings.TrimSuffix(msg, guide) + "; the page of your worktree is the one `scripts/patrol cmux repl url` " +
			"prints; only when it prints ADDR start `make -C W preview-lane ADDR=…` in the background" + guide
	}

	return verbOrOpaque(m, msg)
}

const devkubeWriteMsg = "patrol policy: a test step edits only files its worktree tracks and writes new .sql and .php " +
	"scripts and .json bodies there, no .env, and patrol puts them back" + guide

const devkubeExecDollarMsg = "patrol policy: a $ in a scripts/*, gateway or part step bin/patrol call, quoted too, " +
	"runs it in the sandbox; write the code to a new .php file under the worktree and run " +
	"`devkube exec --file FILE W SVC php`" + guide

// dollarReason is the refusal for a $ in cmd; `devkube sql` without --write and `devkube exec` take no -f FILE.
func dollarReason(cmd string) string {
	if strings.Contains(cmd, " devkube exec ") {
		return devkubeExecDollarMsg
	}

	if strings.Contains(cmd, " devkube sql ") && !strings.Contains(cmd, "--write") {
		return devkubeSQLDollarMsg
	}

	return dollarMsg
}

const trustedEnvMsg = "patrol policy: a step does not assign, export, loop over or fill with read, print -v, " +
	"mapfile/readarray TMPDIR, HOME, CURL_HOME, XDG_CONFIG_HOME, SSLKEYLOGFILE, GOFLAGS or GOENV, declare a nameref, " +
	"pass -m to export, declare, typeset, readonly or local, " +
	"nor pass env or export an expanding word, assign one in arithmetic, or name one as an operand; " +
	"a NAME= pattern is refused too unless grep or rg reads it" + guide

const envExpandsMsg = "patrol policy: env was passed an expanding word, which it may take for an assignment or a command; " +
	"set the variable as a prefix, `NAME=… CMD` without env, or write the value literally" + guide

func trustedEnv() []string {
	return []string{"TMPDIR", "HOME", "CURL_HOME", "XDG_CONFIG_HOME", "SSLKEYLOGFILE", "GOFLAGS", "GOENV"}
}

// isTrustedName: s without its subscript is a trusted variable.
func isTrustedName(s string) bool {
	name, _, _ := strings.Cut(s, "[")

	return slices.Contains(trustedEnv(), name)
}

func envTrusted(words []word, depth int, withEnv bool) bool {
	return exportsTrusted(words) || withEnv && envExpands(words) || splitAssigns(words, depth, withEnv)
}

// skippable is a word before the command: a wrapper or a control keyword other than a loop header.
func skippable(w string) bool {
	return w == wordBuiltin || w == wordCmd || keywords()[w] && w != wordFor && w != wordSelect
}

// bindsTrusted is a command that may set a trusted variable: read, mapfile, readarray, printf -v, print -v, a for or
// select loop, a nameref or -m declaration, or any other tool but a text search, echo, print, printf, printenv, git and
// `go env` given the name as an operand or in an option cluster.
func bindsTrusted(words []word) bool {
	i := toolIndex(words)
	if i >= len(words) {
		return false
	}

	tool, rest := words[i].Text, words[i+1:]

	switch tool {
	case wordFor, wordSelect:
		return len(rest) > 0 && (rest[0].Expands || isTrustedName(rest[0].Text))
	case "read", "mapfile", "readarray":
		if slices.ContainsFunc(rest, func(w word) bool { return w.Expands || isTrustedName(w.Text) }) {
			return true
		}
	case wordPrintf:
		return printfBinds(rest)
	case wordPrint:
		return printBinds(rest)
	}

	if declaresNameref(tool, rest) || declaresPattern(tool, rest) || expandsName(path.Base(tool), rest) {
		return true
	}

	return !dataTool(words[i:]) && slices.ContainsFunc(rest, namesTrusted)
}

// toolIndex is the index of the word that runs, behind the wrappers and the keywords but a loop's.
func toolIndex(words []word) int {
	i := 0

	for i < len(words) {
		base := path.Base(words[i].Text)

		switch {
		case skippable(words[i].Text):
			i++
		case slices.Contains(wrappers(), base):
			i = skipOptions(words, i+1, base)
		default:
			return i
		}
	}

	return i
}

// namesTrusted is a trusted variable's name as an operand, with a zsh prompt or a subscript, or at the end of an
// option cluster.
func namesTrusted(w word) bool {
	t, _, _ := strings.Cut(w.Text, "?")
	if isTrustedName(t) {
		return true
	}

	if len(t) < 2 || t[0] != '-' && t[0] != '+' || strings.HasPrefix(t, "--") {
		return false
	}

	name, _, _ := strings.Cut(t, "[")

	return slices.ContainsFunc(trustedEnv(), func(n string) bool { return strings.HasSuffix(name, n) })
}

// expandsName is an expanding word where a builtin takes a variable name: getopts' second operand, the name after
// wait -p or set -A, any operand of zstyle -s, -b or -a.
func expandsName(tool string, rest []word) bool {
	flag := func(f string) bool {
		return slices.ContainsFunc(rest, func(w word) bool { return w.Text == f })
	}

	switch tool {
	case "getopts":
		return len(rest) > 1 && rest[1].Expands
	case "zstyle":
		return (flag("-s") || flag("-b") || flag("-a")) && slices.ContainsFunc(rest, func(w word) bool { return w.Expands })
	case wordWait, wordSetCmd:
		return expandsAfterFlag(tool, rest)
	}

	return false
}

// expandsAfterFlag says wait -p or set -A is followed by an expanding word.
func expandsAfterFlag(tool string, rest []word) bool {
	for k, w := range rest[:max(len(rest)-1, 0)] {
		if (w.Text == optPFlag && tool == wordWait || (w.Text == optAfter || w.Text == "+A") && tool == wordSetCmd) && rest[k+1].Expands {
			return true
		}
	}

	return false
}

// dataTool takes names as data: a text search without `--pre`, `patrol issue find` by path, echo, print, printf,
// printenv, git and `go env` without -w or -u.
func dataTool(words []word) bool {
	if search, pre := searchCall(words); search {
		return !pre
	}

	switch path.Base(words[0].Text) {
	case patrolBin:
		return strings.Contains(words[0].Text, "/") && len(words) > 2 && words[1].Text == wordIssue && words[2].Text == wordFind
	case wordEcho, wordPrint, wordPrintf, "printenv", toolGit:
		return true
	case wordGo:
		return len(words) > 1 && words[1].Text == cmdEnv &&
			!slices.ContainsFunc(words, func(w word) bool { return w.Text == optWFlag || w.Text == optUser })
	}

	return false
}

// printBinds is a -v option of zsh's print, in a cluster too, whose name is trusted or expands.
func printBinds(rest []word) bool {
	for k, w := range rest {
		if w.Text == optEnd {
			return false
		}

		if !strings.HasPrefix(w.Text, "-") {
			continue
		}

		_, name, ok := strings.Cut(w.Text, "v")
		if !ok {
			continue
		}

		expands := w.Expands

		if name == "" && k+1 < len(rest) {
			name = rest[k+1].Text
			expands = rest[k+1].Expands
		}

		if expands || isTrustedName(name) {
			return true
		}
	}

	return false
}

// printfBinds is a `-v NAME` or `-vNAME` among printf's operands.
func printfBinds(rest []word) bool {
	for k, w := range rest {
		name, bundled := strings.CutPrefix(w.Text, "-v")
		if !bundled {
			continue
		}

		expands := w.Expands

		if name == "" && k+1 < len(rest) {
			name = rest[k+1].Text
			expands = rest[k+1].Expands
		}

		if expands || isTrustedName(name) {
			return true
		}
	}

	return false
}

// assignsTrusted is a call that sets a variable the step write scope trusts or curl reads its config from.
func assignsTrusted(cmd string, depth int) bool { return trustedAssigns(cmd, depth, true) }

// trustedAssigns is assignsTrusted; withEnv also counts an expanding word among env's operands.
func trustedAssigns(cmd string, depth int, withEnv bool) bool {
	if depth > maxApplyDepth {
		return true
	}

	c := split(cmd)

	for _, sub := range c.Subs {
		if trustedAssigns(sub, depth+1, withEnv) {
			return true
		}
	}

	if c.ArithAssign || slices.ContainsFunc(c.Coprocs, func(w word) bool { return w.Expands || isTrustedName(w.Text) }) {
		return true
	}

	return slices.ContainsFunc(c.Cmds, func(sc command) bool { return cmdAssignsTrusted(&sc, depth, withEnv) })
}

// cmdAssignsTrusted is trustedAssigns for one simple command and the scripts its words run.
func cmdAssignsTrusted(sc *command, depth int, withEnv bool) bool {
	if slices.ContainsFunc(sc.Vars, isTrustedAssign) || wordsAssign(sc.Words) || bindsTrusted(sc.Words) ||
		envTrusted(sc.Words, depth, withEnv) {
		return true
	}

	return slices.ContainsFunc(scriptsOf(sc.Words), func(text string) bool { return trustedAssigns(text, depth+1, withEnv) })
}

const hiddenSubMsg = "patrol policy: a quoted subscript or arithmetic text holds a substitution that a builtin would " +
	"run unseen; run the inner command on its own, or use grep or rg to search for such a text" + guide

// hidesSub is a call, its substitutions or its inner scripts holding a quoted substitution a builtin may run.
func hidesSub(cmd string, depth int) bool {
	if depth > maxApplyDepth {
		return true
	}

	c := split(cmd)
	if c.HiddenSub {
		return true
	}

	if slices.ContainsFunc(c.Subs, func(sub string) bool { return hidesSub(sub, depth+1) }) {
		return true
	}

	return slices.ContainsFunc(c.Cmds, func(sc command) bool {
		return slices.ContainsFunc(scriptsOf(sc.Words), func(text string) bool { return hidesSub(text, depth+1) })
	})
}

// scriptsOf are the scripts words run: a shell's -c script or eval's, and those of a find's -exec shells.
func scriptsOf(words []word) []string {
	if s, ok := innerScript(words); ok {
		return []string{s.Text}
	}

	i := skipWrappers(words)
	if i >= len(words) || filepath.Base(words[i].Text) != wordFind {
		return nil
	}

	var out []string

	for _, cmd := range findCommands(words[i+1:]) {
		if s, ok := shellScript(cmd); ok {
			out = append(out, s.Text)
		}
	}

	return out
}

func exportsTrusted(words []word) bool {
	return len(words) > 0 && slices.Contains([]string{wordExport, wordDecl, wordTypeset, wordRO, wordLocal}, path.Base(words[0].Text)) &&
		slices.ContainsFunc(words[1:], func(w word) bool { return (w.Expands && !isAssign(w.Text)) || isTrustedName(w.Text) })
}

// envExpands is an expanding word env may take as an assignment; in a text search without `--pre`, `env` is a path.
func envExpands(words []word) bool {
	search, pre := searchCall(words)
	if search && !pre {
		return false
	}

	for i, w := range words {
		if w.Expands || path.Base(w.Text) != cmdEnv {
			continue
		}

		rest := words[i+1:]

		upTo := min(envOpts(rest).cmd+1, len(rest))
		if pre {
			upTo = len(rest)
		}

		if slices.ContainsFunc(rest[:upTo], func(x word) bool { return x.Expands }) {
			return true
		}
	}

	return false
}

const (
	cmdRg   = "rg"
	flagPre = "--pre"
)

// searchCall is a literal text search; pre: rg hands `--pre`'s command the searched files, so any later word may reach it.
func searchCall(words []word) (search, pre bool) {
	if len(words) == 0 || words[0].Expands {
		return false, false
	}

	base := path.Base(words[0].Text)
	if !searchTool.MatchString(base) {
		return false, false
	}

	return true, base == cmdRg && slices.ContainsFunc(words, isPreFlag)
}

func isPreFlag(w word) bool { return w.Text == flagPre || strings.HasPrefix(w.Text, flagPre+"=") }

// splitAssigns is an env -S line, behind any prefix word, that assigns a trusted variable.
func splitAssigns(words []word, depth int, withEnv bool) bool {
	for i, w := range words {
		if w.Expands {
			continue
		}

		if line, _, ok := envSplit(words[i:]); ok && line != "" && trustedAssigns(line, depth+1, withEnv) {
			return true
		}
	}

	return false
}

var searchTool = regexp.MustCompile(`^(?:[ef]?grep|rg)$`)

// wordsAssign is an assignment word of a call that is not a text search, where `HOME=` is a pattern.
func wordsAssign(words []word) bool {
	if len(words) > 0 {
		base := path.Base(words[0].Text)
		if searchTool.MatchString(base) {
			return false
		}
	}

	return slices.ContainsFunc(words, func(w word) bool { return isTrustedAssign(w.Text) })
}

func isTrustedAssign(w string) bool {
	// a subscript may hold spaces, which split the name from its =
	if name, sub, ok := strings.Cut(w, "["); ok && isTrustedName(name) &&
		(strings.Contains(sub, "]=") || strings.Contains(sub, "]+=")) {
		return true
	}

	for part := range strings.FieldsSeq(w) {
		name, _, ok := strings.Cut(part, "=")
		if ok && isTrustedName(strings.TrimSuffix(name, "+")) {
			return true
		}
	}

	return false
}

// verbsText renders verbs, those sharing a first word joined as `issue show|list`.
func verbsText(verbs []string) string {
	var order []string

	tails := map[string][]string{}

	for _, v := range verbs {
		first, tail, _ := strings.Cut(v, " ")
		if !slices.Contains(order, first) {
			order = append(order, first)
		}

		if tail != "" {
			tails[first] = append(tails[first], tail)
		}
	}

	out := make([]string, 0, len(order))

	for _, first := range order {
		out = append(out, strings.TrimSpace(first+" "+strings.Join(tails[first], "|")))
	}

	return strings.Join(out, ", ")
}

const maxNamedWord = 60

// opaqueMsg names the word the gate could not name and, for one split out of a heredoc body, that heredoc's reader.
func opaqueMsg(word, reader string) string {
	if r := []rune(word); len(r) > maxNamedWord {
		word = string(r[:maxNamedWord]) + "…"
	}

	msg := "patrol policy: the gate cannot name the command word «" + word + "» (an expanding command word, " +
		"or a backtick or `$(` inside double quotes); single-quote such a pattern or run the inner command first"
	if reader != "" {
		msg += ". It is in the body of the `" + reader + "` heredoc, which the gate reads as shell unless the heredoc " +
			"stands alone: a `cat`, `tee` or `git commit -F -` reader on its own line (`cd DIR` may precede it), not " +
			"piped, nothing after the delimiter; `python3` may follow other commands; no earlier function or alias may " +
			"redefine the reader and no earlier `exec` may redirect"
	}

	return msg + guide
}

const expandArgMsg = "patrol policy: an argument holds an unquoted glob or expansion (`[…]`, `*`, `?`, `$`) " +
	"the gate cannot read; single-quote it, as in --set 'a.b[0].c=d'" + guide

const wrappedPatrolMsg = "patrol policy: the command holds a path to the patrol binary as an argument and may run or copy it; " +
	"call patrol directly, or drop the path from the command" + guide

// verbOrOpaque is opaqueMsg when m refused on a word it cannot name, else the verb message.
func verbOrOpaque(m *matcher, verbMsg string) string {
	if m.opaque {
		return opaqueMsg(m.word, m.heredoc)
	}

	return verbMsg
}

func stepVerbMsg(tb *roles.Table, role, worktree string) string {
	row := tb.For(role, roles.Step)
	if len(row.Verbs) == 0 {
		return "patrol policy: a " + role + " step runs no patrol command beyond a part's `make`" + guide
	}

	msg := "patrol policy: a " + role + " step runs only patrol " + verbsText(row.Verbs) +
		", `--help` of any command with no flags before it, a bare `patrol` or group (`" + strings.Join(row.Groups, "`, `") +
		"`) and a part's `make`;" +
		" `issue show`, `part show`, `review show` and `item show` look an item up"

	if role == agentTester && worktree != "" {
		msg += "; a devkube verb on a worktree takes the step's own as its first argument: devkube VERB " + worktree + " [flags]"
	}

	return msg + guide
}

// stepUsage is rowUsage of a step role that runs patrol verbs.
func stepUsage(tb *roles.Table, role string, args []string, clean bool) bool {
	row := tb.For(role, roles.Step)

	return len(row.Verbs) != 0 && rowUsage(row, args, clean)
}

// rowUsage is a call that only prints usage: bare `patrol`, a bare group of row, or a cleanly split helpOnly call.
func rowUsage(row *roles.Row, args []string, clean bool) bool {
	if len(args) == 0 || len(args) == 1 && slices.Contains(row.Groups, args[0]) {
		return true
	}

	return clean && helpOnly(args)
}

// helpOnly is words the gate reads, none an option, then `--help`/`-h`.
func helpOnly(args []string) bool {
	return helpLast(args) && !slices.ContainsFunc(args[:len(args)-1], func(a string) bool {
		return a == unknownArg || strings.HasPrefix(a, "-")
	})
}

func helpLast(args []string) bool {
	return len(args) > 0 && slices.Contains(strings.Fields("--help -h"), args[len(args)-1])
}

// stepMayRun is a patrol call the step role runs: no option before the verb, no -c anywhere, no unknown word.
func stepMayRun(role string, args []string, env *Env, clean bool) bool {
	if slices.ContainsFunc(args, unsafeArg) {
		return false
	}

	if stepUsage(env.Roles, role, args, clean) {
		return true
	}

	if len(args) == 0 || strings.HasPrefix(args[0], "-") || helpLast(args) {
		return false
	}

	if args[0] == wordMake {
		return stepMake(role, args[1:], env)
	}

	if args[0] == wordDevkube && role == agentTester {
		return stepDevkube(args, env)
	}

	return stepVerb(env.Roles, role, args)
}

// stepVerb matches the role's verbs by prefix, so `reset` passes only alone, else `reset --go` would too.
func stepVerb(tb *roles.Table, role string, args []string) bool {
	return (args[0] != wordReset || len(args) == 1) && tb.For(role, roles.Step).Runs(args)
}

// stepDevkube is a test step's `devkube VERB`; a verb on a worktree names the step's own.
func stepDevkube(args []string, env *Env) bool {
	const verbAndWorktree = 3

	if len(args) < verbAndWorktree-1 {
		return false
	}

	switch {
	case slices.Contains(strings.Fields("http grpc status query"), args[1]):
		return true
	case slices.Contains(strings.Fields("up ui-up deploy down wait logs forward sql exec redis"), args[1]):
		if env.Worktree == "" {
			return false
		}

		w, ok := devkubeWorktreeArg(args[2:])
		if !ok {
			return false
		}

		if !filepath.IsAbs(w) {
			if env.CwdMoved || env.Cwd == "" {
				return false
			}

			w = filepath.Join(env.Cwd, w)
		}

		return realPath(w) == realPath(env.Worktree)
	}

	return false
}

// devkubeValueFlags are the devkube flags whose value is the next word.
func devkubeValueFlags() []string { return strings.Fields("--set --since --tail --file --wait -d -U") }

// devkubeWorktreeArg is the first word of args (the words after the verb) that kong reads as the worktree.
func devkubeWorktreeArg(args []string) (string, bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]

		switch {
		case strings.Trim(a, "-") == "" && len(a) > 1:
			return "", false
		case !strings.HasPrefix(a, "-") || a == "-":
			return a, true
		case slices.Contains(devkubeValueFlags(), a):
			i++
		}
	}

	return "", false
}

// unsafeArg is a word the gate cannot read or kong takes for -c/--config.
func unsafeArg(a string) bool {
	name, _, _ := strings.Cut(a, "=")

	return a == unknownArg || name == optAbbrev || name == optConfig ||
		len(a) > 1 && a[0] == '-' && a[1] != '-' && strings.ContainsRune(a, 'c')
}

// stepMake is `make [--fresh-volumes] T [NAME=VALUE]…` from a part's coder or reviewer in its worktree; a step never
// names W.
func stepMake(role string, args []string, env *Env) bool {
	if env.Worktree == "" || role != agentCoder && role != agentReviewer {
		return false
	}

	if len(args) > 0 && args[0] == "--fresh-volumes" {
		args = args[1:]
	}

	plain, ok := makePlain(args)

	return ok && len(plain) == 1 && makeTarget.MatchString(plain[0])
}

// makePlain is the W and T before the trailing NAME=VALUE words; not ok when one of those is not a make variable.
func makePlain(args []string) ([]string, bool) {
	n := slices.IndexFunc(args, func(a string) bool { return strings.Contains(a, "=") })
	if n < 0 {
		return args, true
	}

	for _, v := range args[n:] {
		if name, _, _ := strings.Cut(v, "="); !makeVar.MatchString(name) {
			return nil, false
		}
	}

	return args[:n], true
}

// stepItem is the item ID of a flow step session `item:ID:ROLE:N`.
func stepItem(name string) int64 {
	n, _ := tracker.ParseStepSession(name)

	return n.Item
}

// stepRole is the ROLE of a flow step session `item:ID:ROLE:N`.
func stepRole(name string) (string, bool) {
	if s, ok := tracker.ParseSession(name); ok && s.Kind == tracker.SessionStep {
		return s.Role, true
	}

	return "", false
}

// SessionRole is the role of a planner (`KEY`), a research chat (`chat-KEY`), an agent chat (`chat-agent-NAME`), a review
// chat (`chat-review-ID`), a chat (`chat-…`) or a rollout check (`rollout:…`) session; any other name has none.
func SessionRole(name string) (string, bool) {
	s, ok := tracker.ParseSession(name)
	if !ok {
		return "", false
	}

	switch s.Kind {
	case tracker.SessionPlanner:
		return roles.Planner, true
	case tracker.SessionResearchChat:
		return roles.ResearchChat, true
	case tracker.SessionAgentChat:
		return roles.AgentChat, true
	case tracker.SessionReviewChat:
		return roles.ReviewChat, true
	case tracker.SessionChat:
		return roles.Chat, true
	case tracker.SessionRollout:
		return roles.Rollout, true
	}

	return "", false
}

// SessionRow is the grant row of session name, an agent chat on the worktree tree or the REPOS worktrees trees
// getting the worktree or repos chat's; false for a name with no session role.
func SessionRow(tb *roles.Table, name, tree string, trees []string) (*roles.Row, bool) {
	role, ok := sessionRole(name, &Env{ChatTree: tree, ChatTrees: trees, Roles: tb})
	if !ok {
		return nil, false
	}

	return sessionRow(tb, name, role), true
}

// sessionRow is the row of session name in role: an agent chat's is its agent's Session row.
func sessionRow(tb *roles.Table, name, role string) *roles.Row {
	if s, ok := tracker.ParseSession(name); ok && s.Kind == tracker.SessionAgentChat && role == roles.AgentChat {
		return tb.For(s.Agent, roles.Session)
	}

	return tb.For(role, roles.Session)
}

// judgeSession refuses a patrol verb outside the session's list.
func judgeSession(cmd, name, role string, env *Env) Decision {
	row := sessionRow(env.Roles, name, role)

	m := strictFor(nil, env)
	m.fn = func(args []string) bool { return !sessionMayRun(row, args, !m.unparsed) }

	if verbIn(cmd, 0, m) {
		return Decision{Verdict: Deny, Reason: verbOrOpaque(m, sessionVerbMsg(env.Roles, name, role))}
	}

	return Decision{}
}

// sessionMayRun is a patrol call a session role runs: no option before the verb, no -c anywhere, no unknown word.
func sessionMayRun(row *roles.Row, args []string, clean bool) bool {
	if slices.ContainsFunc(args, unsafeArg) {
		return false
	}

	if rowUsage(row, args, clean) {
		return true
	}

	return !strings.HasPrefix(args[0], "-") && !helpLast(args) && row.Runs(args)
}

func sessionVerbMsg(tb *roles.Table, name, role string) string {
	label := map[string]string{
		roles.Planner: "a planner", roles.Chat: "a chat", roles.ResearchChat: "a research chat", roles.AgentChat: "an agent chat",
		roles.WorktreeChat: "a worktree chat", roles.ReposChat: "a repos chat", roles.ReviewChat: "a review chat",
		roles.Rollout: "a rollout check",
	}[role]
	row := sessionRow(tb, name, role)

	act := ""

	switch role {
	case roles.AgentChat:
		act = "; it files issues, asks, instructions and messages and replies to `#ID` messages in the typed answer of " +
			"`scripts/patrol agent act -f FILE`"
	case roles.Planner:
		act = "; work for another task goes to its planner with `scripts/patrol say KEY TEXT`"
	}

	return "patrol policy: " + label + " session runs only patrol " + verbsText(row.Verbs) +
		", `--help` of any command with no flags before it and a bare `patrol` or group (`" +
		strings.Join(row.Groups, "`, `") + "`)" + act + guide
}

// judgeStepWrite denies a step session's write outside what its role may write.
func judgeStepWrite(name, file string, env Env) Decision { //nolint:gocritic // value, as Evaluate
	role, ok := stepRole(name)
	if !ok || file == "" {
		return Decision{}
	}

	env.Item = stepItem(name)

	full := file
	if !filepath.IsAbs(full) {
		full = filepath.Join(env.Cwd, full)
	}

	if d := judgeHeld(full, role, &env); d.Verdict != "" {
		return d
	}

	if stepMayWrite(file, role, &env) {
		return Decision{}
	}

	switch role {
	case agentCoder:
		return Decision{Verdict: Deny, Reason: coderWriteMsg}
	case agentTester:
		return Decision{Verdict: Deny, Reason: devkubeWriteMsg}
	}

	return Decision{Verdict: Deny, Reason: writeMsg}
}

// judgeHeld refuses a write into a shipping worktree, and an issue coder's of a lane file that is only proposed.
func judgeHeld(file, role string, env *Env) Decision {
	if env.Frozen && env.Worktree != "" && within(realPath(file), realPath(env.Worktree)) {
		return Decision{Verdict: Deny, Reason: frozenMsg}
	}

	if role != agentCoder || env.Worktree != "" {
		return Decision{}
	}

	rel, ok := protectedInLane(file, env.Root)
	if !ok {
		return Decision{}
	}

	return Decision{Verdict: Deny, Reason: laneProtectMsg(rel)}
}

// laneProtectMsg refuses an issue coder's write of the protected lane file rel.
func laneProtectMsg(rel string) string {
	return "patrol policy: " + rel + " is protected: write the whole new file " +
		"as a draft in the dir the step prompt names and run `scripts/patrol propose " + rel +
		" -f DRAFT -m WHY`; it lands with the issue" + guide
}

func lanesDir(root string) string { return filepath.Join(root, paths.WorkDir, "issues", "lanes") }

// laneRel is file's slash path inside its issue lane.
func laneRel(file, root string) (string, bool) {
	rel, err := filepath.Rel(realPath(lanesDir(root)), realPath(file))
	if err != nil || !filepath.IsLocal(rel) {
		return "", false
	}

	_, rel, ok := strings.Cut(filepath.ToSlash(rel), "/")

	return rel, ok
}

// protectedInLane gives file's path in its issue lane when LaneProtected covers it.
func protectedInLane(file, root string) (string, bool) {
	rel, ok := laneRel(file, root)
	if !ok {
		return "", false
	}

	return rel, LaneProtected(rel)
}

// LaneHeld reports whether an issue coder's file commands refuse rel, which `patrol propose` then takes.
func (c *Config) LaneHeld(rel string) bool {
	return LaneProtected(rel) || protectedPath(rel, c.Protected) && !strings.EqualFold(rel, tracker.WorkerBrief)
}

// LaneProtected reports whether an issue coder may only propose rel, a lane-relative slash path in any letter case.
func LaneProtected(rel string) bool {
	return tracker.Protected(rel)
}

const stateWriteMsg = "patrol policy: patrol's state dir takes commands only from `scripts/patrol send`" + guide

// judgeStateWrite refuses a write into patrol's state dir, where the inbox runs commands as the terminal would.
func judgeStateWrite(file string, env *Env) Decision {
	if file == "" || env.State == "" {
		return Decision{}
	}

	if !filepath.IsAbs(file) {
		file = filepath.Join(env.Cwd, file)
	}

	if within(file, env.State) {
		return Decision{Verdict: Deny, Reason: stateWriteMsg}
	}

	return Decision{}
}

const runWriteMsg = "patrol policy: .run is patrol's runtime state (database, locks, logs); only patrol's own commands write it" + guide

// judgeRunWrite refuses a tool write into the run dir.
func judgeRunWrite(file string, env *Env) Decision {
	if file == "" {
		return Decision{}
	}

	if !filepath.IsAbs(file) {
		file = filepath.Join(env.Cwd, file)
	}

	if within(realPath(file), realPath(filepath.Join(env.Root, paths.RunDir))) {
		return Decision{Verdict: Deny, Reason: runWriteMsg}
	}

	return Decision{}
}

func judgeWrite(name, file string, env Env) Decision { //nolint:gocritic // value, as Evaluate
	if d := judgeStateWrite(file, &env); d.Verdict != "" {
		return d
	}

	if d := judgeRunWrite(file, &env); d.Verdict != "" {
		return d
	}

	if d := plainChatWrite(name, file, &env); d.Verdict != "" {
		return d
	}

	if d, ok := scopedWrite(name, file, &env); ok {
		return d
	}

	if askSession(name) && file != "" {
		if sessionWrites(name, file, &env) {
			return JudgeDeniedWrite(file, &env)
		}

		return Decision{Verdict: Deny, Reason: askWriteMsg}
	}

	if d := judgeStepWrite(name, file, env); d.Verdict != "" {
		return d
	}

	if d := judgeOtherCard(name, file, &env); d.Verdict != "" {
		return d
	}

	return JudgeDeniedWrite(file, &env)
}

const plainChatWriteMsg = "patrol policy: a New chat does not change patrol: file it with `scripts/patrol issue add`; " +
	"here it writes only under `" + paths.WorkDir + "/` and `" + paths.LocalDir + "/`" + guide

// plainChatWrite refuses a New chat a write under the root outside _work/ and local/.
func plainChatWrite(name, file string, env *Env) Decision {
	if role, _ := SessionRole(name); role != roles.Chat || file == "" {
		return Decision{}
	}

	if !filepath.IsAbs(file) {
		file = filepath.Join(env.Cwd, file)
	}

	if !within(file, env.Root) || within(file, filepath.Join(env.Root, paths.WorkDir)) ||
		within(file, filepath.Join(env.Root, paths.LocalDir)) {
		return Decision{}
	}

	return Decision{Verdict: Deny, Reason: plainChatWriteMsg}
}

// scopedWrite judges a write of an agent's chat, plain, sketch, worktree or repos; ok is false for any other session.
func scopedWrite(name, file string, env *Env) (Decision, bool) {
	may, msg := sketchMayWrite, sketchWriteMsg

	switch {
	case file == "":
		return Decision{}, false
	case plainAgentChat(name, env):
		may, msg = sessionWrites, agentChatWriteMsg
	case len(env.ChatTrees) > 0:
		may, msg = reposChatMayWrite, reposChatWriteMsg
	case env.ChatTree != "":
		may, msg = chatTreeMayWrite, worktreeChatWriteMsg
	case env.Sketch == "":
		return Decision{}, false
	}

	if may(name, file, env) {
		return JudgeDeniedWrite(file, env), true
	}

	return Decision{Verdict: Deny, Reason: msg}, true
}

var taskKey = regexp.MustCompile(`^` + card.TaskKey + `$`)

const frozenMsg = "patrol policy: the task is shipping, so the branch stays as the user approved it at the push gate; " +
	"report what you would change under Blockers" + guide

// judgeOtherCard refuses a task's planner a write in _work outside the tasks folder, and into another task's card dir.
func judgeOtherCard(name, file string, env *Env) Decision {
	if !taskKey.MatchString(name) || file == "" {
		return Decision{}
	}

	if !filepath.IsAbs(file) {
		file = filepath.Join(env.Cwd, file)
	}

	rel, err := filepath.Rel(realPath(filepath.Join(env.Root, paths.WorkDir)), realPath(file))
	if err != nil || !filepath.IsLocal(rel) {
		return Decision{}
	}

	parts := strings.Split(filepath.ToSlash(rel), "/")
	if parts[0] != paths.TasksName {
		return Decision{Verdict: Deny, Reason: "patrol policy: _work/" + parts[0] + " is not a planner's: a planner writes " +
			"under _work/" + paths.TasksName + "/" + guide}
	}

	if len(parts) < 2 || parts[1] == name || !taskKey.MatchString(parts[1]) {
		return Decision{}
	}

	return Decision{Verdict: Deny, Reason: "patrol policy: _work/tasks/" + parts[1] + "/ is " + parts[1] + "'s card; " +
		"tell its planner with `scripts/patrol say " + parts[1] + " TEXT`" + guide}
}

// JudgeDeniedWrite refuses a write a settings rule denies, naming the rule and the proposal that reaches the user.
func JudgeDeniedWrite(file string, env *Env) Decision {
	if env.Denied == nil || file == "" {
		return Decision{}
	}

	if !filepath.IsAbs(file) {
		file = filepath.Join(env.Cwd, file)
	}

	rule, source, ok := env.Denied(file)
	if !ok {
		return Decision{}
	}

	return Decision{Verdict: Deny, Reason: fmt.Sprintf("patrol policy: %s in %s keeps you from writing %s; "+
		"write the whole new file under _work/ and run `scripts/patrol propose %s -f FILE -m WHY`, which the user "+
		"applies or rejects", rule, source, file, file) + guide}
}

// stepMayWrite: file, relative to env.Cwd, is one the role may write; a part's coder also writes its worktree.
func stepMayWrite(file, role string, env *Env) bool {
	if !filepath.IsAbs(file) {
		file = filepath.Join(env.Cwd, file)
	}

	if role == agentTester {
		return env.Worktree != "" && (trackedIn(env.Proc, file, env.Worktree) || scriptIn(env.Proc, file, env.Worktree))
	}

	coder := role == agentCoder
	if coder && coderMayWrite(file, env) {
		return true
	}

	rel, err := filepath.Rel(realPath(filepath.Join(env.Root, paths.WorkDir)), realPath(file))

	return err == nil && filepath.IsLocal(rel) && paths.StepMayWrite(filepath.ToSlash(rel), env.Item, coder)
}

// coderMayWrite says a part's coder writes file: in its worktree or its drafts dir.
func coderMayWrite(file string, env *Env) bool {
	return env.Worktree != "" && within(realPath(file), realPath(env.Worktree)) ||
		env.Drafts != "" && within(realPath(file), realPath(env.Drafts))
}

// trackedIn says file is a regular file git tracks in dir, not under .git and no .env file.
func trackedIn(h *proc.Host, file, dir string) bool {
	abs, root := realPath(file), realPath(dir)

	rel, err := filepath.Rel(root, abs)
	if err != nil || !filepath.IsLocal(rel) {
		return false
	}

	parts := strings.Split(filepath.ToSlash(rel), "/")
	if slices.Contains(parts, ".git") || strings.HasPrefix(parts[len(parts)-1], ".env") {
		return false
	}

	info, err := os.Lstat(abs)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}

	cmd, cancel := checkedGit(h, root, "ls-files", "--error-unmatch", "-z", "--", rel)
	if cmd == nil {
		return false
	}

	defer cancel()

	return cmd.Run() == nil
}

// checkedGit is a git call in root under proc's pins and h's GitTimeout, nil when root's config is refused; call the
// cancel once the cmd ends.
//
//nolint:contextcheck,nolintlint // the hook's judges take no ctx; contextcheck reads this itself
func checkedGit(h *proc.Host, root string, args ...string) (*exec.Cmd, context.CancelFunc) {
	ctx, cancel := proc.GitDeadline(proc.With(context.Background(), h))

	if proc.CheckConfig(ctx, root) != nil {
		cancel()

		return nil, nil
	}

	cmd, cancelCmd := proc.GitCmd(ctx, root, nil, args...)

	return cmd, func() { cancelCmd(); cancel() }
}

// scriptIn says file is a .sql, .php or .json file in dir that git does not ignore, new or regular, not under .git or
// .claude, no .env file or .mcp.json.
func scriptIn(h *proc.Host, file, dir string) bool {
	abs, root := realPath(file), realPath(dir)

	rel, err := filepath.Rel(root, abs)
	if err != nil || !filepath.IsLocal(rel) {
		return false
	}

	if ext := filepath.Ext(rel); ext != ".sql" && ext != ".php" && ext != ".json" || scriptBarred(rel) {
		return false
	}

	if info, lerr := os.Lstat(abs); lerr == nil && !info.Mode().IsRegular() {
		return false
	}

	cmd, cancel := checkedGit(h, root, "check-ignore", "-q", "--", rel)
	if cmd == nil {
		return false
	}

	err = cmd.Run()

	cancel()

	ee, ok := errors.AsType[*exec.ExitError](err)

	return ok && ee.ExitCode() == 1
}

// scriptBarred says the worktree path rel is under .git or .claude, an .env file or .mcp.json, whatever its case.
func scriptBarred(rel string) bool {
	parts := strings.Split(strings.ToLower(filepath.ToSlash(rel)), "/")
	last := parts[len(parts)-1]

	return slices.Contains(parts, ".git") || slices.Contains(parts, ".claude") ||
		strings.HasPrefix(last, ".env") || last == ".mcp.json"
}

// judgeApply denies, in a session, an ask's answer, the Ship and Post taps and any change of
// PATROL_SESSION that would lift its refusal.
func judgeApply(tb *roles.Table, cmd string) Decision {
	m := &matcher{}
	m.fn = func(args []string) bool { return patrolApply(tb, args, !m.unparsed) }

	if verbIn(cmd, 0, m) {
		if m.dropped {
			return Decision{Verdict: Deny, Reason: sessionMsg}
		}

		return Decision{Verdict: Deny, Reason: applyMsg}
	}

	return Decision{}
}

// auditJudgeMsg refuses `audit judge`, which judges calls under an Env its caller supplies and runs on the host.
const auditJudgeMsg = "patrol policy: `audit judge` is patrol's own land check, which no session runs; " +
	"`audit replay` judges the stored calls again" + guide

// judgeAuditJudge denies a patrol `audit` call with `judge`, or a word the gate cannot expand, anywhere after `audit`.
func judgeAuditJudge(cmd string) Decision {
	if verbIn(cmd, 0, &matcher{fn: auditJudge}) {
		return Decision{Verdict: Deny, Reason: auditJudgeMsg}
	}

	return Decision{}
}

func auditJudge(args []string) bool {
	i := slices.Index(args, wordAudit)

	return i >= 0 && slices.ContainsFunc(args[i+1:], func(a string) bool { return a == wordJudge || a == unknownArg })
}

const maxApplyDepth = 4

// verbIn is a call in cmd that match takes for the patrol arguments, or a way to lift the session check.
func verbIn(cmd string, depth int, m *matcher) bool {
	if depth > maxApplyDepth {
		return true
	}

	c := split(cmd)

	outer := m.unparsed
	m.unparsed = outer || c.Complex

	defer func() { m.unparsed = outer }()

	for _, sub := range c.Subs {
		if verbIn(sub, depth+1, m) {
			m.heredoc = cmp.Or(m.heredoc, c.SubDocs[sub])

			return true
		}
	}

	for i, sc := range c.Cmds {
		if !m.unnamed && slices.ContainsFunc(sc.Vars, isSessionAssign) {
			m.dropped = true

			return true
		}

		if appliesCmd(sc.Words, depth, m) {
			m.heredoc = cmp.Or(m.heredoc, c.CmdDocs[i])

			return true
		}
	}

	return false
}

func isSessionAssign(w string) bool {
	name, _, ok := strings.Cut(w, "=")

	return ok && strings.TrimSuffix(name, "+") == sessionVar
}

// matcher takes a patrol call's arguments; strict, for a step, an expert call or an agent run, also takes a command it
// cannot name, a stdin shell and a copy of bin/patrol (cwd resolves its path) as calls.
type matcher struct {
	fn      func([]string) bool
	strict  bool
	unnamed bool // the session has no name, so a change of PATROL_SESSION is no refusal by itself
	bin     string
	cwd     string
	opaque  bool   // set when a command word the gate cannot name made it refuse
	word    string // that word as written
	heredoc string // the reader of the heredoc body it is in

	dropped bool // set when the refusal comes from a call that drops or reassigns PATROL_SESSION

	unparsed bool // the call fn reads, or one around it, is split Complex, so its `--help` may be no word of it

	expandArg    bool // set when a refused call held an expanding argument
	wrapped      bool // set when the refused call is an unknown command around a patrol path
	previewServe bool // set when a refused call's words start `preview serve`
}

func strictFor(fn func([]string) bool, env *Env) *matcher {
	return &matcher{fn: fn, strict: true, bin: filepath.Join(env.Root, "bin", patrolBin), cwd: env.Cwd}
}

// drops notes whether a change of PATROL_SESSION refuses the call.
func (m *matcher) drops(change bool) bool {
	m.dropped = change && !m.unnamed

	return m.dropped
}

func appliesCmd(ws []word, depth int, m *matcher) bool {
	texts := make([]string, len(ws))
	for i, w := range ws {
		texts[i] = w.Text
		if w.Expands && w.Text != "[" && !isPatrolName(path.Base(w.Text)) {
			texts[i] = unknownArg
		}
	}

	keepAssigns(ws, texts)

	bodies, line, drops := unwrap(texts, m.unnamed)
	if drops {
		m.dropped = true

		return true
	}

	if line != "" {
		return verbIn(line, depth+1, m)
	}

	return slices.ContainsFunc(bodies, func(b []string) bool {
		refused := appliesBody(b, depth, m)
		if refused && m.opaque && m.word == "" {
			m.word = sourceWord(ws, texts, b)
		}

		return refused
	})
}

// sourceWord is the word of ws behind the unknown command word of body: body's own place when unwrap cut it off the
// end of texts, else the first expanding word.
func sourceWord(ws []word, texts, body []string) string {
	if i := len(texts) - len(body); i >= 0 && &texts[i] == &body[0] {
		return ws[i].Text
	}

	if i := slices.IndexFunc(ws, func(w word) bool { return w.Expands }); i >= 0 {
		return ws[i].Text
	}

	return body[0]
}

// keepAssigns leaves an expanding NAME=… operand of env in assignment shape, so unwrap skips it.
func keepAssigns(ws []word, texts []string) {
	for i, w := range ws {
		if w.Expands || path.Base(w.Text) != cmdEnv {
			continue
		}

		rest := ws[i+1:]

		for j, x := range rest[:min(envOpts(rest).cmd, len(rest))] {
			if x.Expands && isAssign(x.Text) {
				name, _, _ := strings.Cut(x.Text, "=")
				texts[i+1+j] = strings.TrimSuffix(name, "+") + "=" + unknownArg
			}
		}
	}
}

func appliesBody(texts []string, depth int, m *matcher) bool {
	if len(texts) == 0 {
		return false
	}

	rest := texts[1:]

	switch base := path.Base(texts[0]); {
	case isPatrolName(base):
		return m.fn(rest)
	case m.strict && texts[0] == unknownArg:
		m.opaque = true

		return true
	case m.strict && m.isBin(texts[0]):
		return m.fn(rest)
	case base == wordCd || base == wordPushd:
		return false
	case base == "unset":
		return m.drops(slices.Contains(rest, sessionVar))
	case slices.Contains([]string{wordExport, wordDecl, wordTypeset, wordRO}, base):
		return m.drops(declDrops(rest))
	case base == "eval":
		return verbIn(strings.Join(rest, " "), depth+1, m)
	case slices.Contains(shellNames(), base):
		return shellRuns(rest, depth, m)
	case slices.Contains(readers(), base), readsWrapper(texts[0], rest):
		return false
	}

	if m.strict && isInterpreter(path.Base(texts[0])) && slices.ContainsFunc(rest, namesPatrol) {
		return true
	}

	// an unknown command around a patrol path runs or copies it, maybe with more words
	if i := patrolPathArg(rest); i >= 0 {
		args := withUnknown(rest[i+1:], "")
		if !m.strict {
			args = args[:len(args)-1]
		}

		m.wrapped = m.strict

		refused := m.fn(args)
		m.wrapped = m.wrapped && refused

		return refused
	}

	return false
}

var interpreterRE = regexp.MustCompile(`^(python[0-9.]*|perl|ruby|node|nodejs|deno|bun|php|lua|osascript|awk|gawk|tclsh|swift)$`)

func isInterpreter(base string) bool { return interpreterRE.MatchString(base) }

// namesPatrol is a word whose inline code mentions the binary or its wrapper, which a step cannot judge.
func namesPatrol(t string) bool {
	return strings.Contains(t, "bin/"+patrolBin) || strings.Contains(t, "scripts/"+patrolBin)
}

// shellRuns judges a shell's -c script; strict, a shell reading its script from stdin is a call it cannot name.
func shellRuns(rest []string, depth int, m *matcher) bool {
	for i, t := range rest {
		if strings.HasPrefix(t, "-") && !strings.HasPrefix(t, "--") && strings.Contains(t, "c") && i+1 < len(rest) {
			return verbIn(rest[i+1], depth+1, m)
		}
	}

	return m.strict && (slices.Contains(rest, "-s") || !slices.ContainsFunc(rest, func(t string) bool { return !strings.HasPrefix(t, "-") }))
}

// isBin is a command path, not named patrol, that is bin/patrol itself or a copy of it.
func (m *matcher) isBin(cmd string) bool {
	if !strings.Contains(cmd, "/") {
		return false
	}

	if !filepath.IsAbs(cmd) {
		cmd = filepath.Join(m.cwd, cmd)
	}

	a, err := os.Stat(cmd)
	if err != nil || !a.Mode().IsRegular() {
		return false
	}

	b, err := os.Stat(m.bin)
	if err != nil || a.Size() != b.Size() {
		return false
	}

	if os.SameFile(a, b) {
		return true
	}

	x, errA := os.ReadFile(cmd)
	y, errB := os.ReadFile(m.bin)

	return errA == nil && errB == nil && bytes.Equal(x, y)
}

// answersAsk is an ask's answer, a proposal's apply, a user's tap sent from a session, an intake or a power switch
// changed, an agent's conversation cleared or a review rule changed.
func answersAsk(tb *roles.Table, args []string) bool {
	if len(args) < 2 { //nolint:mnd // a verb and its first word
		return false
	}

	switch args[0] {
	case "send":
		return slices.Contains(tb.UserTaps(), args[1])
	case wordIntake, wordPower:
		return true
	case wordFeature:
		return args[1] == "on" || args[1] == "off"
	case wordReset:
		return slices.ContainsFunc(args[1:], resetsGo)
	case wordReview, wordPart:
		return changesRule(args) || retriesTap(args) || endsPart(args)
	}

	return slices.Contains(strings.Fields(userVerbs()[args[0]]), args[1])
}

// resetsGo says a reset's argument is the --go flag the user alone gives, or one the gate cannot name.
func resetsGo(a string) bool { return a == unknownArg || a == "--go" || strings.HasPrefix(a, "--go=") }

// userVerbs are the words after a patrol group that only the user's tap says.
func userVerbs() map[string]string { return roles.UserVerbs() }

// endsPart is a part's stop or close.
func endsPart(args []string) bool {
	return args[0] == wordPart && (args[1] == "stop" || args[1] == wordClose)
}

func changesRule(args []string) bool {
	return args[0] == wordReview && args[1] == "rule" && len(args) > 2 &&
		slices.Contains([]string{wordAdd, "drop", wordEdit, unknownArg}, args[2])
}

// retriesTap is a retry of the step only the user's tap runs: a part's ship, a review's post.
func retriesTap(args []string) bool {
	step := map[string]string{wordPart: wordShip, wordReview: wordPost}[args[0]]

	return args[1] == "retry" && slices.Contains(args[2:], step)
}

// patrolApply also takes an unknown verb for an answer, and no cleanly split helpOnly call.
func patrolApply(tb *roles.Table, args []string, clean bool) bool {
	if clean && helpOnly(args) {
		return false
	}

	args = skipOpts(args)

	return slices.Contains(args[:min(2, len(args))], unknownArg) || answersAsk(tb, args) //nolint:mnd // a verb and its first word
}

const askWriteMsg = "patrol policy: an expert call writes nothing and an area run only its own folder under `" +
	sandboxset.AgentsDir + "/`; it answers in its result" + guide

func askMsg(row *roles.Row) string {
	msg := "patrol policy: an expert call or area run runs of patrol only " + verbsText(row.Verbs) +
		", `--help` of any command with no flags before it and a bare `patrol`"
	if len(row.Groups) != 0 {
		msg += " or group (`" + strings.Join(row.Groups, "`, `") + "`)"
	}

	return msg + guide
}

// judgeAsk denies an expert call a patrol verb beyond reading or a trusted variable, and scopes its writes to its own folder.
func judgeAsk(cmd, name string, env *Env) Decision {
	if !askSession(name) {
		return Decision{}
	}

	env.Scope = func(file string) bool { return sessionWrites(name, file, env) }
	env.ScopeMsg = askWriteMsg

	row := askRow(env.Roles, name)

	m := strictFor(nil, env)
	m.fn = func(args []string) bool { return patrolNotRead(row, args, !m.unparsed) }

	if verbIn(cmd, 0, m) {
		return Decision{Verdict: Deny, Reason: verbOrOpaque(m, askMsg(row))}
	}

	if hidesSub(cmd, 0) {
		return Decision{Verdict: Deny, Reason: hiddenSubMsg}
	}

	if assignsTrusted(cmd, 0) {
		return Decision{Verdict: Deny, Reason: trustedEnvMsg}
	}

	return Decision{}
}

// AreaRefused is the first patrol call of command that agent's area run may not run, "" for none.
func AreaRefused(env *Env, agent, command string) string {
	row := env.Roles.For(agent, roles.Area)
	refused := ""

	var m *matcher

	m = strictFor(func(args []string) bool {
		if !patrolNotRead(row, args, !m.unparsed) {
			return false
		}

		refused = "scripts/patrol " + strings.Join(args, " ")

		return true
	}, env)

	verbIn(command, 0, m)

	return refused
}

// askRow is the verbs row of an askSession.
func askRow(tb *roles.Table, name string) *roles.Row {
	s, _ := tracker.ParseSession(name)

	kind := roles.Ask
	if s.Kind == tracker.SessionArea {
		kind = roles.Area
	}

	return tb.For(s.Agent, kind)
}

// mayAudit says the session's rule lets it run `patrol audit`; a name with no rule may.
func mayAudit(tb *roles.Table, name string) bool {
	if designerSession(name) {
		return false
	}

	args := []string{wordAudit}

	if role, ok := stepRole(name); ok {
		return stepMayRun(role, args, &Env{Roles: tb}, true)
	}

	if askSession(name) {
		return !patrolNotRead(askRow(tb, name), args, true)
	}

	if role, ok := SessionRole(name); ok {
		return sessionMayRun(sessionRow(tb, name, role), args, true)
	}

	return true
}

// ForSession drops the `patrol audit` hint from a refusal to a session that may not run it.
func ForSession(tb *roles.Table, d Decision, name string) Decision {
	if d.Verdict == Deny && !mayAudit(tb, name) {
		d.Reason = strings.ReplaceAll(d.Reason, guide, "")
	}

	return d
}

// sessionWrites: file, relative to env.Cwd, is under the folder the session alone writes, unless it is a symlink, or
// is a doc file its agent's seat grants.
func sessionWrites(name, file string, env *Env) bool {
	dir := sandboxset.Writes(name)
	if dir == "" {
		return false
	}

	if !filepath.IsAbs(file) {
		file = filepath.Join(env.Cwd, file)
	}

	root := realPath(env.Root)
	own := filepath.Join(root, dir)

	if realPath(own) == own && within(realPath(file), own) {
		return true
	}

	return grantedDoc(env.Roles, sandboxset.Writer(name), file, env.Root, root)
}

// grantedDoc: file is, with no symlink in its path, one of the doc files the agent's seats grant.
func grantedDoc(tb *roles.Table, agent, file, root, resolved string) bool {
	for _, w := range tb.WritesOf(agent) {
		if p := filepath.Join(resolved, w); (file == p || file == filepath.Join(root, w)) && realPath(p) == p {
			return true
		}
	}

	return false
}

const (
	designerPolicy = "patrol policy: the designer's Bash runs only one plain "
	designerShot   = "`scripts/patrol sidebar shot demo --out DIR [--from DIR]` (the live sidebar is not shot), "
)

const designerRest = "`scripts/patrol preview diff [--only] [--out DIR] BEFORE AFTER [ROUTE...]` (routes quoted), " +
	"`scripts/patrol preview shift PAGE ROUTE...`, `git -C WORKTREE diff|status|log|show|grep ARGS` inside the prompt's " +
	"worktree, or `grep OPTS PATTERN PATH…` there and in the main checkout's `ui/`, `docs/ui`, `docs/vocabulary.md` and " +
	"`" + sandboxset.AgentsDir + "/" + agentDesigner + "/` (a mockup or design step's `grep` also reads its issue's " +
	"sweep dir `_work/issues/sweeps/i<N>/` and dump dir `_work/issues/dumps/i<N>/`; a deep pass or expert call also " +
	"runs `git diff|log|show ARGS -- PATHS` in the main checkout with PATHS under `ui/` and `docs/ui`; the main " +
	"checkout's `app/` is not grepped: grep the worktree's copy in a step, else Read the file; `grep` also reads this " +
	"session's own `tool-results/`), `ls OPTS PATH…` of those paths and " +
	"`_work/shared/items/` (Sketch and shots folders included), not of `tool-results/`, `scripts/patrol issue show ID…` " +
	"in an expert call or area run, with literal arguments, no chain, pipe, substitution, `$` or env prefix; read a " +
	"file (the dump included) with Read instead of `cat` or `python3`, list files with `ls`, search with plain `grep` and no pipe, and " +
	"write `.` for a `$` in a pattern; read the Sketch shots in `_work/shared/items/<parent>/sketch/` with Read: `grep` and " +
	"`find` do not reach them" + guide

const agentDesigner = "designer"

// designerSession is a step, area run or expert call of the designer; its agent chat keeps the chat rules.
func designerSession(name string) bool {
	if role, ok := stepRole(name); ok {
		return role == agentDesigner
	}

	s, ok := tracker.ParseSession(name)

	return ok && (s.Kind == tracker.SessionArea || s.Kind == tracker.SessionAsk) && s.Agent == agentDesigner
}

// designerCall allows a designer session's plain preview diff, preview shift or lane read, a step's sidebar shot and
// another session's issue show; it denies other Bash.
func designerCall(cmd, name string, env *Env) (Decision, bool) {
	if !designerSession(name) {
		return Decision{}, false
	}

	_, step := stepRole(name)

	c := split(cmd)
	if step && plainSidebarShot(&c) || !step && plainIssueShow(&c) || plainPreviewDiff(&c) || plainPreviewShift(&c) {
		return Decision{Verdict: Allow}, true
	}

	if d := plainLaneRead(&c, env); d.Verdict != "" {
		return d, true
	}

	if !step && plainMainGit(&c, env) {
		return Decision{Verdict: Allow}, true
	}

	reason := designerPolicy + designerRest
	if step {
		reason = designerPolicy + designerShot + designerRest
	}

	if quotedSub(cmd) {
		reason = crudeSubMsg
	}

	return Decision{Verdict: Deny, Reason: reason}, true
}

const (
	toolGit      = "git"
	toolGrep     = "grep"
	optEnd       = "--"
	optOut       = "--out"
	optChdir     = "-C"
	optNoPager   = "--no-pager"
	optNoLocks   = "--no-optional-locks"
	optNoPagerP  = "-P"
	optPattern   = "-e"
	optFile      = "-f"
	optMaxCount  = "-m"
	optAfter     = "-A"
	optBefore    = "-B"
	subDiff      = "diff"
	subStatus    = "status"
	subLog       = "log"
	subShow      = "show"
	grepNoValue  = "EFHILTUZabchilnoqrsvwxz"
	stdinOperand = "-"
)

// plainLaneRead is one plain read-only `grep` or `ls` of the designer's readable paths, or `git` inside its lane.
// The zero Decision is not a lane read.
func plainLaneRead(c *call, env *Env) Decision {
	words, ok := plainWords(c)
	if !ok || len(words) == 0 {
		return Decision{}
	}

	switch words[0] {
	case toolGit:
		if env.DesignLane != "" {
			return laneGit(c.Cmds[0].Words, env)
		}
	case toolGrep:
		if laneGrep(words[1:], env) {
			return Decision{Verdict: Allow}
		}
	case toolLs:
		if laneList(c.Cmds[0].Words[1:], env) {
			return Decision{Verdict: Allow}
		}
	}

	return Decision{}
}

// laneList is an ls with known flags and at least one path, each a designFile or inside the shared items.
func laneList(args []word, env *Env) bool {
	spec := readTools()[toolLs]

	o, ok := spec.options(args)
	if !ok || len(o.ops) == 0 {
		return false
	}

	items := filepath.Join(env.Root, "_work", paths.SharedName, "items")

	return !slices.ContainsFunc(o.ops, func(i int) bool {
		p := args[i].Text
		full := p

		if !filepath.IsAbs(full) {
			full = filepath.Join(env.Cwd, full)
		}

		// `..` after a symlink leaves the dir the cleaned path names.
		return p == "" || dotDot(p) || !designFile(p, env) && !within(full, items)
	})
}

// plainIssueShow is one literal `scripts/patrol issue show ID…` with numeric ids and nothing around it.
func plainIssueShow(c *call) bool {
	words, ok := plainWords(c)

	const head = 3 // scripts/patrol issue show

	if !ok || len(words) <= head || !slices.Contains([]string{scriptPatrol, "./" + scriptPatrol}, words[0]) ||
		!slices.Equal(words[1:head], []string{wordIssue, subShow}) {
		return false
	}

	return !slices.ContainsFunc(words[head:], func(w string) bool { return !isCount(w) })
}

// plainMainGit is one plain `git diff|log|show` in the main checkout, limited by `--` to pathspecs in ui/ or docs/ui.
func plainMainGit(c *call, env *Env) bool {
	args, ok := plainWords(c)
	if !ok || len(args) == 0 || args[0] != toolGit {
		return false
	}

	words := c.Cmds[0].Words

	dir, i, ok := laneGitDir(words, env.Cwd)
	if !ok || i >= len(words) || dir == "" || realPath(dir) != realPath(env.Root) ||
		!slices.Contains([]string{subDiff, subLog, subShow}, args[i]) {
		return false
	}

	rest := args[i+1:]

	end := slices.Index(rest, optEnd)
	if end < 0 || end == len(rest)-1 || slices.ContainsFunc(rest[:end], mainGitArgEscapes) ||
		slices.ContainsFunc(rest[end+1:], func(p string) bool { return !uiPathspec(p, env) }) {
		return false
	}

	return judgeGit(words[1:], env, env.Cwd, false, true).Verdict != Deny
}

// mainGitArgEscapes is a word before `--` that reads past the pathspecs.
func mainGitArgEscapes(a string) bool {
	if !strings.HasPrefix(a, "-") {
		return strings.Contains(a, ":") || outsidePath(a)
	}

	// git takes an abbreviated --no-index, which compares any two files.
	return slices.Contains([]string{"--no-i", "--no-in", "--no-ind", "--no-inde", "--no-index"}, a)
}

// uiPathspec is a relative pathspec inside the main checkout's ui/ or docs/ui.
func uiPathspec(p string, env *Env) bool {
	full := filepath.Join(env.Root, p)

	return !filepath.IsAbs(p) && !strings.HasPrefix(p, ":") &&
		(within(full, filepath.Join(env.Root, "ui")) || within(full, filepath.Join(env.Root, "docs", "ui")))
}

// laneGit is a read-only git whose directory lies in the designer's lane and whose operands name no path outside it.
// The zero Decision is outside the lane; a Deny keeps judgeGit's reason.
func laneGit(words []word, env *Env) Decision {
	dir, i, ok := laneGitDir(words, env.Cwd)
	if !ok || i >= len(words) || dir == "" || !within(dir, env.DesignLane) {
		return Decision{}
	}

	args := make([]string, 0, len(words)-i-1)
	for _, w := range words[i+1:] {
		args = append(args, w.Text)
	}

	switch words[i].Text {
	case toolGrep:
		if !laneGitGrep(args, env) {
			return Decision{}
		}
	case subDiff, subStatus, subLog, subShow:
		if slices.ContainsFunc(args, func(a string) bool { return !strings.HasPrefix(a, "-") && !laneOperand(a, env) }) {
			return Decision{}
		}
	default:
		return Decision{}
	}

	if d := judgeGit(words[1:], env, env.Cwd, false, true); d.Verdict == Deny {
		return d
	}

	return Decision{Verdict: Allow}
}

// laneGitGrep is a `git grep` with known options and a pattern, every revision and pathspec inside the lane.
func laneGitGrep(args []string, env *Env) bool {
	g := grepScan{opts: true}

	for i := 0; i < len(args); i++ {
		var ok bool

		switch a := args[i]; {
		case g.opts && (a == "--cached" || a == "--untracked"):
			ok = true
		case g.opts && a == optFile:
		case g.opts && strings.HasPrefix(a, "-") && a != stdinOperand:
			i, ok = g.option(args, i)
		default:
			ok = g.operand(a)
		}

		if !ok {
			return false
		}
	}

	return g.pattern && !slices.ContainsFunc(g.paths(), func(p string) bool { return !laneOperand(p, env) })
}

// laneGitDir applies the leading `-C DIR` options to dir and returns the index of the subcommand.
func laneGitDir(words []word, from string) (dir string, sub int, ok bool) {
	dir, sub = from, 1

	for ; sub < len(words) && strings.HasPrefix(words[sub].Text, "-"); sub++ {
		switch words[sub].Text {
		case optChdir:
			if sub+1 >= len(words) {
				return "", 0, false
			}

			sub++
			dir = gitChdir(dir, words[sub])
		case optNoPager, optNoPagerP, optNoLocks:
		default:
			return "", 0, false
		}
	}

	return dir, sub, true
}

func laneOperand(a string, env *Env) bool {
	if filepath.IsAbs(a) {
		return within(a, env.DesignLane)
	}

	return !outsidePath(a)
}

func grepLongFlags() []string {
	return []string{
		"--recursive", "--line-number", "--files-with-matches", "--ignore-case", "--count", "--fixed-strings",
		"--extended-regexp", "--no-filename", "--with-filename", "--word-regexp",
	}
}

// grepScan is the walk over a grep's words: its files are the paths and the -f operands.
type grepScan struct {
	files   []string
	first   string // the first operand: the pattern, or a path once -e or -f gives the pattern
	seen    bool   // first is set, even to ""
	pattern bool
	byOpt   bool
	opts    bool
}

// paths is every file grep reads.
func (g *grepScan) paths() []string {
	if g.byOpt && g.seen {
		return append(slices.Clone(g.files), g.first)
	}

	return g.files
}

// laneGrep is a grep with known options, a pattern and a path, every path and -f file a designFile or an ownResult.
func laneGrep(args []string, env *Env) bool {
	g := grepScan{opts: true}

	for i := 0; i < len(args); i++ {
		var ok bool

		switch a := args[i]; {
		case g.opts && slices.Contains(grepGlobFlags(), a):
			i++
			ok = i < len(args) && args[i] != "" && !strings.HasPrefix(args[i], "-")
		case g.opts && strings.HasPrefix(a, "-") && a != stdinOperand:
			i, ok = g.option(args, i)
		default:
			ok = g.operand(a)
		}

		if !ok {
			return false
		}
	}

	files := g.paths()

	return g.pattern && len(files) > 0 &&
		!slices.ContainsFunc(files, func(p string) bool { return !designFile(p, env) && !ownResult(p, env) })
}

// ownResult is a path in the session's own saved outputs.
func ownResult(p string, env *Env) bool {
	// `..` after a symlink leaves the dir the cleaned path names.
	if dotDot(p) {
		return false
	}

	if !filepath.IsAbs(p) {
		p = filepath.Join(env.Cwd, p)
	}

	return within(p, env.ToolResults)
}

// option consumes the option at args[i] and returns the index of its last word; ok is false for an unknown one.
func (g *grepScan) option(args []string, i int) (int, bool) {
	a := args[i]

	switch {
	case a == optEnd:
		g.opts = false
	case slices.Contains(grepLongFlags(), a):
	case a == optPattern || a == optFile:
		return g.valued(args, i)
	case slices.Contains([]string{optAfter, optBefore, optChdir, optMaxCount}, a):
		return i + 1, i+1 < len(args) && isCount(args[i+1])
	default:
		return i, grepGlobOption(a) || grepAttachedCount(a) || grepCluster(a)
	}

	return i, true
}

func grepGlobFlags() []string { return strings.Fields("--include --exclude --exclude-dir") }

// grepGlobOption is a grepGlobFlags option with a non-empty glob after `=`.
func grepGlobOption(a string) bool {
	name, glob, ok := strings.Cut(a, "=")

	return ok && glob != "" && slices.Contains(grepGlobFlags(), name)
}

// grepAttachedCount is -A, -B, -C, -m or --max-count= with the count in the same word, as in -A12.
func grepAttachedCount(a string) bool {
	for _, p := range []string{optAfter, optBefore, optChdir, optMaxCount, "--max-count="} {
		if rest, ok := strings.CutPrefix(a, p); ok {
			return isCount(rest)
		}
	}

	return false
}

func isCount(s string) bool { return s != "" && strings.Trim(s, "0123456789") == "" }

// grepCluster is a short option group of flags that take no value.
func grepCluster(a string) bool {
	return len(a) > 1 && a[1] != '-' && strings.Trim(a[1:], grepNoValue) == ""
}

// valued takes the pattern of -e or the file of -f at args[i+1].
func (g *grepScan) valued(args []string, i int) (int, bool) {
	if i+1 >= len(args) {
		return i, false
	}

	if args[i] == optFile {
		g.files = append(g.files, args[i+1])
	}

	g.pattern, g.byOpt = true, true

	return i + 1, true
}

// operand takes the first word as the pattern and the rest as paths; a lone `-` would read stdin.
func (g *grepScan) operand(a string) bool {
	if a == stdinOperand {
		return false
	}

	switch {
	case g.byOpt || g.seen:
		g.files = append(g.files, a)
	default:
		g.first, g.seen = a, true
	}

	g.pattern = true

	return true
}

// designFile is a path, relative to the cwd, that lies in the designer's lane or its issue's sweep or dump dir, the
// main checkout's ui/, docs/ui or docs/vocabulary.md, or its own folder.
func designFile(p string, env *Env) bool {
	if !filepath.IsAbs(p) {
		p = filepath.Join(env.Cwd, p)
	}

	return within(p, env.DesignLane) || within(p, env.DesignSweep) || within(p, env.DesignDump) ||
		within(p, filepath.Join(env.Root, "ui")) || within(p, filepath.Join(env.Root, "docs", "ui")) ||
		within(p, filepath.Join(env.Root, "docs", "vocabulary.md")) ||
		within(p, filepath.Join(env.Root, sandboxset.AgentDir(agentDesigner)))
}

// chatShotCall is a plain sidebar shot of the designer's agent chat whose `--out` lies in the chat's open run dir.
func chatShotCall(cmd, name string, env *Env) bool {
	if name != "chat-agent-"+agentDesigner || env.ChatRun == "" {
		return false
	}

	c := split(cmd)
	if !plainSidebarShot(&c) {
		return false
	}

	words, _ := plainWords(&c)

	i := slices.Index(words, optOut)
	if i < 0 || i+1 >= len(words) {
		return false
	}

	out := words[i+1]
	if !filepath.IsAbs(out) {
		out = filepath.Join(env.Cwd, out)
	}

	return within(out, env.ChatRun)
}

// plainSidebarShot is one literal `scripts/patrol sidebar shot demo --out DIR [--from DIR]` and nothing around it.
func plainSidebarShot(c *call) bool {
	words, ok := plainWords(c)
	if !ok {
		return false
	}

	const head = 4 // scripts/patrol sidebar shot WHICH

	if len(words) < head || !slices.Contains([]string{scriptPatrol, "./" + scriptPatrol}, words[0]) ||
		!slices.Equal(words[1:3], []string{"sidebar", "shot"}) || words[3] != "demo" {
		return false
	}

	return shotFlags(words[head:])
}

// plainPreviewDiff is one literal `scripts/patrol preview diff [--only] [--out DIR] BEFORE AFTER [ROUTE...]`, its flags
// in either order, and nothing around it.
func plainPreviewDiff(c *call) bool {
	words, ok := plainWords(c)

	const head = 3 // scripts/patrol preview diff

	if !ok || len(words) < head || !slices.Contains([]string{scriptPatrol, "./" + scriptPatrol}, words[0]) ||
		!slices.Equal(words[1:head], []string{wordPreview, subDiff}) {
		return false
	}

	rest := diffPagesWords(words[head:])

	const pages = 2

	return len(rest) >= pages && !slices.ContainsFunc(rest, func(w string) bool { return w == "" || strings.HasPrefix(w, "-") })
}

// plainPreviewShift is one literal `scripts/patrol preview shift PAGE ROUTE...`, no flags, and nothing around it.
func plainPreviewShift(c *call) bool {
	words, ok := plainWords(c)

	const head = 3 // scripts/patrol preview shift

	if !ok || len(words) < head+2 || !slices.Contains([]string{scriptPatrol, "./" + scriptPatrol}, words[0]) ||
		!slices.Equal(words[1:head], []string{wordPreview, "shift"}) {
		return false
	}

	return !slices.ContainsFunc(words[head:], func(w string) bool { return w == "" || strings.HasPrefix(w, "-") })
}

// diffPagesWords is rest past a leading `--only` and `--out DIR`, each at most once.
func diffPagesWords(rest []string) []string {
	seen := map[string]bool{}

	for len(rest) > 0 && !seen[rest[0]] {
		flag := rest[0]
		n := diffFlagWords(rest)

		if n == 0 {
			break
		}

		seen[flag], rest = true, rest[n:]
	}

	return rest
}

// diffFlagWords is the words the flag at the head of rest takes, 0 for no allowed flag.
func diffFlagWords(rest []string) int {
	const withValue = 2

	switch {
	case rest[0] == "--only":
		return 1
	case rest[0] == optOut && len(rest) > 1 && rest[1] != "" && !strings.HasPrefix(rest[1], "-"):
		return withValue
	}

	return 0
}

// plainWords is the words of one literal command; a `scripts/patrol` one takes no `$`, which misses excludedCommands.
func plainWords(c *call) ([]string, bool) {
	if len(c.Cmds) != 1 || !loneCall(c) || !loneCommand(&c.Cmds[0]) {
		return nil, false
	}

	words := make([]string, len(c.Cmds[0].Words))

	for i, w := range c.Cmds[0].Words {
		words[i] = w.Text
	}

	if len(words) > 0 && strings.TrimPrefix(words[0], "./") == scriptPatrol &&
		slices.ContainsFunc(words, func(w string) bool { return strings.Contains(w, "$") }) {
		return nil, false
	}

	return words, true
}

// loneCall is a call with no substitution, group, redirect or background command around its commands.
func loneCall(c *call) bool {
	return len(c.Subs) == 0 && !c.Complex && !c.Group && !c.Background && !c.Redirect && !c.AnyRedirect
}

// loneCommand is a command with literal words only and no assignment or redirect.
func loneCommand(sc *command) bool {
	return sc.Sep == "" && !sc.Assigns && !sc.Redirects && len(sc.Vars) == 0 && !slices.ContainsFunc(sc.Words, notLiteral)
}

// notLiteral is a word with an expansion or a backtick; an unquoted `--include=*.ts` glob is literal.
func notLiteral(w word) bool {
	if strings.ContainsAny(w.Text, "$`~") {
		return w.Expands || strings.Contains(w.Text, "`")
	}

	return w.Expands && !grepGlobOption(w.Text)
}

const scriptPatrol = "scripts/patrol"

// shotFlags is a `--out DIR` with an optional `--from DIR`, each once, in any order.
func shotFlags(rest []string) bool {
	seen := map[string]bool{}

	for ; len(rest) >= 2; rest = rest[2:] {
		flag, val := rest[0], rest[1]
		if flag != optOut && flag != "--from" || seen[flag] || val == "" || strings.HasPrefix(val, "-") {
			return false
		}

		seen[flag] = true
	}

	return len(rest) == 0 && seen[optOut]
}

// askSession is a `patrol ask` session, `ask:AGENT:N`, or an agent run, `area:AGENT:N`.
func askSession(name string) bool {
	s, ok := tracker.ParseSession(name)

	return ok && (s.Kind == tracker.SessionAsk || s.Kind == tracker.SessionArea)
}

// patrolNotRead is a patrol call outside what an expert call or area run may run.
func patrolNotRead(row *roles.Row, args []string, clean bool) bool {
	if len(args) == 0 {
		return false
	}

	if slices.ContainsFunc(args, unsafeArg) {
		return true
	}

	if rowUsage(row, args, clean) {
		return false
	}

	return strings.HasPrefix(args[0], "-") || !row.Runs(args)
}

// skipOpts drops leading options; `-c`, `--c` and `--config` take the next word, `-c=X`, `--config=X` and `-cX` are one word.
func skipOpts(args []string) []string {
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		if slices.Contains([]string{optShort, optAbbrev, optConfig}, args[0]) && len(args) > 1 {
			args = args[1:]
		}

		args = args[1:]
	}

	return args
}

// envDrops is env with PATROL_SESSION assigned or unset, or with an empty environment.
func envDrops(args []string) bool {
	for i, a := range args {
		switch {
		case isSessionAssign(a), a == optIgnore, a == "-", a == "--ignore-environment", a == optUnset+"="+sessionVar,
			a == optUser+sessionVar, a == optUser && i+1 < len(args) && args[i+1] == sessionVar,
			a == optUnset && i+1 < len(args) && args[i+1] == sessionVar:
			return true
		case !strings.HasPrefix(a, "-") && !strings.Contains(a, "="):
			return false
		}
	}

	return false
}

// declDrops is export/typeset/declare that assigns PATROL_SESSION or takes off its export flag.
func declDrops(args []string) bool {
	flag := ""

	for _, a := range args {
		switch {
		case isSessionAssign(a):
			return true
		case a == optNoExp || a == "+x":
			flag = a
		case a == sessionVar && flag != "":
			return true
		}
	}

	return false
}

// Recorder keeps judged calls.
type Recorder interface {
	Record(ctx context.Context, c Call) error
}

// JudgeBrowser limits a browser eval to the allowed shapes and away from the page's ports and remote hosts; no verdict
// lets it run.
func JudgeBrowser(code string, ports []int, hosts ...string) Decision {
	if ReachesWeb(code, ports) || ReachesHost(code, hosts) {
		return Decision{Verdict: Deny, Reason: WebMsg}
	}

	if why := judgeScript(code); why != "" {
		return Decision{Verdict: Deny, Reason: "patrol policy: browser eval refused: " + why}
	}

	return Decision{}
}

// testerOrigin is a URL origin an eval names: scheme, host and optional port.
var testerOrigin = regexp.MustCompile(`(?i)\b(?:https?|wss?)://([^\s/?#"'` + "`" + `\\)]*)`)

// JudgeTesterBrowser is JudgeBrowser for a test step: an origin an eval names is localhost or
// 127.0.0.1 on a port from first to last, the forwarded ports of kind.devkube.ports.
func JudgeTesterBrowser(code string, first, last int) Decision {
	return judgeOrigins(code, "localhost on a forwarded devkube port",
		func(_, hostport string) bool { return forwardedHost(hostport, first, last) })
}

// judgeOrigins judges an eval each origin of which, and its host:port, reaches takes; page is what the refusal calls them.
func judgeOrigins(code, page string, reaches func(origin, hostport string) bool) Decision {
	for _, m := range testerOrigin.FindAllStringSubmatch(code, -1) {
		if !reaches(m[0], m[1]) {
			return Decision{Verdict: Deny, Reason: "patrol policy: the browser reaches only " + page}
		}
	}

	if why := judgeScript(code); why != "" {
		return Decision{Verdict: Deny, Reason: "patrol policy: browser eval refused: " + why}
	}

	return Decision{}
}

// forwardedHost says hostport is localhost or 127.0.0.1 on a port from first to last.
func forwardedHost(hostport string, first, last int) bool {
	host, port, err := net.SplitHostPort(strings.ToLower(hostport))
	if err != nil || host != "localhost" && host != "127.0.0.1" { //nolint:goconst // the forwarded ports' two names
		return false
	}

	n, err := strconv.Atoi(port)

	return err == nil && n >= first && n <= last
}

// HookAnswer is Claude Code's PreToolUse answer for a verdict.
func HookAnswer(d Decision) map[string]any {
	return map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName": "PreToolUse", "permissionDecision": d.Verdict, "permissionDecisionReason": d.Reason,
	}}
}

// ErrBadInput is undecodable stdin; the hook then blocks the call.
var ErrBadInput = errors.New("hook input is not JSON")

type brokenAudit struct{ err error }

func (b brokenAudit) Record(context.Context, Call) error { return b.err }

// BrokenAudit is the Recorder for a database that did not open.
func BrokenAudit(err error) Recorder { return brokenAudit{err} }

// toolResults is the dir Claude Code saves the large outputs of the transcript's session in; empty when unknown.
func toolResults(transcript string) string {
	session, ok := strings.CutSuffix(transcript, ".jsonl")
	if !ok || !filepath.IsAbs(session) {
		return ""
	}

	return filepath.Join(session, "tool-results")
}

// BashHook judges the Bash tool call on in, records it and writes Claude Code's answer to out when the policy has a verdict.
// A failed record is reported on errOut and costs only an allow: a deny still goes out.
func BashHook(ctx context.Context, in io.Reader, out, errOut io.Writer, rec Recorder,
	env Env, //nolint:gocritic // gate tests call it with a value
	name string, cwd func() string) error {
	var (
		req struct {
			SessionID  string          `json:"session_id"`
			Transcript string          `json:"transcript_path"`
			Cwd        string          `json:"cwd"`
			ToolName   string          `json:"tool_name"`
			ToolUseID  string          `json:"tool_use_id"`
			Input      json.RawMessage `json:"tool_input"`
			ToolInput  struct {
				Command      string `json:"command"`
				FilePath     string `json:"file_path"`
				NotebookPath string `json:"notebook_path"`
			} `json:"-"`
		}
		input map[string]json.RawMessage
	)

	if err := json.NewDecoder(in).Decode(&req); err != nil {
		return fmt.Errorf("%w: %w", ErrBadInput, err)
	}

	if len(req.Input) > 0 {
		if err := errors.Join(json.Unmarshal(req.Input, &req.ToolInput), json.Unmarshal(req.Input, &input)); err != nil {
			return fmt.Errorf("%w: %w", ErrBadInput, err)
		}
	}

	env.Unsandboxed = unsandboxed(input)

	if req.Cwd == "" {
		req.Cwd = cwd()
	}

	env.Cwd = req.Cwd
	env.ToolResults = toolResults(req.Transcript)

	if slices.Contains([]string{"Write", "Edit", "NotebookEdit"}, req.ToolName) {
		file := cmp.Or(req.ToolInput.FilePath, req.ToolInput.NotebookPath)

		return answer(out, ForSession(env.Roles, judgeWrite(name, file, env), name))
	}

	if req.ToolName != toolBash || req.ToolInput.Command == "" {
		return nil
	}

	d := ForSession(env.Roles, judgeCall(req.ToolInput.Command, name, env), name)

	kind, target := classify(req.ToolInput.Command, &env)

	err := rec.Record(ctx, Call{
		At: time.Now().Unix(), Session: name, Command: req.ToolInput.Command, Verdict: d.Verdict, Reason: d.Reason,
		TookMS: tookSince(env.Start), Env: SnapshotOf(&env), ToolUseID: req.ToolUseID, Kind: kind, Target: target,
	})
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "patrol: audit:", err)
	}

	if d.Verdict == "" || (err != nil && d.Verdict != Deny) {
		return nil
	}

	if d.Command != "" {
		return writeAnswer(out, laneAnswer(d, input))
	}

	return answer(out, d)
}

// tookSince is the milliseconds from start, none for a zero start.
func tookSince(start time.Time) sql.NullInt64 {
	if start.IsZero() {
		return sql.NullInt64{}
	}

	return sql.NullInt64{Int64: time.Since(start).Milliseconds(), Valid: true}
}

func answer(out io.Writer, d Decision) error {
	if d.Verdict == "" {
		return nil
	}

	return writeAnswer(out, HookAnswer(d))
}

func writeAnswer(out io.Writer, a map[string]any) error {
	if err := json.NewEncoder(out).Encode(a); err != nil {
		return fmt.Errorf("write answer: %w", err)
	}

	return nil
}
