package proc

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

type gitAnswer struct {
	out string
	err error
}

// mergeBaseKey names a `merge-base [--is-ancestor] A B` or `rev-list --count A..B` call by its repo and the commits A
// and B are now; false for any other call, or a ref this package does not read the way git would.
func mergeBaseKey(dir string, env, args []string) (string, bool) {
	mode, revs, ok := mergeBaseArgs(args)
	if !ok {
		mode, revs, ok = countArgs(args)
	}

	if len(env) > 0 || !ok {
		return "", false
	}

	gitDir, common, ok := gitDirs(dir)
	if !ok {
		return "", false
	}

	parts := []string{common, mode}

	for _, rev := range revs {
		sha, found := resolveRef(gitDir, common, rev)
		if !found {
			return "", false
		}

		parts = append(parts, sha)
	}

	return strings.Join(parts, "\x00"), true
}

// mergeBaseArgs reads `merge-base [--is-ancestor] A B`; false for any other call.
func mergeBaseArgs(args []string) (mode string, revs []string, ok bool) {
	if len(args) < 3 || args[0] != "merge-base" {
		return "", nil, false
	}

	mode, revs = baseMode, args[1:]
	if args[1] == "--is-ancestor" {
		mode, revs = ancestorMode, args[2:]
	}

	if len(revs) != 2 || strings.HasPrefix(revs[0], "-") || strings.HasPrefix(revs[1], "-") {
		return "", nil, false
	}

	return mode, revs, true
}

const (
	countMode  = "count"
	revListCmd = "rev-list"
)

// countArgs reads `rev-list --count A..B`; false for any other call.
func countArgs(args []string) (mode string, revs []string, ok bool) {
	if len(args) != 3 || args[0] != revListCmd || args[1] != "--count" || strings.HasPrefix(args[2], "-") {
		return "", nil, false
	}

	a, b, found := strings.Cut(args[2], "..")
	if !found || a == "" || b == "" || strings.HasPrefix(b, ".") {
		return "", nil, false
	}

	return countMode, []string{a, b}, true
}

// mergeBaseFromFiles answers `merge-base [--is-ancestor] A B` without git from equal commits or the cached base of the
// same two; a sha or tag literal may be a tag object, so a negative or equal answer needs A or B to be HEAD or a branch.
func mergeBaseFromFiles(ctx context.Context, mergeBases *sync.Map, dir string, env, args []string) (out string, answered bool, err error) {
	mode, revs, ok := mergeBaseArgs(args)
	if !ok || len(env) > 0 {
		return "", false, nil
	}

	gitDir, common, ok := refFiles(dir)
	if !ok {
		return "", false, nil
	}

	a, aok := resolveRef(gitDir, common, revs[0])
	b, bok := resolveRef(gitDir, common, revs[1])

	if !aok || !bok {
		return "", false, nil
	}

	commitA := branchRev(revs[0])

	switch {
	case a == b && (commitA || branchRev(revs[1])) && mode == ancestorMode:
		return "", true, nil
	case a == b && (commitA || branchRev(revs[1])):
		return a, true, nil
	case mode != ancestorMode:
		return "", false, nil
	}

	v, _ := mergeBases.Load(strings.Join([]string{common, baseMode, a, b}, "\x00"))

	answer, hit := v.(gitAnswer)

	switch {
	case !hit:
		return "", false, nil
	case answer.err == nil && answer.out == a:
		return "", true, nil
	case commitA && (answer.err == nil || ExitCode(answer.err) == 1):
		return "", true, exitOne(ctx, dir, args)
	}

	return "", false, nil
}

const (
	baseMode     = "base"
	ancestorMode = "ancestor"
)

// branchRev is true for HEAD, a full branch ref or a short name resolveRef reads as a branch: each names a commit.
func branchRev(rev string) bool {
	return rev == headRef || strings.HasPrefix(rev, "refs/heads/") || (!isSHA(rev) && !strings.HasPrefix(rev, "refs/"))
}

