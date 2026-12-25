// Package reviewflow is the review item's flow: its checkout of another person's MR, the step texts of its review,
// refute, answer and edit steps, and the post, approve and verdict it sends back to the MR.
package reviewflow

import (
	"context"
	"errors"
	"sync"
	"time"

	"patrol/internal/flow"
	"patrol/internal/reviews"
	"patrol/internal/tracker"
)

// Reviewer is what the review flow needs of other people's MRs.
type Reviewer interface {
	Prepare(ctx context.Context, i *tracker.Item) (*reviews.Target, error)
	Dir(i *tracker.Item) string
	Remove(ctx context.Context, i *tracker.Item) error
	// Post calls posted with each finding's number as soon as GitLab took it; an error from posted stops it.
	Post(ctx context.Context, i *tracker.Item, fs []tracker.Finding, posted func(n int) error) error
	Approve(ctx context.Context, i *tracker.Item) error
	// Approved says my approval stands on the MR.
	Approved(ctx context.Context, i *tracker.Item) (bool, error)
	RequestChanges(ctx context.Context, i *tracker.Item) error
	// Replies is what was answered to me on mr after since, and the newest reply's time.
	Replies(ctx context.Context, mr, author, since string) (notes []string, newest string, err error)
}

// Matcher is the review rules.
type Matcher interface {
	// Match is the level of the review rule that takes a new review; false: none does.
	Match(ctx context.Context, i *tracker.Item) (level string, ok bool)
}

// Deps are what the review flow reads of patrol besides its host.
type Deps struct {
	Reviewer Reviewer // checks out, comments and approves other people's MRs
	Match    Matcher
}

// Host is what the review flow calls back in the runner that drives it; the runner holds its lock around each call.
type Host interface {
	Store() *tracker.Store
	Sessions() flow.ReviewSessions
	// Settings are the sandbox settings of a review's step of role on item.
	Settings(role string, item int64) (string, error)
	// Texts are the team texts, English where no language is set.
	Texts() flow.Texts
	// Fly runs work as step outside the tick; a hold that keeps the step from opening is no error.
	Fly(ctx context.Context, i *tracker.Item, step string, work func(context.Context, int64) tracker.End,
		after func(context.Context, *tracker.End)) error
	// Problem records a problem of the item once; true when it is a new one.
	Problem(ctx context.Context, id int64, text string) bool
	Notify(ctx context.Context, id int64, reason, hint string)
	// Stage names a sub-stage of the advance for the slow tick line.
	Stage(name string, from time.Time)
	// Away runs work outside the tick, then done under the lock; false when it ran nothing.
	Away(ctx context.Context, id int64, work func(context.Context) bool, done func(context.Context, bool)) bool
	Sayf(format string, args ...any)
	Errorf(ctx context.Context, key string, err error, format string, args ...any)
	// WarnfFor prints a line that is no failure and logs it as a warning under key for item and its task.
	WarnfFor(key string, item int64, task, format string, args ...any)
	Close(ctx context.Context, i *tracker.Item, state tracker.State, reason string) error
	// Forget drops what the runner keeps of the item's last move.
	Forget(ctx context.Context, id int64)
	// TakeUser takes the item for the user's command.
	TakeUser(ctx context.Context, i *tracker.Item) error
	// Taking counts the items of kind whose checkout is being created; Taken says the item's is.
	Taking(kind tracker.Kind) int
	Taken(id int64) bool
	// Limit is the items of kind with a step running at once.
	Limit(kind tracker.Kind) int
	TakeOrAway(ctx context.Context, i *tracker.Item, fail func(context.Context, error))
	TakeFailedf(ctx context.Context, i *tracker.Item, err error, format string, args ...any)
	StopSteps(ctx context.Context, id int64) error
	// AnswerConversation is the conversation the newest review or answer step of the item ran in.
	AnswerConversation(ctx context.Context, id int64) (string, error)
}

// Flow drives the review items.
type Flow struct {
	h        Host
	reviewer Reviewer
	match    Matcher

	mu       sync.Mutex
	chatKept map[int64]bool // reviews whose worktree stays while their chat is open
	warmed   map[int64]warmedTarget
}

// warmedTarget is a checkout Warm made for the review's next step.
type warmedTarget struct {
	target *reviews.Target
	at     time.Time
}

// warmedTTL is how long a warmed checkout stays fresh for a step that has not taken it, as long as an item's budget.
const warmedTTL = time.Minute

// New is the review flow on h; a nil dependency takes its no-op.
func New(h Host, d Deps) *Flow {
	f := &Flow{h: h, reviewer: d.Reviewer, match: d.Match, chatKept: map[int64]bool{}, warmed: map[int64]warmedTarget{}}
	if f.reviewer == nil {
		f.reviewer = NoReviewer{}
	}

	if f.match == nil {
		f.match = NoMatch{}
	}

	return f
}

var (
	// ErrNoReviewer is every call of NoReviewer that would reach an MR.
	ErrNoReviewer = errors.New("the runner has no reviewer")
	errVerdict    = errors.New("a verdict is approve or need-work")
	errNoComment  = errors.New("no unanswered comment to answer")
)

// NoReviewer checks nothing out and refuses every move on an MR.
type NoReviewer struct{}

func (NoReviewer) Prepare(context.Context, *tracker.Item) (*reviews.Target, error) {
	return nil, ErrNoReviewer
}
func (NoReviewer) Dir(*tracker.Item) string                    { return "" }
func (NoReviewer) Remove(context.Context, *tracker.Item) error { return nil }
func (NoReviewer) Post(context.Context, *tracker.Item, []tracker.Finding, func(int) error) error {
	return ErrNoReviewer
}
func (NoReviewer) Approve(context.Context, *tracker.Item) error          { return ErrNoReviewer }
func (NoReviewer) Approved(context.Context, *tracker.Item) (bool, error) { return false, nil }
func (NoReviewer) RequestChanges(context.Context, *tracker.Item) error   { return ErrNoReviewer }
func (NoReviewer) Replies(_ context.Context, _, _, since string) (notes []string, newest string, err error) {
	return nil, since, nil
}

// NoMatch takes no review.
type NoMatch struct{}

func (NoMatch) Match(context.Context, *tracker.Item) (string, bool) { return "", false }

// Held matches the review against the rules again; a review is never held.
func (f *Flow) Held(ctx context.Context, i *tracker.Item) (bool, error) {
	return false, f.Relevel(ctx, i)
}

// Settle removes the worktrees kept for chats that closed.
func (f *Flow) Settle(ctx context.Context) { f.RemoveChatKept(ctx) }

func (f *Flow) db() *tracker.Store { return f.h.Store() }
