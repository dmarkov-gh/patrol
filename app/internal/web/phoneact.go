package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/features"
	"patrol/internal/remote"
	"patrol/internal/tracker"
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

	// phoneBody caps a phone's form in bytes and phoneText its free text in runes.
	phoneBody = 32 << 10
	phoneText = 1000

	cmdDeliveryRead  = "delivery-read"
	cmdReviewSeen    = "review-seen"
	cmdDesignApprove = "design-approve"
	cmdAreaAsk       = "area-ask"

	askPath          = "/patrol/api/ask/{id}"
	taskAskPath      = "/patrol/api/task/{key}/ask/{id}"
	issueCommentPath = "/patrol/api/issue/{id}/comment"

	actAnswer = "answer"
	// The outcomes of a page command's remote.act: handed to patrol, or refused for its fields.
	actSent    = "sent"
	actRefused = "refused"
)

// phoneError is why patrol refuses a phone's action, as the phone shows it.
type phoneError string

func (e phoneError) Error() string { return string(e) }

const (
	errPhoneMac    = phoneError("do this on the Mac")
	errPhoneClosed = phoneError("the ask is no longer open")
	errPhoneStore  = phoneError("the ask could not be read")
	errPhoneText   = phoneError("the text is over 1000 characters")
	errPhoneSplit  = phoneError("the design was not shown whole; open it again")
	errPhoneSeen   = phoneError("the news to mark seen are not named")

	errPhoneLand    = phoneError("the change could not be read")
	errPhoneNoShots = phoneError("a shot of this mockup does not open here")
	errPhoneShots   = phoneError("The shots moved after this screen loaded, so nothing was sent.")
)

// PhoneAsk is a stored question or action as a phone's answer is judged by: its task or item with its kind and the step
// it follows, and, with Action true, the bind and command of an action.
type PhoneAsk struct {
	Task          string
	Item          int64
	Kind          tracker.Kind
	Step          string
	Open, Action  bool
	Bind, Command string
	Question      bus.QuestionBlock
}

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

// phoneAsk is the open ask id a paired phone answers.
func (s *Server) phoneAsk(ctx context.Context, id int64) (PhoneAsk, error) {
	if _, ok := deviceIn(ctx); !ok || s.desk == nil {
		return PhoneAsk{}, errPhoneMac
	}

	a, err := s.desk.PhoneAsk(ctx, id)

	switch {
	case errors.Is(err, tracker.ErrNoAsk):
		return PhoneAsk{}, errPhoneClosed
	case err != nil:
		fmt.Fprintln(s.log, "web: read a phone's ask:", err)

		return PhoneAsk{}, errPhoneStore
	case !a.Open:
		return PhoneAsk{}, errPhoneClosed
	}

	return a, nil
}

func phoneVerdict(err error) (status int, msg string) {
	if err != nil {
		return http.StatusForbidden, err.Error()
	}

	return http.StatusOK, ""
}

func checkPhoneText(text string) error {
	if utf8.RuneCountInString(text) > phoneText {
		return errPhoneText
	}

	return nil
}

// actionOf is the stored action of q's option key.
func actionOf(q *bus.QuestionBlock, key string) (string, bool) {
	k := slices.IndexFunc(q.Options, func(o bus.Option) bool { return o.Key == key })
	if k < 0 {
		return "", false
	}

	return q.Options[k].Action, true
}

// phoneAnswer judges a phone's answer to the ask id of an item by the ask's options and step, a mockup's also by shots,
// the hash of the ones the phone showed; land says the answer is a Land, which answerPhoneLand stores.
func (s *Server) phoneAnswer(ctx context.Context, id int64, option, text, shots string) (land bool, err error) {
	a, err := s.phoneAsk(ctx, id)
	if err != nil {
		return false, err
	}

	if a.Action || a.Item == 0 {
		return false, errPhoneMac
	}

	if err := tracker.PhoneMay(a.Kind, a.Step, a.Question.Options, option); err != nil {
		return false, err
	}

	if tracker.MockupAsk(a.Step, a.Question.Options) {
		if err := s.checkPhoneShots(ctx, a.Item, id, shots); err != nil {
			return false, err
		}
	}

	return tracker.LandAsk(a.Question.Options), checkPhoneText(text)
}

