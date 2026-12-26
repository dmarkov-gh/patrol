// Package selfrelease is the release of patrol's own main and the host calls a feature runs it with.
package selfrelease

import (
	"context"

	"patrol/internal/security"
	"patrol/internal/selfrelease"
	"patrol/sdk/journal"
)

type (
	// Releaser releases a checkout.
	Releaser = selfrelease.Releaser
	// Run is the payload of a release event.
	Run = selfrelease.Run
	// Text is the payload of a release text event.
	Text = selfrelease.Text
	// State is what main holds beyond the last release tag.
	State = selfrelease.State
	// Landed is a pull request's commit on main.
	Landed = selfrelease.Landed
	// Runner runs gh.
	Runner = selfrelease.Runner
	// Pull is an open pull request.
	Pull = selfrelease.Pull
)

var (
	// ErrNotGitHub is GH's error for an origin on another host.
	ErrNotGitHub = selfrelease.ErrNotGitHub
	// ErrPull refuses a pull request patrol cannot take.
	ErrPull = selfrelease.ErrPull
)

// The journal kinds of a release and of its text.
const (
	KindStarted       = selfrelease.KindStarted
	KindPushed        = selfrelease.KindPushed
	KindChecked       = selfrelease.KindChecked
	KindPublished     = selfrelease.KindPublished
	KindPublishFailed = selfrelease.KindPublishFailed
	KindPullClosed    = selfrelease.KindPullClosed
	KindTextStarted   = selfrelease.KindTextStarted
	KindTextWritten   = selfrelease.KindTextWritten
	KindTextFailed    = selfrelease.KindTextFailed
)

// The states of a release commit's GitHub check.
const (
	CheckPending = selfrelease.CheckPending
	CheckRunning = selfrelease.CheckRunning
	CheckPassed  = selfrelease.CheckPassed
	CheckFailed  = selfrelease.CheckFailed
)

// Host is what a release asks of the core.
type Host interface {
	// CheckNames runs the names check of mode on arg.
	CheckNames(ctx context.Context, mode, arg string) error
	// GoDrained runs fn for cmd on url in a guarded goroutine a reload waits for.
	GoDrained(ctx context.Context, cmd, url string, fn func())
	// GoCut runs fn in a guarded goroutine a reload cuts.
	GoCut(ctx context.Context, name string, fn func())
	// ReadFailed keeps a board read's error under key for the alerts; nil clears it.
	ReadFailed(key string, err error)
}

// GH runs gh in dir.
func GH(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return selfrelease.GH(ctx, dir, args...)
}

// Pulls lists the open pull requests of root's GitHub repository.
func Pulls(ctx context.Context, run Runner, root string) ([]Pull, error) {
	return selfrelease.Pulls(ctx, run, root)
}

// CanPush says whether gh's user may push to root's GitHub repository.
func CanPush(ctx context.Context, run Runner, root string) (bool, error) {
	return selfrelease.CanPush(ctx, run, root)
}

// PullCheck is the GitHub check state as the issue flow reads it.
func PullCheck(state string) string { return selfrelease.PullCheck(state) }

// View is what main holds beyond the highest local release tag.
func View(ctx context.Context, root string) (*State, error) { return selfrelease.View(ctx, root) }

// Check reads the GitHub check of commit sha.
func Check(ctx context.Context, run Runner, root, sha string) (state, url string, err error) {
	return selfrelease.Check(ctx, run, root, sha)
}

// Publish creates the GitHub Release of tag.
func Publish(ctx context.Context, run Runner, root, tag, notes string) (string, error) {
	return selfrelease.Publish(ctx, run, root, tag, notes)
}

// ClosePull closes the pull request number as released in tag.
func ClosePull(ctx context.Context, run Runner, root string, number int, tag string) error {
	return selfrelease.ClosePull(ctx, run, root, number, tag)
}

// InSpan are the landed pull requests whose commit is in span.
func InSpan(ctx context.Context, root, span string, landed []Landed) ([]Landed, error) {
	return selfrelease.InSpan(ctx, root, span, landed)
}

// Behind counts main's commits after sha.
func Behind(ctx context.Context, root, sha string) (int, error) {
	return selfrelease.Behind(ctx, root, sha)
}

// SecretsAt lists the secret-like lines of rev's tree.
func SecretsAt(ctx context.Context, root, rev string) ([]string, error) {
	return security.SecretsAt(ctx, root, rev)
}

// NewEvent is the release event of kind.
func NewEvent(kind string, run *Run) *journal.Event { return selfrelease.NewEvent(kind, run) }

// NewTextEvent is the release text event of kind.
func NewTextEvent(kind string, t *Text) *journal.Event { return selfrelease.NewTextEvent(kind, t) }

// Kinds are the journal kinds of a release run.
func Kinds() []string { return selfrelease.Kinds() }

// TextKinds are the journal kinds of a release text.
func TextKinds() []string { return selfrelease.TextKinds() }

// TextPrompt is what editor reads to write the release text.
func TextPrompt(tag string, subjects []string) string { return selfrelease.TextPrompt(tag, subjects) }

// TextSchema is the JSON schema of editor's release text.
func TextSchema() string { return selfrelease.TextSchema() }
