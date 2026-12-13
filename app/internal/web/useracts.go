package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"patrol/internal/journal"
)

// UserAct is something the user did on the page; Target names what it touched: task:KEY, review:ID, issue:ID,
// ask:ID, area:AGENT, mr:URL or proposal:ID.
type UserAct struct {
	Kind   string `json:"kind"`
	Target string `json:"target"`
	At     int64  `json:"at"`
}

const (
	userActMax = 20

	onTask     = "task:"
	onReview   = "review:"
	onIssue    = "issue:"
	onAsk      = "ask:"
	onArea     = "area:"
	onMR       = "mr:"
	onProposal = "proposal:"

	actComment = "comment"
	actPost    = "post"
	actPrefix  = "act."
	actUser    = "user"
	actOK      = "ok"
)

// actTarget is the target prefix of a page command the user's critter shows; "" for the rest.
func actTarget(cmd string) string {
	switch cmd {
	case cmdReviewVerdict:
		return onReview
	case cmdApply, cmdReject:
		return onProposal
	case cmdStage, cmdMerge, cmdTag, cmdProd:
		return onMR
	}

	return ""
}

// shownActs are the `act.*` kinds the user's critter shows.
func shownActs() []string {
	kinds := []string{cmdReviewVerdict, cmdApply, cmdReject, cmdStage, cmdMerge, cmdTag, cmdProd, actPost, "answer", actComment}
	for i, k := range kinds {
		kinds[i] = actPrefix + k
	}

	return kinds
}

// actPayload is what an `act.*` event carries; Page marks an act the page noted itself, not a command.
type actPayload struct {
	Target  string `json:"target"`
	Outcome string `json:"outcome"`
	Page    bool   `json:"page"`
}

// noteUserAct journals an act the page's own handler did, outside the command inbox, and pushes the page.
func (s *Server) noteUserAct(ctx context.Context, kind, target string) {
	if s.journal == nil {
		return
	}

	e := &journal.Event{Kind: actPrefix + kind, Actor: actUser, Text: kind + " " + target,
		Payload: journal.JSON(actPayload{Target: target, Outcome: actOK, Page: true})}
	if _, err := s.journal.Record(context.WithoutCancel(ctx), e); err != nil {
		fmt.Fprintln(s.log, "web: note act:", err)
	}

	s.Push()
}

// canceled: err is the cancellation of a ctx that has ended, a shutdown or a client that left, not a failure.
func canceled(ctx context.Context, err error) bool {
	return ctx.Err() != nil && errors.Is(err, context.Canceled)
}

// userActs is the user's acts within the user act keep that succeeded, the latest userActMax, oldest first.
func (s *Server) userActs(ctx context.Context) []UserAct {
	j := s.reads()
	if j == nil {
		return nil
	}

	events, err := j.List(ctx, &journal.Query{Kinds: shownActs(), Newest: true, Limit: userActMax})
	if err != nil {
		if !canceled(ctx, err) {
			fmt.Fprintln(s.log, "web: user acts:", err)
		}

		return nil
	}

	cut := time.Now().Add(-s.limits.UserActKeep).Unix()
	out := make([]UserAct, 0, len(events))

	for i := range events {
		e := &events[i]
		if e.At < cut {
			continue
		}

		var p actPayload
		if json.Unmarshal(e.Payload, &p) != nil || p.Outcome != actOK {
			continue
		}

		kind := e.Kind[len(actPrefix):]

		prefix := actTarget(kind)
		if prefix == "" && !p.Page {
			continue
		}

		out = append(out, UserAct{Kind: kind, Target: prefix + p.Target, At: e.At})
	}

	return out
}
