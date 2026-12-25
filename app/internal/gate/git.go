package gate

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"patrol/internal/paths"
)

// judgeGitIn judges git in every dir it may run in, those of an env -C before it included.
func judgeGitIn(prefix, words []word, env *Env, cands []string, envSet, strict bool) Decision {
	dirs := cands

	for e := 0; e < len(prefix); e++ {
		if filepath.Base(prefix[e].Text) != "env" {
			continue
		}

		o := envOpts(prefix[e+1:])
		if o.expands {
			return Decision{Verdict: Deny, Reason: envDirMsg}
		}

		for _, d := range o.dirs {
			var ok bool
			if dirs, ok = joinDirs(dirs, d.Text); !ok {
				return Decision{Verdict: Deny, Reason: cdMsg}
			}
		}

		e += o.cmd
	}

	out, allowed := Decision{}, true

	for _, d := range dirs {
		v := judgeGit(words, env, d, envSet, strict)
		if v.Verdict == Deny {
			return v
		}

		allowed = allowed && v.Verdict == Allow
		out = v
	}

	if !allowed {
		return Decision{}
	}

	return out
}

// filters are the text tools a pipe may feed a policy-allowed command into; a path argument puts the stage back
// to Claude Code's rules, since a call that leaves the sandbox could read any file through them.
func filters() map[string]bool {
	return map[string]bool{
		"grep": true, "egrep": true, "fgrep": true, "rg": true, "head": true, "tail": true, "sort": true, "uniq": true,
		"cut": true, "wc": true, "tr": true, "jq": true, "column": true, "nl": true, "cat": true, "tac": true, "rev": true,
		"fold": true, "ag": true,
	}
}

// filterBad are the options that make a filter write a file or run a program.
func filterBad() map[string][]string {
	return map[string][]string{
		"ag":   {"--pager"},
		"rg":   {"--pre", "--pre-glob", "--search-zip", "--hostname-bin"},
		"sort": {"-o", "--output", "--compress-program", "-T", "--temporary-directory", "--files0-from"},
		"jq":   {"-f", "--from-file", "--slurpfile", "--rawfile", "--argfile"},
	}
}

// filterBadLetters are the short options that, bundled in a single-dash word, make a filter write or run a program.
func filterBadLetters() map[string]string {
	return map[string]string{"rg": "z", "sort": "oT", "jq": "f"}
}

func filterOK(sc command) bool { //nolint:gocyclo // one walk over filter options
	name := sc.Words[0].Text
	if !filters()[name] || sc.Assigns {
		return false
	}

	program := name == "jq" // its first non-option argument is the program, never a file
	files, operands := 0, false

	for _, w := range sc.Words[1:] {
		opt, _, _ := strings.Cut(w.Text, "=")

		switch {
		case w.Expands:
			return false
		case w.Text == "-":
			files++
		case w.Text == "--" && !operands:
			operands = true
		case strings.HasPrefix(w.Text, "-") && !strings.HasPrefix(w.Text, "--") && strings.ContainsAny(w.Text, filterBadLetters()[name]):
			return false
		case slices.ContainsFunc(filterBad()[name], func(b string) bool { // also after `--`: over-refusing only prompts
			return opt == b || (len(b) == 2 && strings.HasPrefix(opt, b)) ||
				((name == "sort" || name == "ag") && len(opt) > 2 && strings.HasPrefix(opt, "--") && strings.HasPrefix(b, opt))
		}):
			return false
		case !operands && strings.HasPrefix(w.Text, "-"):
			if strings.Contains(w.Text, "/") && len(w.Text) > 3 { // -d/ and -t/ are delimiters, -f/etc/x is a file
				return false
			}
		case program:
			program = false
		case strings.ContainsAny(w.Text, "/~") || strings.HasPrefix(w.Text, "."):
			return false
		default:
			files++
		}
	}

	return name != "uniq" || files <= 1 // uniq's second file is its output
}

