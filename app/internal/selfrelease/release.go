// Package selfrelease publishes patrol's own main to origin as one signed commit per release tag, each on the previous
// release's commit; local main, its branches and worktrees are never written.
package selfrelease

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/journal"
	"patrol/internal/proc"
	"patrol/internal/release"
	"patrol/internal/secret"
)

// ErrRefused is a release that stopped before any tag or push.
var ErrRefused = errors.New("release refused")

const (
	// RefReleased holds the local main commit the last release published; RefPending the release commit of a push not
	// yet done, which the same tag's next tap pushes again.
	RefReleased  = "refs/patrol/released"
	RefPending   = "refs/patrol/release-pending"
	mainRef      = "refs/heads/main"
	gitUpdateRef = "update-ref"
	actor        = "patrol"
	// NamesWait bounds the names check of a release commit, whose diff spans every change since the last release.
	NamesWait = 10 * time.Minute
)

// The journal kinds of a release.
const (
	KindStarted = "patrol.release-started"
	KindRefused = "patrol.release-refused"
	KindFailed  = "patrol.release-failed"
	KindPushed  = "patrol.release-pushed"
	KindChecked = "patrol.release-checked"
	// KindPublished and KindPublishFailed are the outcomes of creating the GitHub Release.
	KindPublished     = "patrol.release-published"
	KindPublishFailed = "patrol.release-publish-failed"
	// KindPullClosed is one released pull request closed; not a state of a run, so not among Kinds.
	KindPullClosed = "patrol.release-pull-closed"
	// KindTextStarted, KindTextWritten and KindTextFailed are of the text editor writes; not states of a run, so not among
	// Kinds.
	KindTextStarted = "patrol.release-text-started"
	KindTextWritten = "patrol.release-text-written"
	KindTextFailed  = "patrol.release-text-failed"
)

// Kinds are the journal kinds of a release, in the order a run writes them.
func Kinds() []string {
	return []string{KindStarted, KindRefused, KindFailed, KindPushed, KindChecked, KindPublished, KindPublishFailed}
}

// TextKinds are the journal kinds of a release text.
func TextKinds() []string { return []string{KindTextStarted, KindTextWritten, KindTextFailed} }

// Text is the payload of a release text event: Tag is the last release tag, Main the main commit the text covers.
type Text struct {
	Tag  string `json:"tag"`
	Main string `json:"main"`
	Text string `json:"text,omitempty"`
	Why  string `json:"why,omitempty"`
}

// NewTextEvent is the release text event of kind with t as its payload.
func NewTextEvent(kind string, t *Text) *journal.Event {
	text := fmt.Sprintf("release text since %s %s", t.Tag, strings.TrimPrefix(kind, "patrol.release-text-"))
	if t.Why != "" {
		text += ": " + t.Why
	}

	return &journal.Event{Kind: kind, Actor: actor, Text: text, Payload: journal.JSON(t)}
}

// TextPrompt is what editor reads to write the release text: the last release tag and the subjects since it.
func TextPrompt(tag string, subjects []string) string {
	return fmt.Sprintf("Write patrol's release text by the release-text rules of your agent file and answer `text`.\n\n"+
		"Commit subjects since %s, newest first:\n\n- %s\n", tag, strings.Join(subjects, "\n- "))
}

// TextSchema is the JSON schema of editor's release text.
func TextSchema() string {
	return `{"type":"object","required":["text"],"properties":{"text":{"type":"string"}}}`
}

// Behind counts main's commits after sha.
func Behind(ctx context.Context, root, sha string) (int, error) {
	out, err := git(ctx, root, "rev-list", "--count", since(sha, mainRef))
	if err != nil {
		return 0, err
	}

	n, err := strconv.Atoi(out)
	if err != nil {
		return 0, fmt.Errorf("commits after %s: %w", sha, err)
	}

	return n, nil
}

// Run is the payload of a release event: Check and URL are the GitHub check of the pushed commit, Notes the description
// and Page the link of the GitHub Release, Pulls the numbers of the landed pull requests it holds.
type Run struct {
	Tag   string `json:"tag"`
	SHA   string `json:"sha,omitempty"`
	Why   string `json:"why,omitempty"`
	Check string `json:"check,omitempty"`
	URL   string `json:"url,omitempty"`
	Notes string `json:"notes,omitempty"`
	Page  string `json:"page,omitempty"`
	Pulls []int  `json:"pulls,omitempty"`
}

