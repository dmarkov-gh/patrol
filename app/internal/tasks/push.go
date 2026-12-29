package tasks

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/checks"
	"patrol/internal/forge"
	"patrol/internal/textcut"
)

func (t *Tasks) pushGate(ctx context.Context, repo, branch string) error {
	if err := t.checks.Gate(ctx, t.errOut(), checks.ShipPush); err != nil {
		return err
	}

	return t.ownTree(ctx, repo, branch)
}

// Push pushes the branch plainly when new to origin or in review mode, else (a requested rebase too) with a lease on
// patrol's last tip (or expect); a tip anyone else moved refuses with their commits.
func (t *Tasks) Push(ctx context.Context, key, repo, branch, expect string) error {
	if err := t.pushGate(ctx, repo, branch); err != nil {
		return err
	}

	row, err := t.row(ctx, key, repo, branch)
	if err != nil {
		return err
	}

	W := row.Worktree

	if rebasing(ctx, W) {
		return fmt.Errorf("a rebase is unfinished in %s %s: "+
			"finish it first", repo, branch)
	}

	remote := originTip(ctx, W, branch)

	lease, followed, err := t.pushLease(ctx, &row, key, expect, remote)
	if err != nil {
		return err
	}

	if err := t.pushRef(ctx, key, &row, remote, lease); err != nil {
		return err
	}

	if row.Rebase {
		if err := t.DropRebase(ctx, repo, branch); err != nil {
			return err
		}
	}

	if err := t.logPush(ctx, key, &row, remote, followed); err != nil {
		return err
	}

	return t.afterPush(ctx, key, &row, remote)
}

// afterPush retitles an MR whose title patrol set; a was-ready note stays for Undraft, which GitLab's async draft-on-push may precede.
func (t *Tasks) afterPush(ctx context.Context, key string, row *ShipRow, remote string) error {
	if row.MR != "" && remote != "" {
		return t.retitle(ctx, key, row.Repo, row.Branch, row, remote)
	}

	return nil
}

// ownTitle strips title's draft prefix; own says it is the subject of a commit in origin/HEAD..tip, so patrol set it.
func ownTitle(ctx context.Context, wtDir, tip, title string) (bare string, own bool, err error) {
	bare = title

	for _, p := range forge.DraftPrefixes() {
		if rest, ok := strings.CutPrefix(title, p); ok {
			bare = rest

			break
		}
	}

	out, err := git(ctx, wtDir, gitLog, "--format=%s", refOrigin+"HEAD.."+tip)
	if err != nil {
		return "", false, fmt.Errorf("pushed subjects: %w", err)
	}

	return bare, slices.Contains(strings.Split(strings.TrimSpace(out), "\n"), bare), nil
}

// KeptTitle is title without its draft prefix when patrol did not set it, else "". It does not fetch.
func (t *Tasks) KeptTitle(ctx context.Context, repo, branch, title string) (string, error) {
	if title == "" {
		return "", nil
	}

	bare, own, err := ownTitle(ctx, t.Worktree(repo, branch), refOrigin+branch, title)
	if err != nil || own {
		return "", err
	}

	return bare, nil
}

// RetitleMR titles the branch's MR with its head commit's subject, whatever the ship mode.
func (t *Tasks) RetitleMR(ctx context.Context, key, repo, branch string) error {
	row, err := t.row(ctx, key, repo, branch)
	if err != nil || row.MR == "" {
		return err
	}

	return t.retitle(ctx, key, repo, branch, &row, "")
}

// pushRef pushes HEAD to the branch, journaling beforehand that its MR was ready.
func (t *Tasks) pushRef(ctx context.Context, key string, row *ShipRow, remote string, lease []string) error {
	if err := t.noteReady(ctx, key, row, remote); err != nil {
		return err
	}

	args := []string{"push", flagQuiet, "-u"}

	if row.MR == "" && t.OnGitLab(ctx, row.Repo) {
		for o := range strings.FieldsSeq(newMROptions) {
			args = append(args, "-o", o)
		}
	}

	args = append(args, remoteOrigin, "HEAD:refs/heads/"+row.Branch)

	_, err := git(ctx, row.Worktree, append(args, lease...)...)

	return err
}