func gitReadBadOpts() []string {
	return []string{"--output", "--ext-diff", "--textconv", "--open-files-in-pager", "--upload-pack", "--exec", "--filters()", "-O"}
}

// gitReadBase is checked for every gitRead subcommand before its own check.
func gitReadBase() func([]string) bool {
	return noArgsAbbrev([]string{"--filter"}, gitReadBadOpts()...)
}

// gitReadBaseText is gitReadBase for the subcommands where --text is a real option, not a prefix of --textconv.
func gitReadBaseText() func([]string) bool {
	return noArgsAbbrev([]string{"--text", "--filter"}, gitReadBadOpts()...)
}

func gitTextOpt() []string {
	return []string{"diff", "log", "show", "diff-tree", "diff-files", "diff-index", "whatchanged", "grep", "blame", "range-diff"}
}

// gitRead are the subcommands that read; a value checks the arguments of the ones that write with some of them.
func gitRead() map[string]func(args []string) bool {
	return map[string]func(args []string) bool{
		"diff": noArgsAbbrev(nil, "--no-index"), "log": always, "status": always,
		"show": always, "blame": always, "range-diff": always, "rev-parse": always,
		"ls-files": always, "ls-remote": noArgs("-u"), "ls-tree": always, "rev-list": always,
		"cat-file": always, "describe": always, "name-rev": always, "shortlog": always,
		"diff-tree": always, "diff-files": always,
		"diff-index": always, "merge-base": always, "check-ref-format": always, "count-objects": always, "var": always,
		"for-each-ref": always, "show-ref": always, "cherry": always, "show-branch": always, "check-ignore": always,
		"check-attr": always, "whatchanged": always,
		"grep":         func(a []string) bool { return !slices.ContainsFunc(a, bundledO) },
		"symbolic-ref": func(a []string) bool { return !hasAny(a, "-d", "--delete") && len(positional(a)) <= 1 },
		"branch": listOnly(
			"--show-current", "--list", "-l", "-a", "-r", "-v", "-vv", "--all", "--remotes", "--contains", "--no-contains",
			"--merged", "--no-merged", "--points-at", "--format", "--sort", "--column", "--no-column", "--abbrev", "--no-abbrev",
			"--color", "--no-color", "--verbose",
		),
		"tag": listOnly(
			"-l", "--list", "-n", "--contains", "--no-contains", "--points-at", "--merged", "--no-merged", "--sort", "--format",
			"--column", "--no-column", "--color", "--no-color",
		),
		"worktree": firstIn("list"),
		"remote": func(a []string) bool {
			p := positional(a)

			return len(p) == 0 || p[0] == "get-url" || p[0] == "show"
		},
		"stash": firstIn("list", "show"),
		"reflog": func(a []string) bool {
			p := positional(a)

			return len(p) == 0 || p[0] == "show"
		},
		"submodule": firstIn("status"),
		"config":    configRead,
	}
}

// configRead reports a read action preceded only by known scope and output options.
func configRead(args []string) bool {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; a {
		case "--get", "--get-all", "--get-regexp", "-l", "--list":
			return true
		case "-f", "--file", "--blob", "--type":
			i++
		case "--global", "--system", "--local", "--worktree", "--show-origin", "--show-scope", "--includes", "--no-includes",
			"-z", "--null", "--name-only", "--bool", "--int", "--bool-or-int", "--path", "--expiry-date":
		default:
			if !strings.HasPrefix(a, "--file=") && !strings.HasPrefix(a, "--blob=") && !strings.HasPrefix(a, "--type=") {
				return false
			}
		}
	}

	return false
}

// ownTree is the worker worktree that holds the session's cwd, else the cwd; worker tells them apart.
func ownTree(env *Env) (tree string, worker bool) {
	rel, err := filepath.Rel(realPath(env.Repos), realPath(env.Cwd))
	if err != nil || env.Repos == "" || strings.HasPrefix(rel, "..") {
		return env.Cwd, false
	}

	left := strings.Split(rel, string(filepath.Separator))

	for k := 0; k+3 <= len(left); k++ {
		if left[k] == ".claude" && left[k+1] == "worktrees" {
			return filepath.Join(realPath(env.Repos), filepath.Join(left[:k+3]...)), true
		}
	}

	return env.Cwd, false
}