// Landed is a pull request's commit on main; Author is the "Name <email>" InSpan reads from it.
type Landed struct {
	Number      int
	SHA, Author string
}

// InSpan are the landed pull requests whose commit is in span, with that commit's author.
func InSpan(ctx context.Context, root, span string, landed []Landed) ([]Landed, error) {
	out, err := git(ctx, root, "log", "--no-show-signature", "--format=%H%x00%an <%ae>", span)
	if err != nil {
		return nil, err
	}

	commits := lines(out)

	var in []Landed

	for _, l := range landed {
		// The land journals a short sha.
		k := slices.IndexFunc(commits, func(c string) bool { return l.SHA != "" && strings.HasPrefix(c, l.SHA) })
		if k >= 0 {
			_, l.Author, _ = strings.Cut(commits[k], "\x00")
			in = append(in, l)
		}
	}

	return in, nil
}

// State is what Main, main's commit, holds beyond the last release tag: Released is the main commit that tag published,
// "" unknown.
type State struct {
	Tag, TagSHA, Released, Main string
	Count                       int
	Subjects                    []string
	Patch, Minor                string
}

// Releaser releases the checkout at Root. Names runs the names check, Secrets lists secret-like lines of a commit's
// tree, Journal records a release event, Landed lists the pull requests landed in a revision span.
type Releaser struct {
	Root    string
	Names   func(ctx context.Context, mode, arg string) error
	Secrets func(ctx context.Context, rev string) ([]string, error)
	Journal func(ctx context.Context, e *journal.Event)
	Landed  func(ctx context.Context, span string) ([]Landed, error)
}

// NewEvent is the release event of kind with run as its payload.
func NewEvent(kind string, run *Run) *journal.Event {
	text := fmt.Sprintf("release %s %s", run.Tag, strings.TrimPrefix(kind, "patrol.release-"))
	if kind == KindChecked {
		text += ": " + run.Check
	}

	if kind == KindPullClosed && len(run.Pulls) == 1 {
		text += fmt.Sprintf(" #%d", run.Pulls[0])
	}

	if run.Why != "" {
		text += ": " + run.Why
	}

	return &journal.Event{Kind: kind, Actor: actor, Text: text, Payload: journal.JSON(run)}
}

func tagging() *release.Tagging { return &release.Tagging{} }

func git(ctx context.Context, root string, args ...string) (string, error) {
	return proc.Git(ctx, root, args...)
}

// ref is the commit name points at, "" when it is missing.
func ref(ctx context.Context, root, name string) (string, error) {
	return git(ctx, root, "for-each-ref", "--format=%(objectname)", name)
}

// lastTag is the highest local release tag, "" for none.
func lastTag(ctx context.Context, root string) (string, error) {
	out, err := git(ctx, root, "tag", "--list")
	if err != nil {
		return "", err
	}

	tags := tagging().Versions(strings.Fields(out))
	if len(tags) == 0 {
		return "", nil
	}

	return tags[0], nil
}

// TagOf is the highest release tag pointing at rev, "" for none.
func TagOf(ctx context.Context, root, rev string) (string, error) {
	out, err := git(ctx, root, "tag", "--points-at", rev)
	if err != nil {
		return "", err
	}

	tags := tagging().Versions(strings.Fields(out))
	if len(tags) == 0 {
		return "", nil
	}

	return tags[0], nil
}

// View is what main holds beyond the highest local release tag; a zero State when there is none.
func View(ctx context.Context, root string) (*State, error) {
	tag, err := lastTag(ctx, root)
	if err != nil || tag == "" {
		return &State{}, err
	}

	t := tagging()
	s := &State{Tag: tag, Patch: t.Next(tag, false), Minor: t.Next(tag, true)}

	if s.TagSHA, err = git(ctx, root, "rev-parse", tag+"^{commit}"); err != nil {
		return nil, err
	}

	if s.Released, err = released(ctx, root, tag); err != nil {
		return nil, err
	}

	if s.Main, err = git(ctx, root, "rev-parse", "--verify", mainRef); err != nil {
		return nil, err
	}

	span := since(s.Released, s.Main)

	count, err := git(ctx, root, "rev-list", "--count", span)
	if err != nil {
		return nil, err
	}

	s.Count, _ = strconv.Atoi(count)

	subjects, err := git(ctx, root, "log", "--no-show-signature", "--format=%s", span)
	if err != nil {
		return nil, err
	}

	s.Subjects = unbranched(lines(subjects))

	return s, nil
}