// cachedMergeBase answers a merge-base or count call from mergeBases, or runs it and keeps an answer git gives for good:
// success, or a merge-base's exit 1, on refs that did not move while it ran.
func cachedMergeBase(mergeBases *sync.Map, dir string, env, args []string, run func() (string, error)) (string, error) {
	key, ok := mergeBaseKey(dir, env, args)
	if !ok {
		return run()
	}

	if v, hit := mergeBases.Load(key); hit {
		if a, isAnswer := v.(gitAnswer); isAnswer {
			return a.out, a.err
		}
	}

	out, err := run()

	final := err == nil || (args[0] != revListCmd && ExitCode(err) == 1)

	if after, same := mergeBaseKey(dir, env, args); same && after == key && final {
		mergeBases.Store(key, gitAnswer{out: out, err: err})
	}

	return out, err
}

// CommonDir is the git common dir of the checkout or worktree at dir; false as gitDirs.
func CommonDir(dir string) (string, bool) {
	_, common, ok := gitDirs(dir)

	return common, ok
}

// gitDirs is dir's gitdir and common dir, read from its own .git; false when dir has none, it is a symlink or the
// repo keeps refs in a reftable.
func gitDirs(dir string) (gitDir, common string, ok bool) {
	gitDir = filepath.Join(dir, ".git")

	fi, err := lstat(gitDir)

	switch {
	case err != nil:
		return "", "", false
	case fi.Mode().IsRegular():
		data, rerr := readFile(gitDir)
		rest, found := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")

		if rerr != nil || !found {
			return "", "", false
		}

		gitDir = absUnder(dir, rest)
	case !fi.IsDir():
		return "", "", false
	}

	common = gitDir

	if data, rerr := readFile(filepath.Join(gitDir, "commondir")); rerr == nil {
		common = absUnder(gitDir, strings.TrimSpace(string(data)))
	} else if !errors.Is(rerr, fs.ErrNotExist) {
		return "", "", false
	}

	if _, err = lstat(filepath.Join(common, "reftable")); !errors.Is(err, fs.ErrNotExist) {
		return "", "", false
	}

	return gitDir, common, true
}

const shaLen = 40

func isSHA(s string) bool {
	return len(s) == shaLen && strings.Trim(s, "0123456789abcdef") == ""
}

// resolveRef is the commit rev names: a full sha, HEAD, a full ref or a branch name that no earlier ref in git's order
// shadows; false for anything else, which leaves the call to git.
func resolveRef(gitDir, common, rev string) (string, bool) {
	switch {
	case isSHA(rev):
		return rev, true
	case strings.Contains(rev, "..") || strings.ContainsAny(rev, "^~:@{}*?[\\ "):
		return "", false
	case rev == headRef || strings.HasPrefix(rev, "refs/"):
		return followRef(gitDir, common, rev)
	}

	if shadowed(gitDir, common, rev, "refs/"+rev, "refs/tags/"+rev) {
		return "", false
	}

	return followRef(gitDir, common, "refs/heads/"+rev)
}

// shadowed is true when one of refs exists or cannot be read.
func shadowed(gitDir, common string, refs ...string) bool {
	return slices.ContainsFunc(refs, func(ref string) bool {
		_, found, ok := readRef(gitDir, common, ref)

		return !ok || found
	})
}

// ShortSymref is `git symbolic-ref --short -q REF` for HEAD or a full ref, read from the ref files; a missing ref or one
// holding a commit is exit 1 without a git process, anything the files cannot settle runs git.
func ShortSymref(ctx context.Context, dir, ref string) (string, error) {
	args := []string{"symbolic-ref", "--short", "-q", ref}

	short, symbolic, ok := symrefFromFiles(dir, ref)

	switch {
	case !ok:
		return Git(ctx, dir, args...)
	case symbolic:
		return short, nil
	}

	return "", exitOne(ctx, dir, args)
}

// symrefFromFiles is the short name of the branch ref points to; symbolic is false when ref points to none, ok false
// when the files cannot say.
func symrefFromFiles(dir, ref string) (short string, symbolic, ok bool) {
	gitDir, common, ok := refFiles(dir)
	if !ok || !plainRef(ref) {
		return "", false, false
	}

	target, ok := symrefTarget(gitDir, common, ref)
	if !ok || target == "" {
		return "", false, ok
	}

	short, ok = shortRef(gitDir, common, target)

	return short, ok, ok
}