func fixupRewrites(args []string, i int, val string, hasEq bool) bool {
	if !hasEq && i+1 < len(args) {
		val = args[i+1]
	}

	return strings.HasPrefix(val, "amend:") || strings.HasPrefix(val, "reword:")
}

// amends reports commit arguments that rewrite the last commit.
func amends(args []string) bool {
	for i, a := range args {
		name, val, hasEq := strings.Cut(a, "=")

		switch {
		case !strings.HasPrefix(name, "--"):
		case len(name) >= 4 && strings.HasPrefix("--amend", name): //nolint:gocritic // name abbreviates the option
			return true
		case len(name) >= 5 && strings.HasPrefix("--fixup", name): //nolint:gocritic // name abbreviates the option
			if fixupRewrites(args, i, val, hasEq) {
				return true
			}
		}
	}

	return false
}

// gitWrite names where a writing subcommand goes instead.
func gitWrite() map[string]string {
	return map[string]string{
		"push":  "a branch is pushed by patrol's ship step (the page's Ship), never by a session",
		"fetch": "`scripts/patrol repos-sync REPO` fetches",
		"pull":  "`scripts/patrol repos-sync REPO` fetches and fast-forwards",
		"clone": "every repo is already under the repos dir",
	}
}

func gitHistory() []string {
	return []string{
		"rebase", "reset", "checkout", "switch", "merge", "cherry-pick", "revert", "am", "apply", "restore", "commit", wordAdd,
		"rm", "mv", "clean", "update-ref", "gc", "prune", "filter-branch", "replace", "notes", "init", "bisect",
		"format-patch", "send-email", "fast-import", "update-index", "read-tree", "write-tree", "commit-tree", "pack-refs",
		"repack", "maintenance", "sparse-checkout", "mergetool", "difftool",
	}
}

const gitHistoryMsg = "sessions read git; history is written by patrol (`scripts/patrol worktree|task purge`, the ship step) " +
	"and by workers in their own worktree"