var branchPrefix = regexp.MustCompile(`^\[[^\]\s]+\] `)

// unbranched strips each subject's `[branch] ` prefix in place.
func unbranched(subjects []string) []string {
	for i, s := range subjects {
		subjects[i] = branchPrefix.ReplaceAllString(s, "")
	}

	return subjects
}

func since(released, main string) string {
	if released == "" {
		return main
	}

	return released + ".." + main
}

func lines(out string) []string {
	if out == "" {
		return nil
	}

	return strings.Split(out, "\n")
}

// released is the main commit the release tag published: RefReleased, else the newest main commit with the tag's tree.
func released(ctx context.Context, root, tag string) (string, error) {
	if sha, err := ref(ctx, root, RefReleased); err != nil || sha != "" {
		return sha, err
	}

	tree, err := git(ctx, root, "rev-parse", tag+"^{tree}")
	if err != nil {
		return "", err
	}

	out, err := git(ctx, root, "log", "--no-show-signature", "--format=%H %T", mainRef)
	if err != nil {
		return "", err
	}

	for _, l := range lines(out) {
		if sha, t, _ := strings.Cut(l, " "); t == tree {
			return sha, nil
		}
	}

	return "", nil
}

// Release pushes main's tree as one signed, tagged commit on the last release; notes "" publishes the tag alone. It
// refuses with ErrRefused before any tag or push; a failed push keeps RefPending, which the same tag and notes push again.
func (r *Releaser) Release(ctx context.Context, tag, notes string) error {
	run := &Run{Tag: tag}

	// The tag as notes is a run without notes tried again.
	if notes = strings.TrimSpace(notes); notes == tag {
		notes = ""
	}

	prev, err := lastTag(ctx, r.Root)
	if err != nil {
		return r.fail(ctx, run, err)
	}

	t := tagging()

	switch {
	case t.Version(tag) == nil:
		return r.refuse(ctx, run, fmt.Errorf("%s is not a vX.Y.Z tag", tag))
	case prev == "":
		return r.refuse(ctx, run, errors.New("no vX.Y.Z tag to release after"))
	case slices.Compare(t.Version(tag), t.Version(prev)) <= 0:
		return r.refuse(ctx, run, fmt.Errorf("%s is not above %s", tag, prev))
	}

	var main, mainTree, parent, prevTree string

	for _, v := range []struct {
		dst *string
		rev string
	}{{&main, mainRef}, {&mainTree, mainRef + "^{tree}"}, {&parent, prev + "^{commit}"}, {&prevTree, prev + "^{tree}"}} {
		if *v.dst, err = git(ctx, r.Root, "rev-parse", "--verify", v.rev); err != nil {
			return r.fail(ctx, run, err)
		}
	}

	if mainTree == prevTree {
		return r.refuse(ctx, run, fmt.Errorf("main holds nothing beyond %s", prev))
	}

	trailers, err := r.since(ctx, run, prev, main)
	if err != nil {
		return r.fail(ctx, run, err)
	}

	published := cmp.Or(notes, tag)
	if err = r.vetNotes(ctx, published); err != nil {
		return r.refuse(ctx, run, fmt.Errorf("description: %w", err))
	}

	run.Notes = published

	if run.SHA, err = r.commit(ctx, tag, parent, mainTree, notes, trailers); err != nil {
		return r.fail(ctx, run, err)
	}

	r.record(ctx, KindStarted, run)

	if err = r.vet(ctx, run.SHA); err != nil {
		_, derr := git(ctx, r.Root, gitUpdateRef, "-d", RefPending)

		return errors.Join(r.refuse(ctx, run, err), derr)
	}

	return r.push(ctx, run, main)
}

// since is one co-author trailer per author of the pull requests landed on main after the release tag prev, whose
// numbers go into run; nothing when prev's main commit is unknown.
func (r *Releaser) since(ctx context.Context, run *Run, prev, main string) (trailers string, err error) {
	from, err := released(ctx, r.Root, prev)
	if err != nil || from == "" {
		return "", err
	}

	landed, err := r.Landed(ctx, since(from, main))
	if err != nil {
		return "", fmt.Errorf("landed pull requests: %w", err)
	}

	var authors []string

	for _, l := range landed {
		if !slices.Contains(run.Pulls, l.Number) {
			run.Pulls = append(run.Pulls, l.Number)
		}

		if t := "Co-authored-by: " + l.Author; !slices.Contains(authors, t) {
			authors = append(authors, t)
		}
	}

	return strings.Join(authors, "\n"), nil
}