// symrefTarget is the last ref the symbolic ref chain from ref names, "" when ref is not symbolic.
func symrefTarget(gitDir, common, ref string) (target string, ok bool) {
	next := ref

	for range maxSymref {
		// A symlink is a symref in git's old form, which a read would follow.
		if isSymlink(gitDir, common, next) {
			return "", false
		}

		v, found, ok := readRef(gitDir, common, next)

		switch {
		case !ok || (!found && next == headRef):
			return "", false
		case !found:
			return target, true
		}

		to, symbolic := strings.CutPrefix(v, "ref: ")
		if !symbolic {
			return target, isSHA(v)
		}

		if !plainRef(to) {
			return "", false
		}

		target, next = to, to
	}

	return "", false
}

// shortRef is a branch or remote branch without its prefix; false for any other ref or a name another ref shadows.
func shortRef(gitDir, common, ref string) (string, bool) {
	if name, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
		return name, !shadowed(gitDir, common, name, "refs/"+name, "refs/tags/"+name)
	}

	name, ok := strings.CutPrefix(ref, "refs/remotes/")
	if !ok || strings.HasSuffix(name, "/"+headRef) {
		return "", false
	}

	return name, !shadowed(gitDir, common, name, "refs/"+name, "refs/tags/"+name, "refs/heads/"+name)
}

// plainRef is true for HEAD or a full ref with none of rev syntax.
func plainRef(ref string) bool {
	return (ref == headRef || strings.HasPrefix(ref, "refs/")) && !strings.Contains(ref, "..") &&
		!strings.ContainsAny(ref, "^~:@{}*?[\\ ")
}

func isSymlink(gitDir, common, ref string) bool {
	fi, err := lstat(filepath.Join(refBase(gitDir, common, ref), filepath.FromSlash(ref)))

	return err == nil && fi.Mode()&fs.ModeSymlink != 0
}

// HasLinkedWorktrees is false only when dir's git dirs can be read and name no linked worktree.
func HasLinkedWorktrees(dir string) bool {
	_, common, ok := gitDirs(dir)
	if !ok {
		return true
	}

	entries, err := os.ReadDir(filepath.Join(common, "worktrees"))
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}

	return err != nil || len(entries) > 0
}

const headRef = "HEAD"

// followRef is the commit ref points to through its symbolic refs.
func followRef(gitDir, common, ref string) (string, bool) {
	sha, found, ok := lookupRef(gitDir, common, ref)

	return sha, found && ok
}

// lookupRef is followRef that tells a missing ref (found false, ok true) from one it cannot read.
func lookupRef(gitDir, common, ref string) (sha string, found, ok bool) {
	for range maxSymref {
		v, found, ok := readRef(gitDir, common, ref)
		if !ok || !found {
			return "", found, ok
		}

		next, symbolic := strings.CutPrefix(v, "ref: ")
		if !symbolic {
			return v, true, isSHA(v)
		}

		ref = next
	}

	return "", false, false
}

// RevParse is `git rev-parse REVS`, read from the ref files when each rev is a sha, HEAD, a full ref or an unshadowed
// branch; any other rev runs git. A file answer starts no git process, so TraceGit and GitCountEnv do not see it.
func RevParse(ctx context.Context, dir string, revs ...string) (string, error) {
	return Git(ctx, dir, append([]string{revParseCmd}, revs...)...)
}

// revsFromFiles answers a plain `rev-parse REVS` call from the ref files; false for any other call or a rev they
// cannot settle.
func revsFromFiles(dir string, env, args []string) (string, bool) {
	if len(env) > 0 || len(args) < 2 || args[0] != revParseCmd {
		return "", false
	}

	gitDir, common, ok := refFiles(dir)
	if !ok {
		return "", false
	}

	shas := make([]string, 0, len(args)-1)

	for _, rev := range args[1:] {
		if strings.HasPrefix(rev, "-") {
			return "", false
		}

		sha, found := resolveRef(gitDir, common, rev)
		if !found {
			return "", false
		}

		shas = append(shas, sha)
	}

	return strings.Join(shas, "\n"), true
}

const revParseCmd = "rev-parse"