//nolint:gocyclo,gocognit,funlen // one walk over options and git verbs
func judgeGit(words []word, env *Env, dir string, envSet, strict bool) Decision {
	if envSet {
		return Decision{Verdict: Deny, Reason: gitEnvMsg}
	}

	i, unknown := 0, false
	for ; i < len(words) && strings.HasPrefix(words[i].Text, "-"); i++ {
		w := words[i]

		switch {
		case w.Text == "-C":
			if i+1 >= len(words) {
				return Decision{}
			}

			i++
			dir = gitChdir(dir, words[i])
		case w.Text == "-c" || strings.HasPrefix(w.Text, "--git-dir") || strings.HasPrefix(w.Text, "--work-tree") ||
			strings.HasPrefix(w.Text, "--exec-path") || strings.HasPrefix(w.Text, "--namespace") ||
			strings.HasPrefix(w.Text, "--config-env") || w.Text == "--super-prefix":
			return Decision{Verdict: Deny, Reason: "patrol policy: git " + w.Text + " is not allowed: it changes which repo or config git runs " +
				"with" + guide}
		case w.Text == "--no-pager" || w.Text == "-P" || w.Text == "--no-optional-locks" || w.Text == "--literal-pathspecs":
		case w.Text == "--version" || w.Text == "--help" || w.Text == "-h":
			return Decision{}
		case !strict:
			unknown = true
		default:
			return Decision{Verdict: Deny, Reason: "patrol policy: git " + w.Text + " before the subcommand is not allowed; run git with -C and " +
				"the subcommand only" + guide}
		}
	}

	if i >= len(words) || words[i].Expands {
		return Decision{}
	}

	sub := words[i].Text
	args := make([]string, 0, len(words)-i-1)
	expands := false

	for _, w := range words[i+1:] {
		args = append(args, w.Text)
		expands = expands || w.Expands
	}

	if sub == "commit" && amends(args) {
		return Decision{Verdict: Deny, Reason: "patrol policy: git commit --amend is not allowed: make a new commit; patrol squashes the " +
			"branch at ship" + guide}
	}

	if env.NoHistory && slices.Contains(gitHistory(), sub) {
		return Decision{Verdict: Deny, Reason: "patrol policy: git " + sub + " is not allowed in this step: it writes no history" + guide}
	}

	if why, ok := gitWrite()[sub]; ok {
		return Decision{Verdict: Deny, Reason: "patrol policy: git " + sub + " is not allowed: " + why + guide}
	}

	if dir == "" {
		return Decision{}
	}

	inside := within(dir, env.Root) || within(dir, env.Repos)

	if d, ok := workCommit(sub, env, dir, expands || unknown); ok {
		return d
	}

	if slices.Contains(gitHistory(), sub) && within(dir, filepath.Join(env.Root, paths.LocalDir)) {
		return Decision{Verdict: Deny, Reason: "patrol policy: git … " + sub + " is not allowed in local/: use `scripts/patrol local " +
			"init|commit`" + guide}
	}

	if slices.Contains(gitHistory(), sub) {
		if env.Lane != "" && within(dir, env.Lane) {
			switch sub {
			case "restore":
				return Decision{Verdict: Deny, Reason: "patrol policy: git … restore is not allowed: " + laneDropMsg() + guide}
			case "rm":
				return Decision{Verdict: Deny, Reason: "patrol policy: git … rm is not allowed: " + laneRmMsg() + guide}
			case "mv":
				return Decision{Verdict: Deny, Reason: "patrol policy: git … mv is not allowed: " + laneMoveMsg() + guide}
			}
		}

		if env.Worktree != "" && (sub == "commit" || sub == wordAdd) && !expands && !unknown && within(dir, env.Worktree) &&
			workerCommitArgs(sub, args, env, dir) {
			return Decision{Verdict: Allow, Reason: "patrol policy: a worker's commit in its own worktree"}
		}

		own, worker := ownTree(env)
		if !inside || realPath(dir) == realPath(env.Cwd) || (worker && within(dir, own)) {
			return Decision{} // a worker's own worktree, the repo root or a foreign dir: Claude Code's rules decide
		}

		return Decision{Verdict: Deny, Reason: "patrol policy: git … " + sub + " is not allowed: " + gitHistoryMsg + guide}
	}

	if sub == "diff" && (slices.Contains(args, "--no-index") || diffOutside(args)) {
		if !unknown && noIndexInScope(args, env, dir) {
			if expands {
				return Decision{}
			}

			return Decision{Verdict: Allow, Reason: "patrol policy: read-only git"}
		}

		return Decision{Verdict: Deny, Reason: "patrol policy: git diff --no-index is allowed only between two files " +
			"inside the patrol repo or the repos; compare files with diff -u A B" + guide}
	}

	d := judgeGitRead(sub, args, expands, inside && !unknown)
	if _, read := gitRead()[sub]; read && d.Verdict != Deny && realPath(env.Cwd) == realPath(env.Root) {
		if denied := textDenied(sub, words, env); denied.Verdict == Deny {
			return denied
		}
	}

	return d
}

