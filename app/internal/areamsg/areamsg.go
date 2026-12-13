// Package areamsg settles the messages an area run answered: its replies, forwards, reads and the needs-you holds.
package areamsg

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

	"patrol/internal/area"
	"patrol/internal/areaout"
	"patrol/internal/bus"
	"patrol/internal/dashboard"
	"patrol/internal/engine"
	"patrol/internal/issueflow"
	"patrol/internal/leader"
	"patrol/internal/tracker"
)

// Host is what the message settling reads of patrol.
type Host interface {
	Runs() *area.Runs
	Runner() *issueflow.Runner
	Tracker() *tracker.Store
	Board() *dashboard.Keeper
	LimitGrace() time.Duration
	AreaLog(run *area.Run) string
	Filer() *areaout.Filer
}

// Messages settles run messages.
type Messages struct{ h Host }

// New is a Messages over h.
func New(h Host) *Messages { return &Messages{h: h} }

var ErrForwardTarget = errors.New("not another area agent to forward to")

// AnswerMessages ends the messages of a message or call run as its replies say; a forward goes to an agent other than the run's own.
func (ms *Messages) AnswerMessages(ctx context.Context, run *area.Run) {
	if run.Kind != area.KindMessage && run.Kind != area.KindCall || len(run.Output.Replies) == 0 {
		return
	}

	route := func(to string) (string, error) {
		isArea, _, err := ms.h.Filer().Recipient(ctx, to)
		if err != nil || !isArea || to == run.Area {
			return "", fmt.Errorf("%w: %s", ErrForwardTarget, to)
		}

		return bus.ChannelRun, nil
	}

	for _, err := range ms.h.Runs().Answered(ctx, run, route) {
		run.Outcome.Errors = append(run.Outcome.Errors, err.Error())
	}

	ms.AnswerUserComments(ctx, run)
}

// AnswerDeep marks answered the deep request a deep run took.
func (ms *Messages) AnswerDeep(ctx context.Context, run *area.Run) {
	if run.Kind != area.KindDeep {
		return
	}

	if err := ms.h.Runs().AnswerDeep(ctx, run.ID); err != nil {
		run.Outcome.Errors = append(run.Outcome.Errors, err.Error())
	}
}

// ReadMessages settles the messages a run that ended with a result took and did not answer.
func (ms *Messages) ReadMessages(ctx context.Context, run *area.Run) {
	failed, err := ms.h.Runs().Settle(ctx, run)
	if err != nil {
		run.Outcome.Errors = append(run.Outcome.Errors, err.Error())

		return
	}

	ms.LogFailed(run, failed, "without answering it")
	ms.AskNeedsYou(ctx, run, failed)
}

func (ms *Messages) LogFailed(run *area.Run, failed []area.Message, how string) {
	for i := range failed {
		ms.h.Board().Warnf("  delivery %d to %s failed: area run #%d ended %s", failed[i].ID, failed[i].Area, run.ID, how)
	}
}

var (
	UserComment = regexp.MustCompile(`^#(\d+) needs you: user comment`)
	needsYou    = regexp.MustCompile(`^#(\d+) needs you: `)
)

// NeedsYouItem is the item a `needs you` message names; false for a user comment or any other message.
func NeedsYouItem(body string) (int64, bool) {
	m := needsYou.FindStringSubmatch(body)
	if m == nil || UserComment.MatchString(body) {
		return 0, false
	}

	item, err := strconv.ParseInt(m[1], 10, 64)

	return item, err == nil
}

func AnswersMessages(run *area.Run) bool {
	return run.Kind == area.KindMessage || run.Kind == area.KindCall
}

// HoldNeedsYou drops a steward's bare `read` of a `needs you` message when the run took no action on its item, so
// Settle queues the message again.
func (ms *Messages) HoldNeedsYou(ctx context.Context, run *area.Run) {
	if !AnswersMessages(run) || run.Area != leader.Steward || len(run.Output.Replies) == 0 {
		return
	}

	taken, err := ms.h.Runs().Taken(ctx, run.ID)
	if err != nil {
		run.Outcome.Errors = append(run.Outcome.Errors, err.Error())

		return
	}

	for i := range taken {
		if ms.HeldNeedsYou(ctx, run, &taken[i]) {
			key := strconv.FormatInt(taken[i].ID, 10)
			if reply, has := run.Output.Replies[key]; has && reply.Verdict == bus.VerdictRead {
				delete(run.Output.Replies, key)
			}
		}
	}
}

