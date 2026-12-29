package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"patrol/internal/features"
	"patrol/internal/remote"
)

const (
	// phoneActs is how many actions a device gets in phoneWindow, phoneChallenges how many requests of the passkey routes.
	phoneActs       = 10
	phoneChallenges = 20
	phoneWindow     = time.Minute
	// phoneIssueMost and phoneCommentMost are how many new issues and comments a device gets in phoneLongWindow.
	phoneIssueMost   = 10
	phoneCommentMost = 30
	phoneLongWindow  = time.Hour

	limitMinute   = "too many actions; wait a minute"
	limitIssues   = "10 new issues in an hour; file it later"
	limitComments = "30 comments in an hour; send it later"

	// phoneBody caps in bytes a phone's form without files.
	phoneBody = 128 << 10

	cmdDeliveryRead = "delivery-read"
	cmdReviewSeen   = "review-seen"
	cmdAreaAsk      = "area-ask"
	cmdFeature      = "feature"
	stateOff        = "off"

	issueCommentPath = "/patrol/api/issue/{id}/comment"

	actAnswer = "answer"
	// The outcomes of a page command's remote.act: handed to patrol, or refused for its fields.
	actSent    = "sent"
	actRefused = "refused"
)

// phoneError is why patrol refuses a phone's action, as the phone shows it.
type phoneError string

func (e phoneError) Error() string { return string(e) }

const errPhoneMac = phoneError("do this on the Mac")

// phoneLimit counts each device's requests within a sliding window; says is the refusal past the most.
type phoneLimit struct {
	most   int
	window time.Duration
	says   string
	mu     sync.Mutex
	now    func() time.Time
	at     map[int64][]time.Time
}

func newPhoneLimit(most int, window time.Duration, says string) *phoneLimit {
	return &phoneLimit{most: most, window: window, says: says, now: time.Now, at: map[int64][]time.Time{}}
}

// allow counts a request of device; false, uncounted, past the most.
func (l *phoneLimit) allow(device int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()

	for id, at := range l.at {
		at = slices.DeleteFunc(at, func(t time.Time) bool { return now.Sub(t) >= l.window })
		if len(at) == 0 {
			delete(l.at, id)

			continue
		}

		l.at[id] = at
	}

	if len(l.at[device]) >= l.most {
		return false
	}

	l.at[device] = append(l.at[device], now)

	return true
}

// onPhone says the request came in on the tailnet entry, where the checks of this file apply.
func onPhone(ctx context.Context) bool { return entryPointOf(ctx) == features.EntryTailnet }

// refuseAccessOff answers 403 to a phone turning off a feature that owns a Mac-only command, which only the Mac turns back on.
func (s *Server) refuseAccessOff(w http.ResponseWriter, r *http.Request, cmd string, args map[string]json.RawMessage) bool {
	if !onPhone(r.Context()) || cmd != cmdFeature || textArg(args["state"]) != stateOff || !s.ownsMacOnly(textArg(args["name"])) {
		return false
	}

	s.answer(w, http.StatusForbidden, remote.RefusedAction)
	s.notePhoneCommand(r.Context(), cmd, "", args)

	return true
}

// ownsMacOnly says the built-in feature name owns a page command the tailnet entry does not serve.
func (s *Server) ownsMacOnly(name string) bool {
	if s.man == nil || name == "" {
		return false
	}

	for _, c := range s.man.Builtin()[name].Commands {
		if cmd, ok := s.hub.commands[c]; ok && !slices.Contains(cmd.Entries, features.EntryTailnet) {
			return true
		}
	}

	return false
}

// isMultipart says r's form would be read as multipart, which carries files.
func isMultipart(r *http.Request) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type"))), "multipart/")
}

// withinLimit counts a request of dev in l; past the limit it answers 429.
func (s *Server) withinLimit(w http.ResponseWriter, r *http.Request, l *phoneLimit, dev *remote.Device) bool {
	if l.allow(dev.ID) {
		return true
	}

	s.recordRefused(r, remote.RefusedLimit)
	s.answer(w, http.StatusTooManyRequests, l.says)

	return false
}

// refusePhone answers a refused action with the line the phone shows.
func (s *Server) refusePhone(w http.ResponseWriter, r *http.Request, status int, msg string) {
	s.recordRefused(r, remote.RefusedAction)
	s.answer(w, status, msg)
}

// textArg is a string field trimmed as the command's line renders it, "" for another type.
func textArg(raw json.RawMessage) string {
	var v string
	if json.Unmarshal(raw, &v) != nil {
		return ""
	}

	return strings.TrimSpace(v)
}

// numberArg is a positive id field, 0 for anything else.
func numberArg(raw json.RawMessage) int64 {
	var n int64
	if json.Unmarshal(raw, &n) != nil || n < 0 {
		return 0
	}

	return n
}

// phoneTarget names what the command acts on, without its texts; "" when it names nothing this knows.
func phoneTarget(cmd string, args map[string]json.RawMessage) string {
	if key := textArg(args["task"]); key != "" {
		return onTask + key
	}

	if cmd == cmdAreaAsk {
		return onAsk + strconv.FormatInt(numberArg(args[keyID]), 10)
	}

	prefix := map[string]string{cmdDeliveryRead: "delivery:", cmdReviewSeen: onReview}[cmd]

	var ids []int64
	if prefix == "" || json.Unmarshal(args["ids"], &ids) != nil {
		return ""
	}

	names := make([]string, len(ids))
	for i, id := range ids {
		names[i] = prefix + strconv.FormatInt(id, 10)
	}

	return strings.Join(names, " ")
}

// notePhoneCommand is notePhone of a page command that ran under id, "" when its fields were refused.
func (s *Server) notePhoneCommand(ctx context.Context, cmd, id string, args map[string]json.RawMessage) {
	if !onPhone(ctx) {
		return
	}

	if id == "" {
		s.notePhone(ctx, cmd, "", actRefused, "")

		return
	}

	s.notePhone(ctx, cmd, phoneTarget(cmd, args), actSent, id)
}

// notePhoneAnswer is notePhone of an answer that returned err.
func (s *Server) notePhoneAnswer(ctx context.Context, target string, err error) {
	s.notePhoneOutcome(ctx, actAnswer, target, err)
}

// notePhoneOutcome is notePhone of an action on target that returned err.
func (s *Server) notePhoneOutcome(ctx context.Context, action, target string, err error) {
	if !onPhone(ctx) {
		return
	}

	outcome := answerOK
	if err != nil {
		outcome = err.Error()
	}

	s.notePhone(ctx, action, target, outcome, "")
}

// notePhone journals an action a paired phone did, never its text.
func (s *Server) notePhone(ctx context.Context, action, target, outcome, id string) {
	dev, ok := deviceIn(ctx)
	if !ok || s.journal == nil {
		return
	}

	if _, err := s.journal.Record(context.WithoutCancel(ctx), remote.ActEvent(dev, action, target, outcome, id)); err != nil {
		fmt.Fprintln(s.log, "web: note a phone's action:", err)
	}
}