// VerifyRef is `git rev-parse --verify --quiet REF` for HEAD or a full ref, read from the ref files; a ref that none of
// git's names for it finds is exit 1 without a git process, anything the files cannot settle runs git.
func VerifyRef(ctx context.Context, dir, ref string) (string, error) {
	args := []string{revParseCmd, "--verify", "--quiet", ref}

	gitDir, common, ok := refFiles(dir)
	if !ok || !plainRef(ref) {
		return Git(ctx, dir, args...)
	}

	sha, found, ok := lookupRef(gitDir, common, ref)

	switch {
	case !ok:
		return Git(ctx, dir, args...)
	case found:
		return sha, nil
	}

	dwim := []string{"refs/" + ref, "refs/tags/" + ref, "refs/heads/" + ref, "refs/remotes/" + ref, "refs/remotes/" + ref + "/HEAD"}
	for _, name := range dwim {
		if _, found, ok := readRef(gitDir, common, name); !ok || found {
			return Git(ctx, dir, args...)
		}
	}

	return "", exitOne(ctx, dir, args)
}

// GitDirPath is the absolute path of dir's per-worktree git file name (the index, a cherry-pick, merge or rebase
// marker), joined to the git dir the files give; any other name, or a dir only git can read, runs `rev-parse --git-path`.
func GitDirPath(ctx context.Context, dir, name string) (string, error) {
	switch name {
	case "index", "CHERRY_PICK_HEAD", "MERGE_HEAD", "rebase-merge", "rebase-apply":
		if gitDir, _, ok := refFiles(dir); ok {
			if err := checkBeforeAnswer(ctx, dir); err != nil {
				return "", err
			}

			return filepath.Join(gitDir, name), nil
		}
	}

	return Git(ctx, dir, revParseCmd, "--path-format=absolute", "--git-path", name)
}

// checkBeforeAnswer is the config check git runs before each call, for an answer given without it: a nested repo with
// a program key is refused as git would.
func checkBeforeAnswer(ctx context.Context, dir string) error {
	ctx, cancel := GitDeadline(With(ctx, From(ctx)))
	defer cancel()

	if err := CheckConfig(ctx, dir); err != nil {
		return Report(ctx, err)
	}

	return nil
}

// DropRefs deletes the full refs in one git process, none for no refs; a missing ref is no error.
func DropRefs(ctx context.Context, dir string, refs ...string) error {
	if len(refs) == 0 {
		return nil
	}

	_, err := gitEnv(ctx, dir, nil, "delete "+strings.Join(refs, "\ndelete ")+"\n", "update-ref", "--stdin")

	return err
}

// exitOne reports the failure of a git call that exits 1 without a word.
func exitOne(ctx context.Context, dir string, args []string) error {
	return Report(ctx, &gitError{msg: fmt.Sprintf("git -C %s %s: exit status 1", dir, strings.Join(args, " ")), code: 1})
}

// refFiles is gitDirs for a dir CheckLane passes; a refused lane goes to git, which reports the refusal.
func refFiles(dir string) (gitDir, common string, ok bool) {
	if CheckLane(dir) != nil {
		return "", "", false
	}

	return gitDirs(dir)
}

const maxSymref = 5

// refBase is the git dir that holds ref's loose file.
func refBase(gitDir, common, ref string) string {
	if ref == headRef || !strings.HasPrefix(ref, "refs/") || strings.HasPrefix(ref, "refs/bisect/") ||
		strings.HasPrefix(ref, "refs/worktree/") || strings.HasPrefix(ref, "refs/rewritten/") {
		return gitDir
	}

	return common
}

// readRef is ref's value, loose or packed; found is false when no such ref exists, ok false when it cannot be read.
func readRef(gitDir, common, ref string) (value string, found, ok bool) {
	base := refBase(gitDir, common, ref)

	data, err := readFile(filepath.Join(base, filepath.FromSlash(ref)))
	if err == nil {
		return strings.TrimSpace(string(data)), true, true
	}

	if fi, serr := os.Stat(filepath.Join(base, filepath.FromSlash(ref))); serr == nil && fi.IsDir() {
		return "", false, true
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", false, false
	}

	return packedRef(common, ref)
}

func packedRef(common, ref string) (value string, found, ok bool) {
	data, err := readFile(filepath.Join(common, "packed-refs"))
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, true
	}

	if err != nil {
		return "", false, false
	}

	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(nil, len(data)+1)

	for sc.Scan() {
		sha, name, cut := strings.Cut(sc.Text(), " ")
		if cut && name == ref {
			return sha, true, true
		}
	}

	return "", false, sc.Err() == nil
}
