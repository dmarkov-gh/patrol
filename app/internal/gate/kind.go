package gate

import (
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/proc"
)

// The kinds of a Call.
const (
	KindKubernetes = "kubernetes"
	KindDatabase   = "database"
	KindLogs       = "logs"
	KindForge      = "forge"
	KindGit        = "git"
	KindPatrol     = "patrol"
	KindOther      = "other"
)

// Kinds are every kind classify gives.
func Kinds() []string {
	return []string{KindKubernetes, KindDatabase, KindLogs, KindForge, KindGit, KindPatrol, KindOther}
}

const (
	toolKubectl = "kubectl"
	toolPsql    = "psql"
	toolGlab    = "glab"
	wordAPI     = "api"
	optGitNS    = "--namespace"
	toolRedis   = "redis-cli"
)

// The positionals of `devkube VERB [W] TARGET`, counted from devkube; query takes no W.
const (
	devkubeQueryTarget = 2
	devkubeTarget      = 3
)

// reach is one command's kind; away: it leaves this machine, so it names its chain.
type reach struct {
	kind, target string
	away         bool
}

// classify is the kind and target of a Bash call: its first command leaving this machine, else its first git or
// patrol one, else other.
func classify(cmd string, env *Env) (kind, target string) {
	found := reaches(cmd, env, env.Cwd, 0)

	if i := slices.IndexFunc(found, func(r reach) bool { return r.away }); i >= 0 {
		return found[i].kind, found[i].target
	}

	if len(found) > 0 {
		return found[0].kind, found[0].target
	}

	return KindOther, ""
}

// reaches are the classified commands of a script run in dir, "" for an unknown dir.
func reaches(script string, env *Env, dir string, depth int) []reach {
	if depth > maxApplyDepth {
		return nil
	}

	c := split(script)

	var out []reach

	for _, sc := range withVars(c.Cmds) {
		ws := sc.Words
		for len(ws) > 0 && keywords()[ws[0].Text] {
			ws = ws[1:]
		}

		if len(ws) == 0 {
			continue
		}

		if dirChange(command{Words: ws}) {
			dir = movedDir(ws, env, dir)

			continue
		}

		out = append(out, wordReaches(ws, env, dir, depth)...)
	}

	for _, sub := range c.Subs {
		out = append(out, reaches(sub, env, dir, depth+1)...)
	}

	return out
}

// movedDir is the dir after a cd, pushd or popd, "" unless it is a cd to a literal dir.
func movedDir(ws []word, env *Env, dir string) string {
	if ws[0].Text != wordCd || len(ws) != 2 || strings.HasPrefix(ws[1].Text, "-") || ws[1].Expands && !homeDir(ws[1]) {
		return ""
	}

	if dir == "" && !filepath.IsAbs(ws[1].Text) && !homeDir(ws[1]) {
		return ""
	}

	from := *env
	from.Cwd = dir

	to, _ := cdDir(command{Words: ws}, &from)

	return to
}

// wordReaches classifies one command behind its wrappers and inside the script it runs.
func wordReaches(ws []word, env *Env, dir string, depth int) []reach {
	if s, ok := innerScript(ws); ok {
		return reaches(s.Text, env, dir, depth+1)
	}

	texts := make([]string, len(ws))
	for i, w := range ws {
		texts[i] = literalStart(w)
	}

	bodies, line, _ := unwrap(texts, true)
	if line != "" {
		return reaches(line, env, dir, depth+1)
	}

	var out []reach

	for _, body := range bodies {
		if s, ok := innerScript(asWords(body)); ok {
			out = append(out, reaches(s.Text, env, dir, depth+1)...)
		} else if r, ok := toolReach(body, env, dir); ok {
			out = append(out, r)
		}
	}

	return out
}

// literalStart is w's text, its part from the first expanding character on replaced by unknownArg.
func literalStart(w word) string {
	if !w.Expands {
		return w.Text
	}

	marks := "$`"
	if w.Glob {
		marks = "*?["
	}

	if i := strings.IndexAny(w.Text, marks); i >= 0 && !strings.HasPrefix(w.Text, "~") {
		return w.Text[:i] + unknownArg
	}

	return unknownArg
}

// toolReach classifies an unwrapped command; false for a tool of no kind.
func toolReach(words []string, env *Env, dir string) (reach, bool) {
	tool, args := words[0], words[1:]

	if r, ok := gatewayReach(tool, env); ok {
		return r, true
	}

	switch base := path.Base(tool); {
	case base == toolKubectl:
		return kubectlReach(args), true
	case base == toolPsql || base == "pg_dump" || base == toolRedis:
		return reach{kind: KindDatabase, away: true}, true
	case base == toolGlab || base == "gh":
		return reach{kind: KindForge, target: forgeTarget(base, args, env, dir), away: true}, true
	case base == toolGit:
		return reach{kind: KindGit, target: repoOf(gitDir(args, dir), env)}, true
	case isPatrolName(base):
		return patrolReach(args), true
	}

	return reach{}, false
}

// gatewayReach classifies a configured gateway.
func gatewayReach(tool string, env *Env) (reach, bool) {
	name := strings.TrimPrefix(tool, "./")
	if rel, ok := strings.CutPrefix(name, env.Root+"/"); ok {
		name = rel
	}

	if slices.Contains(env.Gateways, name) {
		return reach{kind: KindOther, target: name, away: true}, true
	}

	return reach{}, false
}