// checkPhoneShots refuses an answer to the mockup ask unless seen is the hash of its step's shots as they are now.
func (s *Server) checkPhoneShots(ctx context.Context, item, ask int64, seen string) error {
	v, err := s.desk.IssueView(ctx, item)
	if err != nil {
		fmt.Fprintln(s.log, "web: read a phone's mockup:", err)

		return errPhoneStore
	}

	k := slices.IndexFunc(v.Asks, func(a tracker.Ask) bool { return a.ID == ask })
	if k < 0 {
		return errPhoneClosed
	}

	if now, herr := shotsHash(&v, v.Asks[k].Step); herr != nil || seen != now {
		return errPhoneShots
	}

	return nil
}

// answerPhoneLand stores a phone's Land on the ask id for the tree its form carries, or refuses it.
func (s *Server) answerPhoneLand(w http.ResponseWriter, r *http.Request, id int64, key string) {
	ctx, target := r.Context(), onAsk+strconv.FormatInt(id, 10)

	tree := strings.TrimSpace(r.PostFormValue("tree"))
	if tree == "" {
		s.refusePhoneFor(w, r, tracker.ErrPhoneMoved)

		return
	}

	err := s.desk.AnswerLand(ctx, id, key, tree)
	if _, refused := errors.AsType[tracker.PhoneError](err); refused {
		s.refusePhoneFor(w, r, err)

		return
	}

	s.notePhoneAnswer(ctx, target, err)

	if err != nil {
		s.answer(w, answerStatus(err), err.Error())

		return
	}

	s.noteUserAct(ctx, actAnswer, target)
	s.answer(w, http.StatusOK, fmt.Sprintf("ask %d answered %s", id, key))
}

// refusePhoneFor is refusePhone with err, marked when only what the phone showed moved.
func (s *Server) refusePhoneFor(w http.ResponseWriter, r *http.Request, err error) {
	s.recordRefused(r, remote.RefusedAction)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusForbidden)
	s.writeJSON(w, PhoneRefusedReply{Flash: err.Error(),
		Moved: errors.Is(err, tracker.ErrPhoneMoved) || errors.Is(err, errPhoneShots)})
}

// phoneTaskAnswer judges a phone's answer to the planner's question id of the task key.
func (s *Server) phoneTaskAnswer(ctx context.Context, key string, id int64, option, text string) (status int, msg string) {
	a, err := s.phoneAsk(ctx, id)
	if err != nil {
		return phoneVerdict(err)
	}

	if a.Action || a.Item != 0 || a.Task != key {
		return phoneVerdict(errPhoneMac)
	}

	if option != "" {
		action, ok := actionOf(&a.Question, option)
		if !ok || !slices.Contains([]string{"", tracker.ActApprove, tracker.ActReply}, action) {
			return phoneVerdict(errPhoneMac)
		}
	}

	return phoneVerdict(checkPhoneText(text))
}

// phoneCheck judges a page command a phone posts by its fields.
type phoneCheck func(ctx context.Context, s *Server, args map[string]json.RawMessage) error

// phoneChecks is the check of each command a phone may post; a command without one is refused.
func phoneChecks() map[string]phoneCheck {
	pass := func(context.Context, *Server, map[string]json.RawMessage) error { return nil }

	return map[string]phoneCheck{
		cmdDeliveryRead: pass, cmdReviewSeen: pass, cmdSeen: phoneSeen, cmdDesignApprove: phoneDesign, cmdAreaAsk: phoneAreaAsk,
	}
}