// OnGitLab says the repo's origin is the configured GitLab host; an origin with no host, a local path, counts as GitLab.
func (t *Tasks) OnGitLab(ctx context.Context, repo string) bool {
	if t.gitlab == nil {
		return true
	}

	remote, err := t.originURL(ctx, repo)
	if err != nil {
		return true
	}

	host := originHost(remote)

	return host == "" || strings.EqualFold(host, t.gitlab.Host())
}

// originURL is the origin URL of the repo's checkout.
func (t *Tasks) originURL(ctx context.Context, repo string) (string, error) {
	dir, err := t.paths.Repo(repo)
	if err != nil {
		return "", err
	}

	remote, err := git(ctx, dir, "config", "--get", "remote.origin.url")

	return strings.TrimSpace(remote), err
}

// RunsCI says the branch gets a CI pipeline: the project's CI config is external or in the head; an error counts as yes.
func (t *Tasks) RunsCI(ctx context.Context, repo, branch string) bool {
	path := ".gitlab-ci.yml"

	if t.gitlab != nil {
		remote, err := t.originURL(ctx, repo)
		if err != nil {
			return true
		}

		set, err := t.gitlab.CIConfigPath(ctx, remote)
		if err != nil {
			_, _ = fmt.Fprintf(t.errOut(), "patrol: %s: CI config path: %v\n", repo, err)

			return true
		}

		if strings.Contains(set, "@") || strings.Contains(set, "://") {
			return true
		}

		path = cmp.Or(set, path)
	}

	out, err := git(ctx, t.Worktree(repo, branch), "ls-tree", "--name-only", "HEAD", "--", path)

	return err != nil || strings.TrimSpace(out) != ""
}

// originHost is the host of an ssh, https or scp-like origin URL, "" for a local path.
func originHost(remote string) string {
	if u, err := url.Parse(remote); err == nil && u.Host != "" {
		return u.Hostname()
	}

	if strings.Contains(remote, "://") {
		return ""
	}

	addr, _, ok := strings.Cut(remote, ":")
	if !ok {
		return ""
	}

	_, host, found := strings.Cut(addr, "@")
	if !found {
		host = addr
	}

	return host
}

// newMROptions open a draft MR from the first push; a description cannot ride on a push option.
const newMROptions = "merge_request.create merge_request.draft merge_request.remove_source_branch merge_request.squash"

// originTip is origin's tip of branch after a fetch, "" when it has none.
func originTip(ctx context.Context, wtDir, branch string) string {
	if _, err := git(ctx, wtDir, "fetch", flagQuiet, remoteOrigin, "+refs/heads/"+branch+":refs/remotes/origin/"+branch); err != nil {
		return ""
	}

	out, _ := git(ctx, wtDir, "rev-parse", "refs/remotes/origin/"+branch)

	return strings.TrimSpace(out)
}

// ErrBranchDiverged: the local branch of a part with an MR lacks origin's tip, so patrol leaves it for the foreman.
var ErrBranchDiverged = errors.New("the local branch lacks its MR's origin tip")

// takeOverMRBranch is origin's tip of the MR branch to record as followed, "" when a push or follow tip is recorded and
// the local branch exists; a local branch lacking that tip is ErrBranchDiverged, a failed fetch an error.
func (t *Tasks) takeOverMRBranch(ctx context.Context, key, repo, repoDir, branch string) (string, error) {
	recorded, err := t.lastTip(ctx, key, repo, branch, kindFollow)
	if err != nil {
		return "", err
	}

	local := localBranch(ctx, repoDir, branch)
	if recorded != "" && local {
		return "", nil
	}

	if _, err = git(ctx, repoDir, "fetch", flagQuiet, remoteOrigin, "+refs/heads/"+branch+":"+refOrigin+branch); err != nil {
		return "", fmt.Errorf("fetch the MR branch %s %s: %w", repo, branch, err)
	}

	tip, err := git(ctx, repoDir, "rev-parse", refOrigin+branch)
	if err != nil {
		return "", err
	}

	tip = strings.TrimSpace(tip)

	if local && !ancestor(ctx, repoDir, tip, "refs/heads/"+branch) {
		head, _ := git(ctx, repoDir, "rev-parse", "refs/heads/"+branch)

		return "", fmt.Errorf("%w: %s %s at %s, origin at %s", ErrBranchDiverged, repo, branch, textcut.Cut(strings.TrimSpace(head), shaShort),
			textcut.Cut(tip, shaShort))
	}

	if recorded != "" {
		return "", nil
	}

	return tip, nil
}