// HeldNeedsYou is true for a `needs you` message the run left without an action and no later step superseded.
func (ms *Messages) HeldNeedsYou(ctx context.Context, run *area.Run, m *area.Message) bool {
	item, ok := NeedsYouItem(m.Body)

	return ok && !slices.Contains(run.Outcome.Acted, item) && !ms.NeedsYouStale(ctx, item, m.At)
}

func (ms *Messages) NeedsYouStale(ctx context.Context, item, at int64) bool {
	if ms.h.Runner() == nil {
		return false
	}

	stale, err := ms.h.Runner().NeedsYouStale(ctx, item, at)

	return err == nil && stale
}

// AskNeedsYou asks the user on each issue whose `needs you` message the steward left without an action twice.
func (ms *Messages) AskNeedsYou(ctx context.Context, run *area.Run, failed []area.Message) {
	if run.Area != leader.Steward || ms.h.Runner() == nil {
		return
	}

	for i := range failed {
		item, ok := NeedsYouItem(failed[i].Body)
		if !ok || ms.NeedsYouStale(ctx, item, failed[i].At) {
			continue
		}

		_, body, _ := strings.Cut(failed[i].Body, " ")
		text := "The steward took no action on: " + strings.TrimSpace(body)

		if err := ms.h.Runner().AskStuck(ctx, item, text); err != nil {
			ms.h.Board().Sayf("  #%d: no ask after needs you: %v", item, err)
		}
	}
}

// AnswerUserComments posts the run's reply to a "user comment" message as the agent's comment on the item, unless the
// run commented on it itself.
func (ms *Messages) AnswerUserComments(ctx context.Context, run *area.Run) {
	taken, err := ms.h.Runs().Taken(ctx, run.ID)
	if err != nil {
		run.Outcome.Errors = append(run.Outcome.Errors, err.Error())

		return
	}

	for i := range taken {
		text := run.Output.ReplyText(taken[i].ID)

		m := UserComment.FindStringSubmatch(taken[i].Body)
		if m == nil || text == "" {
			continue
		}

		item, perr := strconv.ParseInt(m[1], 10, 64)
		if perr != nil || slices.Contains(run.Outcome.Actions, fmt.Sprintf("#%d commented", item)) {
			continue
		}

		if _, err = ms.h.Tracker().AnswerOpen(ctx, item, run.Area, text, run.Started); err != nil {
			run.Outcome.Errors = append(run.Outcome.Errors, fmt.Sprintf("#%d reply: %v", item, err))
		}
	}
}

// ReleaseMessages queues the messages of a message run that gave no answer again; one that failed twice raises a board alert.
func (ms *Messages) ReleaseMessages(ctx context.Context, run *area.Run) {
	if run.Kind != area.KindMessage {
		return
	}

	var notBefore int64
	if area.APIFailed(ms.h.AreaLog(run)) {
		notBefore = time.Now().Add(cmp.Or(ms.h.LimitGrace(), engine.LimitGrace)).Unix()
	}

	failed, err := ms.h.Runs().Release(ctx, run.ID, run.Result, notBefore)
	if err != nil {
		run.Outcome.Errors = append(run.Outcome.Errors, err.Error())

		return
	}

	ms.LogFailed(run, failed, run.Result)
	ms.AskNeedsYou(ctx, run, failed)

	if len(failed) == 0 {
		return
	}

	var text strings.Builder

	reason := area.RunReason(run, ms.h.AreaLog(run))

	for i := range failed {
		first, _, _ := strings.Cut(failed[i].Body, "\n")
		fmt.Fprintf(&text, "area %s run #%d ended with %s twice for message %d: %s (%s)\n", run.Area, run.ID,
			run.Result, failed[i].ID, strings.TrimSpace(first), reason)
	}

	ms.h.Board().Alertf(ctx, "area-messages:"+run.Area, "  %s", strings.TrimSpace(text.String()))
}