// textDenied names the `git -C * VERB` deny rule a read matches by its argument text, which Claude Code refuses unexplained.
func textDenied(sub string, words []word, env *Env) Decision {
	const prefix = "Bash(git -C * "

	texts := make([]string, 0, len(words)+1)
	texts = append(texts, "git")

	for _, w := range words {
		texts = append(texts, w.Text)
	}

	call := strings.Join(texts, " ")

	for _, rule := range env.BashDenies {
		rest, ok := strings.CutPrefix(rule, prefix)
		if !ok {
			continue
		}

		fields := strings.Fields(strings.TrimSuffix(rest, ")"))
		if len(fields) == 0 || fields[0] == sub || len(fields[0]) < 2 {
			continue
		}

		pattern, optional := strings.CutSuffix(strings.TrimSuffix(strings.TrimPrefix(rule, "Bash("), ")"), " *")

		expr := "(?s)^" + strings.ReplaceAll(regexp.QuoteMeta(pattern), `\*`, ".*")
		if optional {
			expr += "( .*)?"
		}

		if !regexp.MustCompile(expr + "$").MatchString(call) {
			continue
		}

		verb := fields[0]

		return Decision{Verdict: Deny, Reason: "patrol policy: Claude Code's deny rule `" + rule + "` in .claude/settings.json refuses " +
			"this git " + sub + ": it also matches words inside arguments. Search with a regex, without -F, with one letter of `" +
			verb + "` in brackets, e.g. `" + verb[:1] + "[" + verb[1:2] + "]" + verb[2:] + "`" + guide}
	}

	return Decision{}
}

// laneDropMsg is the refusal of git restore in a lane, where the sandbox denies git its index lock.
func laneDropMsg() string {
	return "in an issue's code step `scripts/patrol worktree restore FILE…` returns files to HEAD (a file not in HEAD is only " +
		"unstaged) and `scripts/patrol worktree restore --main FILE…` returns a protected file to main's, each run alone and " +
		"plain; any other revert, and every revert in a worktree chat, rewrites the file with Write; a protected file changes " +
		"otherwise only through `scripts/patrol propose`"
}

// workCommit judges git add|commit in a lane or a card; ok is false for any other call.
func workCommit(sub string, env *Env, dir string, unsure bool) (Decision, bool) {
	if sub != "commit" && sub != wordAdd {
		return Decision{}, false
	}

	switch {
	case env.Lane != "" && within(dir, env.Lane):
		return Decision{Verdict: Deny, Reason: "patrol policy: git … " + sub + " is not allowed: " + laneCommitMsg() + guide}, true
	case !within(dir, filepath.Join(env.Root, paths.WorkDir)):
		return Decision{}, false
	case unsure:
		return Decision{}, true
	}

	return Decision{Verdict: Allow, Reason: "patrol policy: card " + sub}, true
}

// laneCommitMsg is the refusal of git add|commit in a lane, which patrol stages and commits itself.
func laneCommitMsg() string {
	return "patrol stages and commits your worktree itself at land; leave the edits in the worktree and answer done"
}

// laneRmMsg is the refusal of git rm in a lane, where the sandbox denies git its index lock.
func laneRmMsg() string {
	return "delete files of your worktree with `scripts/patrol worktree rm FILE…`, run alone and plain; a protected file is " +
		"deleted only with `scripts/patrol propose PATH --delete -m WHY`"
}

// laneMoveMsg is the refusal of git mv in a lane.
func laneMoveMsg() string {
	return "rename a file of your worktree with `scripts/patrol worktree mv FROM TO`, run alone and plain; a protected file " +
		"moves with `scripts/patrol propose NEW -f DRAFT -m WHY` and `scripts/patrol propose OLD --delete -m WHY`"
}

func workerCommitArgs(sub string, args []string, env *Env, dir string) bool {
	return (sub == wordAdd || slices.ContainsFunc(args, isMessage)) && workerArgsOK(sub, args, env, dir)
}

func workerArgsOK(sub string, args []string, env *Env, dir string) bool {
	rest := false

	for i := 0; i < len(args); i++ {
		a := args[i]

		switch {
		case rest || !strings.HasPrefix(a, "-"):
			if !workerFile(a, env, dir) {
				return false
			}
		case a == "--":
			rest = true
		case a == "-m" && sub == "commit" && i+1 < len(args):
			i++
		case !quietOrMessage(sub, a):
			return false
		}
	}

	return true
}

func isMessage(a string) bool { return a == "-m" || strings.HasPrefix(a, "--message=") }