// pushLease is the push's force-with-lease over a new or rebase-requested branch's origin tip patrol pushed or followed,
// an adopted MR's taken-over tip included; a tip anyone else moved is ErrForeignPush. followed is a GitLab rebase taken over.
func (t *Tasks) pushLease(ctx context.Context, row *ShipRow, key, expect, remote string) (lease []string, followed bool, err error) {
	if remote != "" && (row.Mode == modeNew || row.Rebase) {
		return t.newBranchLease(ctx, row, key, expect, remote)
	}

	return nil, false, nil
}

// newBranchLease leases over a new branch's origin tip patrol pushed, followed or took over; any other move is ErrForeignPush.
func (t *Tasks) newBranchLease(ctx context.Context, row *ShipRow, key, expect, remote string) (lease []string, followed bool, err error) {
	W, repo, branch := row.Worktree, row.Repo, row.Branch

	if expect == "" {
		expect, err = t.lastTip(ctx, key, repo, branch, "follow")
		if err != nil {
			return nil, false, err
		}
	}

	moved := expect == "" || !strings.HasPrefix(remote, expect)

	if moved && !rebasedRemote(ctx, W, branch, expect) {
		theirs, _ := git(ctx, W, gitLog, flagOneline, "HEAD..refs/remotes/origin/"+branch)

		return nil, false, fmt.Errorf("%w on %s %s (origin at %s, patrol pushed %s):\n%s", ErrForeignPush, repo, branch,
			textcut.Cut(remote, shaShort), cmp.Or(textcut.Cut(expect, shaShort), "nothing"), theirs)
	}

	return []string{"--force-with-lease=refs/heads/" + branch + ":" + remote}, moved, nil
}

// logPush journals the followed rebase and the push.
func (t *Tasks) logPush(ctx context.Context, key string, row *ShipRow, remote string, followed bool) error {
	repo, branch := row.Repo, row.Branch

	if followed {
		if err := t.Log(ctx, key, "follow", repo+" "+branch+" "+remote); err != nil {
			return err
		}
	}

	head, err := git(ctx, row.Worktree, "rev-parse", refHead)
	if err != nil {
		return err
	}

	return t.Log(ctx, key, "push", repo+" "+branch+" "+strings.TrimSpace(head))
}

// noteReady journals an MR out of draft with the head to push and its reviewers: GitLab drafts a pushed MR.
func (t *Tasks) noteReady(ctx context.Context, key string, row *ShipRow, remote string) error {
	mrURL := row.MR
	if mrURL == "" || remote == "" {
		return nil
	}

	mr, err := t.gitlab.MR(ctx, mrURL)
	if err != nil {
		return fmt.Errorf("read %s before push: %w", mrURL, err)
	}

	// A draft still waiting on an earlier push's undraft (its CI failed) carries that record to this push.
	_, list, pending, err := t.lastReady(ctx, key, mrURL)
	if err != nil {
		return err
	}

	if mr.Draft && !pending {
		return nil
	}

	if !mr.Draft {
		if list, err = t.reviewerIDs(ctx, mrURL); err != nil {
			return err
		}
	}

	head, err := git(ctx, row.Worktree, "rev-parse", refHead)
	if err != nil {
		return err
	}

	return t.Log(ctx, key, kindWasReady, mrURL+" "+strings.TrimSpace(head)+" "+list)
}