// literalAt is args[i], "" when there is none or the shell expands it.
func literalAt(args []string, i int) string {
	if i >= len(args) || strings.Contains(args[i], unknownArg) {
		return ""
	}

	return args[i]
}

// positionals are args without flags and the values of those valueFlag names.
func positionals(args []string, valueFlag func(string) bool) []string {
	var out []string

	for i := 0; i < len(args) && args[i] != optEnd; i++ {
		switch a := args[i]; {
		case !strings.HasPrefix(a, "-"):
			out = append(out, a)
		case valueFlag(a):
			i++
		}
	}

	return out
}

// flagValue is the literal value of the last of the flags in args; a short flag may hold it in its own word.
func flagValue(args []string, flags ...string) (value string, ok bool) {
	for i := 0; i < len(args) && args[i] != optEnd; i++ {
		for _, f := range flags {
			v, inline := strings.CutPrefix(args[i], f+"=")
			if !inline && len(f) == 2 {
				v, inline = strings.CutPrefix(args[i], f)
				inline = inline && v != ""
			}

			switch {
			case inline:
				value, ok = literalAt([]string{v}, 0), true
			case args[i] == f:
				value, ok = literalAt(args, i+1), true
			}
		}
	}

	return value, ok
}

func kubectlReach(args []string) reach {
	context, _ := flagValue(args, "--context")
	kind := KindKubernetes

	if verbs := positionals(args, func(f string) bool { return kubeValueFlags()[f] }); len(verbs) > 0 && verbs[0] == KindLogs {
		kind = KindLogs
	}

	return reach{kind: kind, target: context, away: true}
}

// patrolReach is patrol, except db and the devkube verbs that read logs or a database.
func patrolReach(args []string) reach {
	ops := positionals(args, func(f string) bool { return slices.Contains(devkubeValueFlags(), f) })
	// `db list` and `db cancel` ask patrol itself.
	if len(ops) > 1 && ops[0] == "db" && !slices.Contains(strings.Fields("list cancel"), ops[1]) {
		return reach{kind: KindDatabase, target: literalAt(ops, 1), away: true}
	}

	if len(ops) > 1 && ops[0] == "devkube" {
		switch ops[1] {
		case KindLogs:
			return reach{kind: KindLogs, target: literalAt(ops, devkubeTarget), away: true}
		case "sql", "redis":
			return reach{kind: KindDatabase, target: literalAt(ops, devkubeTarget), away: true}
		case "query":
			return reach{kind: KindDatabase, target: literalAt(ops, devkubeQueryTarget), away: true}
		}
	}

	return reach{kind: KindPatrol}
}

// forgeTarget is the named repo, the project of a `glab api projects/…` path, else the repo of dir.
func forgeTarget(tool string, args []string, env *Env, dir string) string {
	if repo, ok := flagValue(args, "-R", "--repo"); ok {
		return repo
	}

	if tool == toolGlab && len(args) > 0 && args[0] == wordAPI {
		for _, a := range args[1:] {
			rest, ok := strings.CutPrefix(strings.TrimPrefix(a, "/"), "projects/")
			if !ok {
				continue
			}

			project, _, _ := strings.Cut(rest, "/")
			project, _, _ = strings.Cut(project, "?")

			decoded, err := url.PathUnescape(project)
			if err != nil {
				return ""
			}

			// `:id` and `:fullpath` are glab's placeholders for the repo of its dir
			switch {
			case decoded == ":id" || decoded == ":fullpath":
				return repoOf(dir, env)
			case strings.HasPrefix(decoded, ":"):
				return ""
			}

			return literalAt([]string{decoded}, 0)
		}
	}

	return repoOf(dir, env)
}

// gitDir is dir with git's -C options applied, "" when unknown.
func gitDir(args []string, dir string) string {
	for i := 0; i < len(args) && strings.HasPrefix(args[i], "-"); i++ {
		switch args[i] {
		case optChdir:
			i++
			if i < len(args) {
				dir = gitChdir(dir, word{Text: args[i], Expands: strings.Contains(args[i], unknownArg)})
			}
		case optShort, "--git-dir", "--work-tree", optGitNS:
			i++
		}
	}

	return dir
}

// repoOf is the path of dir's checkout under the repos dir, or `patrol[/…]` under the root; a worktree counts as
// its main checkout, anything else as "".
func repoOf(dir string, env *Env) string {
	if !filepath.IsAbs(dir) {
		return ""
	}

	top := realPath(dir)

	for {
		if _, err := os.Lstat(filepath.Join(top, ".git")); err == nil {
			break
		}

		if up := filepath.Dir(top); up != top {
			top = up

			continue
		}

		return ""
	}

	if common, ok := proc.CommonDir(top); ok && filepath.Base(common) == ".git" {
		top = realPath(filepath.Dir(common))
	}

	if rel, err := filepath.Rel(realPath(env.Repos), top); err == nil && env.Repos != "" && rel != "." && filepath.IsLocal(rel) {
		return filepath.ToSlash(rel)
	}

	if rel, err := filepath.Rel(realPath(env.Root), top); err == nil && filepath.IsLocal(rel) {
		return path.Join("patrol", filepath.ToSlash(rel))
	}

	return ""
}