// confirmLevel is how a phone's action is confirmed: by a passkey assertion every time, or by the window the device's
// last accepted one opened.
type confirmLevel int

const (
	confirmAlways confirmLevel = iota
	confirmWindow
)

// phoneLevels is the level of each action a phone may post, by page command or route pattern; one it lacks reads as
// confirmAlways. At confirmWindow stand only commands that set a read mark.
func phoneLevels() map[string]confirmLevel {
	return map[string]confirmLevel{
		cmdDeliveryRead: confirmWindow, cmdReviewSeen: confirmWindow, cmdSeen: confirmWindow,
		cmdDesignApprove: confirmAlways, cmdAreaAsk: confirmAlways,
		"POST " + askPath: confirmAlways, "POST " + taskAskPath: confirmAlways,
		"POST " + issueNewPath: confirmAlways, "POST " + issueCommentPath: confirmAlways,
	}
}

// levelOf is the level of the action r posts to pattern.
func levelOf(r *http.Request, pattern string) confirmLevel {
	if pattern == commandRoute {
		// r.PathValue is empty until the mux serves.
		pattern = strings.TrimPrefix(r.URL.Path, "/patrol/")
	}

	return phoneLevels()[pattern]
}

// PhoneWindowCommands are the page commands at confirmWindow, sorted.
func PhoneWindowCommands() []string {
	var names []string

	for name, level := range phoneLevels() {
		if level == confirmWindow {
			names = append(names, name)
		}
	}

	slices.Sort(names)

	return names
}

// phoneCommand refuses the page command cmd unless its check passes args.
func (s *Server) phoneCommand(ctx context.Context, cmd string, args map[string]json.RawMessage) error {
	check, ok := phoneChecks()[cmd]
	if _, paired := deviceIn(ctx); !ok || !paired {
		return errPhoneMac
	}

	return check(ctx, s, args)
}

// phoneSeen wants the last news the phone showed, as a bare `seen` takes the unseen ones too.
func phoneSeen(_ context.Context, _ *Server, args map[string]json.RawMessage) error {
	if numberArg(args["upto"]) == 0 {
		return errPhoneSeen
	}

	return nil
}

var splitHash = regexp.MustCompile(`^[0-9a-f]{64}$`)

// phoneDesign wants the hash of the split the phone showed, which the approval compares.
func phoneDesign(_ context.Context, _ *Server, args map[string]json.RawMessage) error {
	if !splitHash.MatchString(textArg(args["hash"])) {
		return errPhoneSplit
	}

	return nil
}

// phoneAreaAsk passes a refusal and a reply, and done on a stored ask that names no command and no moment.
func phoneAreaAsk(ctx context.Context, s *Server, args map[string]json.RawMessage) error {
	if err := checkPhoneText(textArg(args["text"])); err != nil {
		return err
	}

	switch textArg(args[actAnswer]) {
	case area.VerdictRefused, area.VerdictReply:
		return nil
	case area.VerdictDone:
	default:
		return errPhoneMac
	}

	a, err := s.phoneAsk(ctx, numberArg(args[keyID]))
	if err != nil {
		return err
	}

	if !a.Action || a.Bind != "" || a.Command != "" {
		return errPhoneMac
	}

	return nil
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

// phoneTarget names what the command acts on, without its texts.
func phoneTarget(cmd string, args map[string]json.RawMessage) string {
	if key := textArg(args["task"]); key != "" {
		return onTask + key
	}

	if cmd == cmdAreaAsk {
		return onAsk + strconv.FormatInt(numberArg(args[keyID]), 10)
	}

	var ids []int64
	if json.Unmarshal(args["ids"], &ids) != nil {
		return ""
	}

	prefix := "delivery:"
	if cmd == cmdReviewSeen {
		prefix = onReview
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
	if !onPhone(ctx) {
		return
	}

	outcome := answerOK
	if err != nil {
		outcome = err.Error()
	}

	s.notePhone(ctx, actAnswer, target, outcome, "")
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