func (t *Tasks) reviewerIDs(ctx context.Context, mrURL string) (string, error) {
	rs, err := t.gitlab.Reviewers(ctx, mrURL)
	if err != nil {
		return "", fmt.Errorf("read reviewers of %s before push: %w", mrURL, err)
	}

	ids := make([]string, 0, len(rs))
	for _, r := range rs {
		ids = append(ids, strconv.Itoa(r.User.ID))
	}

	return strings.Join(ids, ","), nil
}

// lastReady is the MR's last was-ready record not yet undrafted: its head and reviewer ids.
func (t *Tasks) lastReady(ctx context.Context, key, mrURL string) (sha, list string, pending bool, err error) {
	var kind, text string

	err = t.db.QueryRowContext(ctx, `SELECT kind, text FROM event WHERE task = ? AND kind IN (?, ?) `+
		`AND (text = ? OR text LIKE ?) ORDER BY seq DESC LIMIT 1`,
		key, kindWasReady, kindUndrafted, mrURL, mrURL+" %").Scan(&kind, &text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}

	if err != nil || kind != kindWasReady {
		return "", "", false, errors.Join(err)
	}

	_, rest, _ := strings.Cut(text, " ")
	sha, list, _ = strings.Cut(rest, " ")

	return sha, list, true, nil
}

// UserDraft settles the MR's pending was-ready record after the user's draft toggle.
func (t *Tasks) UserDraft(ctx context.Context, mrURL string) error {
	key, _, pending, err := t.pendingReady(ctx, mrURL)
	if err != nil || !pending {
		return err
	}

	return t.Log(ctx, key, kindUndrafted, mrURL)
}

// UserReviewers rewrites the MR's pending was-ready record with the user's reviewer ids.
func (t *Tasks) UserReviewers(ctx context.Context, mrURL string, ids []int) error {
	key, sha, pending, err := t.pendingReady(ctx, mrURL)
	if err != nil || !pending {
		return err
	}

	list := make([]string, 0, len(ids))
	for _, id := range ids {
		list = append(list, strconv.Itoa(id))
	}

	return t.Log(ctx, key, kindWasReady, mrURL+" "+sha+" "+strings.Join(list, ","))
}

// pendingReady is lastReady under whichever task holds the MR's newest record.
func (t *Tasks) pendingReady(ctx context.Context, mrURL string) (key, sha string, pending bool, err error) {
	err = t.db.QueryRowContext(ctx, `SELECT task FROM event WHERE kind IN (?, ?) AND (text = ? OR text LIKE ?) `+
		`ORDER BY seq DESC LIMIT 1`, kindWasReady, kindUndrafted, mrURL, mrURL+" %").Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}

	if err != nil {
		return "", "", false, fmt.Errorf("was ready: %w", err)
	}

	sha, _, pending, err = t.lastReady(ctx, key, mrURL)

	return key, sha, pending, err
}

// Undraft readies, once at that push's head, an MR ready before it; only one without reviewers gets the recorded ones.
func (t *Tasks) Undraft(ctx context.Context, key, mrURL, head string) (bool, error) {
	sha, list, pending, err := t.lastReady(ctx, key, mrURL)
	if err != nil {
		return false, fmt.Errorf("was ready: %w", err)
	}

	if !pending || sha != head {
		return false, nil
	}

	mr, err := t.gitlab.MR(ctx, mrURL)
	if err != nil {
		return false, fmt.Errorf("read %s before undraft: %w", mrURL, err)
	}

	var ids []int

	if len(mr.Reviewers) == 0 {
		if ids, err = parseIDs(list); err != nil {
			return false, err
		}
	}

	err = t.gitlab.Ready(ctx, mrURL, ids)
	if err != nil {
		return false, err
	}

	return true, t.Log(ctx, key, kindUndrafted, mrURL)
}