// vetNotes runs the names and secrets checks on the description, which GitHub shows to anyone.
func (r *Releaser) vetNotes(ctx context.Context, notes string) error {
	nctx, cancel := context.WithTimeout(ctx, NamesWait)
	defer cancel()

	if err := r.Names(nctx, "text", notes); err != nil {
		return err
	}

	for i, line := range lines(notes) {
		if secret.Has([]byte(line)) {
			return fmt.Errorf("secret-like content on line %d", i+1)
		}
	}

	return nil
}

// commit is the pending release commit when its tree, parent and whole message match, else a new one signed as the
// user's git config says; the message is the tag, notes and trailers.
func (r *Releaser) commit(ctx context.Context, tag, parent, tree, notes, trailers string) (string, error) {
	pending, err := ref(ctx, r.Root, RefPending)
	if err != nil {
		return "", err
	}

	message := strings.Join(slices.DeleteFunc([]string{tag, notes, trailers}, func(s string) bool { return s == "" }), "\n\n")

	if pending != "" {
		head, herr := git(ctx, r.Root, "show", "-s", "--no-show-signature", "--format=%T%x00%P%x00%B", pending)
		if herr != nil {
			return "", herr
		}

		if head == strings.Join([]string{tree, parent, message}, "\x00") {
			return pending, nil
		}
	}

	args := []string{"commit-tree", tree, "-p", parent, "-m", message}

	// commit-tree signs only with -S, whatever commit.gpgsign says.
	sign, err := git(ctx, r.Root, "config", "--bool", "--default", "false", "commit.gpgsign")
	if err != nil {
		return "", err
	}

	if sign == "true" {
		args = append(args, "-S")
	}

	// The commit is public: UTC keeps the user's timezone out of it.
	sha, err := proc.GitEnv(ctx, r.Root, []string{"TZ=UTC"}, args...)
	if err != nil {
		return "", err
	}

	if _, err = git(ctx, r.Root, gitUpdateRef, RefPending, sha); err != nil {
		return "", err
	}

	return sha, nil
}

// vet runs the names and secrets checks on the release commit.
func (r *Releaser) vet(ctx context.Context, sha string) error {
	nctx, cancel := context.WithTimeout(ctx, NamesWait)
	defer cancel()

	if err := r.Names(nctx, "commit", sha); err != nil {
		return err
	}

	hits, err := r.Secrets(ctx, sha)
	if err != nil {
		return err
	}

	if len(hits) > 0 {
		return fmt.Errorf("secret-like content at %s", strings.Join(hits, ", "))
	}

	return nil
}

// push sends the commit as origin's main and the tag at once, then tags it here and marks main released.
func (r *Releaser) push(ctx context.Context, run *Run, main string) error {
	if _, err := git(ctx, r.Root, "push", "--atomic", "origin", run.SHA+":"+mainRef, run.SHA+":refs/tags/"+run.Tag); err != nil {
		return r.fail(ctx, run, err)
	}

	for _, args := range [][]string{
		{gitUpdateRef, "refs/tags/" + run.Tag, run.SHA}, {gitUpdateRef, RefReleased, main}, {gitUpdateRef, "-d", RefPending},
	} {
		if _, err := git(ctx, r.Root, args...); err != nil {
			return r.fail(ctx, run, fmt.Errorf("pushed, but %w", err))
		}
	}

	run.Check = CheckPending
	r.record(ctx, KindPushed, run)

	return nil
}

func (r *Releaser) record(ctx context.Context, kind string, run *Run) {
	r.Journal(ctx, NewEvent(kind, run))
}

func (r *Releaser) refuse(ctx context.Context, run *Run, err error) error {
	run.Why = err.Error()
	r.record(ctx, KindRefused, run)

	return fmt.Errorf("%w: %w", ErrRefused, err)
}

func (r *Releaser) fail(ctx context.Context, run *Run, err error) error {
	run.Why = cmp.Or(lastLine(err.Error()), err.Error())
	r.record(ctx, KindFailed, run)

	return err
}

// lastLine is the last non-empty line of s, where git puts its reason.
func lastLine(s string) string {
	l := lines(strings.TrimSpace(s))
	if len(l) == 0 {
		return ""
	}

	return strings.TrimSpace(l[len(l)-1])
}