func quietOrMessage(sub, a string) bool {
	return a == "-q" || a == "--quiet" || sub == "commit" && strings.HasPrefix(a, "--message=")
}

func workerFile(a string, env *Env, dir string) bool {
	full := a
	if !filepath.IsAbs(a) {
		full = filepath.Join(dir, a)
	}

	if a == "" || strings.HasPrefix(a, ":") || strings.ContainsAny(a, "*?[\\") || !within(full, env.Worktree) || protected(a, dir, env, true) {
		return false
	}

	fi, err := os.Stat(full)

	return err == nil && !fi.IsDir()
}

// gitChdir applies a -C operand to dir; "" when it is not known until the shell runs.
func gitChdir(dir string, w word) string {
	switch {
	case w.Expands:
		return ""
	case filepath.IsAbs(w.Text):
		return w.Text
	case dir != "":
		return filepath.Join(dir, w.Text) // git resolves each -C against the previous one
	}

	return dir
}

// judgeGitRead judges a subcommand by its read form; settled says the call is inside the repos with no unknown option.
func judgeGitRead(sub string, args []string, expands, settled bool) Decision {
	check, ok := gitRead()[sub]
	if !ok {
		return Decision{}
	}

	base := gitReadBase()
	if slices.Contains(gitTextOpt(), sub) {
		base = gitReadBaseText()
	}

	if !base(args) || !check(args) {
		if expands {
			return Decision{Verdict: Deny, Reason: "patrol policy: git " + sub + " with a $(…) or $VAR argument cannot be judged; run the inner " +
				"command first and pass its output as a literal" + guide}
		}

		form := ""
		if sub == "config" {
			form = ": git config [--global|--show-origin|…] --get KEY, --get-regexp RE or --list"
		}

		return Decision{Verdict: Deny, Reason: "patrol policy: git " + sub + " with these arguments writes or runs a program; only its read " +
			"form is allowed" + form + guide}
	}

	if expands || !settled {
		return Decision{}
	}

	return Decision{Verdict: Allow, Reason: "patrol policy: read-only git"}
}

// diffOperands returns the words from the first non-option word or --, to the end, without --.
func diffOperands(args []string) []string {
	var ops []string

	rest := false

	for _, a := range args {
		switch {
		case a == "--":
			rest = true
		case rest || !strings.HasPrefix(a, "-"):
			rest = true

			ops = append(ops, a)
		}
	}

	return ops
}

// diffOutside reports whether git diff has two operands and one lies outside the repo, where it falls back to no-index.
func diffOutside(args []string) bool {
	ops := diffOperands(args)

	return len(ops) == 2 && (outsidePath(ops[0]) || outsidePath(ops[1]))
}

func outsidePath(p string) bool {
	c := filepath.Clean(p)

	return filepath.IsAbs(c) || c == ".." || strings.HasPrefix(c, "../") || strings.HasPrefix(p, "~")
}

// noIndexInScope reports whether a git diff --no-index compares exactly two paths inside the planner or the repos and runs no program.
func noIndexInScope(args []string, env *Env, dir string) bool {
	if !gitReadBaseText()(args) {
		return false
	}

	operands := diffOperands(args)

	if len(operands) != diffNoIndexOperands {
		return false
	}

	for _, p := range operands {
		if strings.ContainsAny(p, "$`~*?[") || !dotsLeading(p) {
			return false
		}

		if !filepath.IsAbs(p) {
			p = filepath.Join(realPath(dir), p)
		}

		if !within(p, env.Root) && !within(p, env.Repos) {
			return false
		}
	}

	return true
}

// dotsLeading reports whether p has no ".." component, or, when relative, only a leading run of them.
func dotsLeading(p string) bool {
	lead := !filepath.IsAbs(p)

	for c := range strings.SplitSeq(p, "/") {
		switch {
		case c != "..":
			lead = false
		case !lead:
			return false
		}
	}

	return true
}