func parseIDs(list string) ([]int, error) {
	ids := []int{}

	if list == "" {
		return ids, nil
	}

	for f := range strings.SplitSeq(list, ",") {
		id, err := strconv.Atoi(f)
		if err != nil {
			return nil, fmt.Errorf("reviewer id %q: %w", f, err)
		}

		ids = append(ids, id)
	}

	return ids, nil
}

// retitle titles the MR with the head's subject; with a pushed tip, only over a title patrol set.
func (t *Tasks) retitle(ctx context.Context, key, repo, branch string, row *ShipRow, pushed string) error {
	out, err := git(ctx, row.Worktree, gitLog, "-1", "--format=%s")
	if err != nil {
		return fmt.Errorf("pushed, but retitle %s: %w", row.MR, err)
	}

	mr, err := t.gitlab.MR(ctx, row.MR)
	if err != nil {
		return fmt.Errorf("pushed, but retitle %s: %w", row.MR, err)
	}

	if pushed != "" {
		_, own, oerr := ownTitle(ctx, row.Worktree, pushed, mr.Title)
		if oerr != nil {
			return fmt.Errorf("pushed, but retitle %s: %w", row.MR, oerr)
		}

		if !own {
			return nil
		}
	}

	want := forge.Title(mr.Title, strings.TrimSpace(out))
	if want == mr.Title {
		return nil
	}

	if rerr := t.gitlab.Retitle(ctx, row.MR, want); rerr != nil {
		return fmt.Errorf("pushed, but retitle %s: %w", row.MR, rerr)
	}

	err = t.Log(ctx, key, "retitle", repo+" "+branch+" "+want)
	if err != nil {
		return fmt.Errorf("pushed, but retitle %s: %w", row.MR, err)
	}

	return nil
}

// rebasedRemote: origin's branch carries exactly expect's patches, so GitLab only rebased it.
func rebasedRemote(ctx context.Context, wtDir, branch, expect string) bool {
	if expect == "" {
		return false
	}

	def, err := git(ctx, wtDir, "symbolic-ref", "--short", "refs/remotes/origin/HEAD")
	if err != nil {
		return false
	}

	def = strings.TrimPrefix(def, "origin/")
	if _, gerr := git(ctx, wtDir, "fetch", flagQuiet, remoteOrigin, "+refs/heads/"+def+":refs/remotes/origin/"+def); gerr != nil {
		return false
	}

	merges, err := git(ctx, wtDir, "rev-list", "--merges", "refs/remotes/origin/HEAD..refs/remotes/origin/"+branch)
	if err != nil || strings.TrimSpace(merges) != "" {
		return false
	}

	local, err := Patches(ctx, wtDir, expect)
	if err != nil || local == "" {
		return false
	}

	remote, err := Patches(ctx, wtDir, "refs/remotes/origin/"+branch)

	return err == nil && remote == local
}

// LastPush is the SHA patrol last pushed to the branch, empty when none.
func (t *Tasks) LastPush(ctx context.Context, key, repo, branch string) (string, error) {
	return t.lastTip(ctx, key, repo, branch, "push")
}

// LastFollow is the SHA of the origin tip patrol last followed on the branch, empty when none.
func (t *Tasks) LastFollow(ctx context.Context, key, repo, branch string) (string, error) {
	return t.newestTip(ctx, key, repo, branch, kindFollow, kindFollow)
}

// lastTip is the SHA of the newest push or also event of the branch, empty when none.
func (t *Tasks) lastTip(ctx context.Context, key, repo, branch, also string) (string, error) {
	return t.newestTip(ctx, key, repo, branch, "push", also)
}

func (t *Tasks) newestTip(ctx context.Context, key, repo, branch, kind, also string) (string, error) {
	var text string

	err := t.db.QueryRowContext(ctx, `SELECT text FROM event WHERE task = ? `+
		`AND kind IN (?, ?) AND text LIKE ? ORDER BY seq DESC LIMIT 1`,
		key, kind, also, repo+" "+branch+" %").Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}

	if err != nil {
		return "", fmt.Errorf("last push: %w", err)
	}

	return text[strings.LastIndex(text, " ")+1:], nil
}
