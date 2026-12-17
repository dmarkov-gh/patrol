package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime/multipart"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"patrol/internal/bus"
	"patrol/internal/instruction"
	"patrol/internal/jobrun"
	"patrol/internal/journal"
	"patrol/internal/tracker"
)

type (
	// Desk is what the page reads and sends beyond the board's commands.
	Desk interface {
		Task(ctx context.Context, key string) (*TaskDetail, error)
		File(ctx context.Context, key, name string) (string, error)
		ResearchFile(slug, name string) (string, error)
		Diff(ctx context.Context, key, repo, branch, scope string) (*Diff, error)
		IssueDiff(ctx context.Context, id int64) (*Diff, error)
		IssueView(ctx context.Context, id int64) (tracker.ItemView, error)
		IssueBanter(ctx context.Context, id int64, before string) (*BanterPage, error)
		IssueFeed(ctx context.Context, id int64) (*BanterFeed, error)
		AreaBanter(ctx context.Context, agent, before string) (*BanterPage, error)
		ItemDocs(ctx context.Context, id int64, kind string) ([]tracker.DocVersion, error)
		CommentTask(ctx context.Context, key, text string, images, docs []tracker.Blob) error
		SharedFile(key, name string) (path string, image bool)
		Question(ctx context.Context, id int64) (bus.QuestionBlock, error)
		// PhoneAsk is the stored ask a phone answers; tracker.ErrNoAsk for an id that is no ask to the user.
		PhoneAsk(ctx context.Context, id int64) (PhoneAsk, error)
		// PhoneLand is the change an issue's open land ask would land.
		PhoneLand(ctx context.Context, ask int64) (PhoneLand, error)
		// AnswerLand stores a phone's Land for the change hash tree; a tracker.PhoneError stores nothing.
		AnswerLand(ctx context.Context, ask int64, key, tree string) error
		Answer(ctx context.Context, ask int64, key, text string, images, docs []tracker.Blob) error
		AnswerTask(ctx context.Context, key string, id int64, option, text string, images, docs []tracker.Blob) error
		DeliveryFile(id int64, n int) (path, kind string)
		PostReplies(ctx context.Context, id int64, replies []tracker.Reply, answer string) error
		ShipPart(ctx context.Context, id int64, reviewers []string, text string, fix, accept []int, mr tracker.MRText,
			images, docs []tracker.Blob) error
		AddInstruction(ctx context.Context, text, detail, target string, repos []string, askOff bool) (int64, error)
		EditInstruction(ctx context.Context, id int64, text, detail, target string, repos []string, askOff bool) error
		NoteInstruction(ctx context.Context, id int64, repo, note string) error
		ApproveInstruction(ctx context.Context, id int64) error
		RejectInstruction(ctx context.Context, id int64, reason string) error
		DeleteInstruction(ctx context.Context, id int64) error
		NewIssue(ctx context.Context, kind tracker.Category, text string, images, docs []tracker.Blob) (int64, error)
		IssueFile(id, aid int64) (path, kind string)
		CommentIssue(ctx context.Context, id int64, text string, images, docs []tracker.Blob) (int64, error)
		FilePhoneIssue(ctx context.Context, kind tracker.Category, text string) (int64, error)
		// CommentFromPhone answers tracker.ErrState for an item that is no open issue.
		CommentFromPhone(ctx context.Context, id int64, text string) error
		SayArea(ctx context.Context, agent, text string, images, docs []tracker.Blob) error
		AreaFile(id int64, n int) (path, kind string)
		ChatFiles(images, docs []tracker.Blob) ([]string, error)
	}
)

const (
	maxSay         = 8000
	maxIssueUpload = 32 << 20
	mimeText       = "text/plain; charset=utf-8"
	maxTarget      = 8000

	formTrue  = "true"
	formFalse = "false"
	answerOK  = "ok"
)

var (
	wideID     = regexp.MustCompile(`^[a-z0-9]{1,32}$`)
	wideRoute  = regexp.MustCompile(`^[A-Za-z0-9:._/%-]*$`)
	repoArg    = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)
	taskKeyArg = regexp.MustCompile(`^` + taskArg + `$`)
	areaArg    = regexp.MustCompile(`^[a-z][a-z-]*$`)

	errNoDesk = errors.New("patrol is not running")

	// ErrNoArea is the desk's answer to a message for an agent that does not exist.
	ErrNoArea = errors.New("no such agent")
)

func (s *Server) OnDesk(d Desk) { s.desk = d }

// Journal is what the stream plays after the board: every event since the page's last one.
type Journal interface {
	After(ctx context.Context, seq int64, limit int) ([]journal.Event, error)
	Last(ctx context.Context) (int64, error)
	List(ctx context.Context, q *journal.Query) ([]journal.Event, error)
	Record(ctx context.Context, e *journal.Event) (int64, error)
}

// JournalSource is a desk that holds a static journal, which it serves for reading.
type JournalSource interface {
	ReadJournal() Journal
}

// OnJournal sets the writer's journal, used for Record.
func (s *Server) OnJournal(j Journal) { s.journal = j }

// OnReadJournal sets the journal the hub, stream, `/journal` and user acts read, on the read pool.
func (s *Server) OnReadJournal(j Journal) { s.readJournal = j }

// reads is the journal for reading: the read pool's, else the writer's.
func (s *Server) reads() Journal {
	if s.readJournal != nil {
		return s.readJournal
	}

	return s.journal
}

// Deliveries lists the open deliveries and, as f says, the settled ones of a member, kind and state.
type Deliveries interface {
	Deliveries(ctx context.Context, f DeliveryFilter) ([]DeliveryRow, error)
}

func (s *Server) OnDeliveries(d Deliveries) { s.deliveries = d }

// Subscriptions lists the open and recently closed subscriptions, newest first.
type Subscriptions interface {
	Subscriptions(ctx context.Context) ([]SubscriptionRow, error)
}

func (s *Server) OnSubscriptions(d Subscriptions) { s.subscriptions = d }

// Records reads one row of any schema table.
type Records interface {
	Record(ctx context.Context, table, id string) (*RecordView, error)
	// RecordIn is the page of src.col rows that reference the record, below key before; empty before is the first.
	RecordIn(ctx context.Context, table, id, src, col, before string) (*RecordPage, error)
}

// ErrNoRecord is a Records answer for an unknown table or id.
var ErrNoRecord = errors.New("no such record")

func (s *Server) OnRecords(r Records) { s.records = r }

// JobRuns is a page of one job's finished runs, newest first, below run id before (0: the newest).
type JobRuns interface {
	JobRuns(ctx context.Context, job string, before int64) (*jobrun.Page, error)
}

func (s *Server) OnJobRuns(j JobRuns) { s.jobRuns = j }

// CheckRuns is a page of one check's attempts, newest first, below id before (0: the newest).
type CheckRuns interface {
	CheckRuns(ctx context.Context, check string, before int64) (*CheckRunPage, error)
}

func (s *Server) OnCheckRuns(c CheckRuns) { s.checkRuns = c }

// Tables lists the schema tables and pages the rows of one.
type Tables interface {
	Tables(ctx context.Context) ([]TableInfo, error)
	// TableRows is the page of table's newest rows below key before; empty before is the first. An unknown table or a
	// bad before answers ErrNoRecord.
	TableRows(ctx context.Context, table, before string) (*TablePage, error)
}

func (s *Server) OnTables(t Tables) { s.tables = t }

// FeatureSessions lists the sessions of a feature that ended lately, newest first.
type FeatureSessions interface {
	Ended(ctx context.Context, feature string) ([]EndedRow, error)
}

func (s *Server) OnFeatureSessions(f FeatureSessions) { s.featureSessions = f }

// OnReady sets a callback Run calls once the address is bound.
func (s *Server) OnReady(f func()) { s.ready = f }

func (s *Server) taskJSON(w http.ResponseWriter, r *http.Request) {
	s.reply(w, r, func(ctx context.Context) (any, error) { return s.desk.Task(ctx, r.PathValue("key")) })
}

func (s *Server) fileText(w http.ResponseWriter, r *http.Request) {
	if s.desk == nil {
		http.Error(w, errNoDesk.Error(), http.StatusServiceUnavailable)

		return
	}

	text, err := s.desk.File(r.Context(), r.PathValue("key"), r.PathValue("name"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)

		return
	}

	writeStored(w, mimeText, []byte(text))
}

func (s *Server) researchFile(w http.ResponseWriter, r *http.Request) {
	if s.desk == nil {
		http.Error(w, errNoDesk.Error(), http.StatusServiceUnavailable)

		return
	}

	text, err := s.desk.ResearchFile(r.PathValue("slug"), r.PathValue("name"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)

		return
	}

	writeStored(w, mimeText, []byte(text))
}

func (s *Server) diffJSON(w http.ResponseWriter, r *http.Request) {
	repo, branch := r.URL.Query().Get("repo"), r.URL.Query().Get("branch")
	if !repoArg.MatchString(repo) || !repoArg.MatchString(branch) || strings.Contains(repo+branch, "..") {
		http.Error(w, "bad repo or branch", http.StatusBadRequest)

		return
	}

	scope := r.URL.Query().Get("scope")
	if scope != "" && scope != string(ScopeRound) && scope != string(ScopeBranch) {
		http.Error(w, "bad scope", http.StatusBadRequest)

		return
	}

	s.reply(w, r, func(ctx context.Context) (any, error) {
		return s.desk.Diff(ctx, r.PathValue("key"), repo, branch, scope)
	})
}

// widePost records the route a wide tab shows; an empty route from the same tab clears it.
func (s *Server) widePost(w http.ResponseWriter, r *http.Request) {
	id, route := r.PostFormValue("id"), r.PostFormValue("route")
	if !wideID.MatchString(id) || !wideRoute.MatchString(route) {
		s.answer(w, http.StatusBadRequest, "bad route")

		return
	}

	s.ReportWide(id, route)
	s.answer(w, http.StatusOK, answerOK)
}

type wideSeen struct {
	route string
	at    time.Time
}

// ReportWide records the route the wide tab id shows; an empty route clears that tab.
func (s *Server) ReportWide(id, route string) {
	s.wideMu.Lock()

	was, had := s.wides[id]
	changed := had && was.route != route || !had && route != ""

	if route == "" {
		delete(s.wides, id)
	} else {
		if s.wides == nil {
			s.wides = map[string]wideSeen{}
		}

		s.wides[id] = wideSeen{route: route, at: time.Now()}
	}

	s.wideMu.Unlock()

	if changed {
		s.wideChanged()
	}
}

// OnWide has f told the wide mode and route on each change.
func (s *Server) OnWide(f func(on bool, route string)) { s.onWide = f }

func (s *Server) wideChanged() {
	s.Push()

	if s.onWide != nil {
		s.onWide(s.WideMode(), s.WideRoute())
	}
}

// WideRoute is the route the wide tab reported last, "" when none.
func (s *Server) WideRoute() string {
	if t := s.wideTab(); t != nil {
		return t.Route
	}

	return ""
}

// SetWideMode turns the page's wide mode on or off; off forgets every wide tab, as patrol closes them.
func (s *Server) SetWideMode(on bool) {
	s.wideMu.Lock()
	changed := s.wideMode != on || !on && len(s.wides) > 0
	s.wideMode = on

	if !on {
		s.wides = nil
	}
	s.wideMu.Unlock()

	if changed {
		s.wideChanged()
	}
}

// WideMode reports whether the page's wide mode is on.
func (s *Server) WideMode() bool {
	s.wideMu.Lock()
	defer s.wideMu.Unlock()

	return s.wideMode
}

func (s *Server) wideTab() *WideTab {
	s.wideMu.Lock()
	defer s.wideMu.Unlock()

	var last wideSeen

	for _, w := range s.wides {
		if w.at.After(last.at) {
			last = w
		}
	}

	if last.route == "" {
		return nil
	}

	return &WideTab{Route: last.route, At: last.at.Unix()}
}

// askAnswer is the user's option on an ask; the CLI refuses it in sessions, so no session answers for the user, and
// phoneAnswer narrows a phone's.
func (s *Server) askAnswer(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	key, text := r.PostFormValue("key"), strings.TrimSpace(r.PostFormValue("text"))

	if err != nil || id <= 0 || key == "" || len(text) > maxSay || !utf8.ValidString(text) {
		s.answer(w, http.StatusBadRequest, "bad answer")

		return
	}

	if s.desk == nil {
		s.answer(w, http.StatusServiceUnavailable, errNoDesk.Error())

		return
	}

	if onPhone(r.Context()) {
		land, perr := s.phoneAnswer(r.Context(), id, key, text, r.PostFormValue("shots"))

		switch {
		case perr != nil:
			s.refusePhoneFor(w, r, perr)

			return
		case land:
			s.answerPhoneLand(w, r, id, key)

			return
		}
	}

	if status, msg := s.checkAnswer(r.Context(), id, key, text); status != http.StatusOK {
		s.answer(w, status, msg)

		return
	}

	images, docs, err := uploadedBlobs(r)
	if err != nil {
		s.answer(w, http.StatusBadRequest, err.Error())

		return
	}

	err = s.desk.Answer(r.Context(), id, key, text, images, docs)
	s.notePhoneAnswer(r.Context(), onAsk+strconv.FormatInt(id, 10), err)

	if err != nil {
		s.answer(w, answerStatus(err), err.Error())

		return
	}

	s.noteUserAct(r.Context(), "answer", onAsk+strconv.FormatInt(id, 10))

	s.answer(w, http.StatusOK, fmt.Sprintf("ask %d answered %s", id, key))
}

// checkAnswer holds the user's answer to the stored question block as an agent's is: 404 for none, 400 for a refusal.
func (s *Server) checkAnswer(ctx context.Context, id int64, option, text string) (status int, msg string) {
	q, err := s.desk.Question(ctx, id)
	if err != nil {
		return answerStatus(err), err.Error()
	}

	if err = q.Check(bus.Answer{Option: option, Text: text}); err != nil {
		return http.StatusBadRequest, err.Error()
	}

	return http.StatusOK, ""
}

// taskAsk is the user's answer to the planner's open question: an option key, free text, or both.
func (s *Server) taskAsk(w http.ResponseWriter, r *http.Request) {
	key, id, option, text, ok := taskAskForm(r)
	if !ok {
		s.answer(w, http.StatusBadRequest, "bad answer")

		return
	}

	if s.desk == nil {
		s.answer(w, http.StatusServiceUnavailable, errNoDesk.Error())

		return
	}

	if onPhone(r.Context()) {
		if status, msg := s.phoneTaskAnswer(r.Context(), key, id, option, text); status != http.StatusOK {
			s.refusePhone(w, r, status, msg)

			return
		}
	}

	if status, msg := s.checkAnswer(r.Context(), id, option, text); status != http.StatusOK {
		s.answer(w, status, msg)

		return
	}

	images, docs, err := uploadedBlobs(r)
	if err != nil {
		s.answer(w, http.StatusBadRequest, err.Error())

		return
	}

	err = s.desk.AnswerTask(r.Context(), key, id, option, text, images, docs)
	s.notePhoneAnswer(r.Context(), onTask+key, err)

	if err != nil {
		s.answer(w, answerStatus(err), err.Error())

		return
	}

	s.noteUserAct(r.Context(), "answer", onTask+key)

	s.answer(w, http.StatusOK, key+": answer sent to the planner")
}

// taskAskForm reads and checks an answer to the planner's question; ok is false for a form that cannot be one.
func taskAskForm(r *http.Request) (key string, id int64, option, text string, ok bool) {
	key = r.PathValue("key")
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	option, text = r.PostFormValue("key"), strings.TrimSpace(r.PostFormValue("text"))

	ok = err == nil && id > 0 && taskKeyArg.MatchString(key) && (option != "" || text != "") &&
		len(option) <= maxTarget && len(text) <= maxSay && utf8.ValidString(text) && utf8.ValidString(option)

	return key, id, option, text, ok
}

func answerStatus(err error) int {
	switch {
	case errors.Is(err, tracker.ErrNoAsk):
		return http.StatusNotFound
	case isCommentInput(err):
		return http.StatusBadRequest
	case errors.Is(err, tracker.ErrState), errors.Is(err, tracker.ErrInvalid):
		return http.StatusConflict
	}

	return http.StatusInternalServerError
}

// instructionErr maps an instruction store error to a status.
func instructionErr(err error) int {
	switch {
	case errors.Is(err, instruction.ErrNoInstruction):
		return http.StatusNotFound
	case errors.Is(err, instruction.ErrTarget), errors.Is(err, instruction.ErrText), errors.Is(err, instruction.ErrLong),
		errors.Is(err, instruction.ErrDetail), errors.Is(err, instruction.ErrTaken), errors.Is(err, instruction.ErrNotRepo),
		errors.Is(err, instruction.ErrDone), errors.Is(err, instruction.ErrInactive), errors.Is(err, instruction.ErrNoAskOff),
		errors.Is(err, instruction.ErrAskState), errors.Is(err, instruction.ErrNotReader), errors.Is(err, instruction.ErrSame):
		return http.StatusBadRequest
	}

	return http.StatusInternalServerError
}

// instructionIn is an instruction as the page posts it.
type instructionIn struct {
	text, detail, target string
	repos                []string
	askOff               bool
}

// instructionInput reads an instruction, its repos separated by spaces; ok is false once answered.
func (s *Server) instructionInput(w http.ResponseWriter, r *http.Request) (in instructionIn, ok bool) {
	repos := r.PostFormValue("repos")
	in = instructionIn{text: strings.TrimSpace(r.PostFormValue("text")), detail: strings.TrimSpace(r.PostFormValue("detail")),
		target: strings.TrimSpace(r.PostFormValue("target")), repos: strings.Fields(repos), askOff: r.PostFormValue("ask_off") == formTrue}

	if in.text == "" || len(in.text) > maxSay || !utf8.ValidString(in.text) || !validShort(in.target) || !validShort(repos) ||
		len(in.detail) > instruction.MaxDetail || !utf8.ValidString(in.detail) {
		s.answer(w, http.StatusBadRequest, "bad instruction")

		return instructionIn{}, false
	}

	return in, true
}

// instructionID reads an instruction id; ok is false once the answer is sent.
func (s *Server) instructionID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PostFormValue("id"), 10, 64)
	if err != nil || id <= 0 {
		s.answer(w, http.StatusBadRequest, "bad instruction id")

		return 0, false
	}

	return id, true
}

// instructionDone answers an instruction change: the store's error with its status, or the flash.
func (s *Server) instructionDone(w http.ResponseWriter, err error, flash string) {
	if err != nil {
		s.answer(w, instructionErr(err), err.Error())

		return
	}

	s.answer(w, http.StatusOK, flash)
}

func (s *Server) instructionPost(w http.ResponseWriter, r *http.Request) {
	in, ok := s.instructionInput(w, r)
	if !ok {
		return
	}

	if s.desk == nil {
		s.answer(w, http.StatusServiceUnavailable, errNoDesk.Error())

		return
	}

	_, err := s.desk.AddInstruction(r.Context(), in.text, in.detail, in.target, in.repos, in.askOff)
	s.instructionDone(w, err, "")
}

func (s *Server) instructionEdit(w http.ResponseWriter, r *http.Request) {
	id, ok := s.instructionID(w, r)
	if !ok {
		return
	}

	in, ok := s.instructionInput(w, r)
	if !ok {
		return
	}

	if s.desk == nil {
		s.answer(w, http.StatusServiceUnavailable, errNoDesk.Error())

		return
	}

	s.instructionDone(w, s.desk.EditInstruction(r.Context(), id, in.text, in.detail, in.target, in.repos, in.askOff), "")
}

func (s *Server) instructionNote(w http.ResponseWriter, r *http.Request) {
	id, ok := s.instructionID(w, r)
	if !ok {
		return
	}

	repo, note := strings.TrimSpace(r.PostFormValue("repo")), strings.TrimSpace(r.PostFormValue("note"))
	if repo == "" || len(repo) > maxTarget || !utf8.ValidString(repo) || len(note) > maxSay || !utf8.ValidString(note) {
		s.answer(w, http.StatusBadRequest, "bad note")

		return
	}

	if s.desk == nil {
		s.answer(w, http.StatusServiceUnavailable, errNoDesk.Error())

		return
	}

	s.instructionDone(w, s.desk.NoteInstruction(r.Context(), id, repo, note), fmt.Sprintf("instruction #%d noted", id))
}

func (s *Server) instructionApprove(w http.ResponseWriter, r *http.Request) {
	id, ok := s.instructionID(w, r)
	if !ok {
		return
	}

	if s.desk == nil {
		s.answer(w, http.StatusServiceUnavailable, errNoDesk.Error())

		return
	}

	s.instructionDone(w, s.desk.ApproveInstruction(r.Context(), id), fmt.Sprintf("instruction #%d approved", id))
}

// instructionReject takes the user's no with its reason, which reaches the agent that asked.
func (s *Server) instructionReject(w http.ResponseWriter, r *http.Request) {
	id, ok := s.instructionID(w, r)
	if !ok {
		return
	}

	reason := strings.TrimSpace(r.PostFormValue("reason"))
	if reason == "" || utf8.RuneCountInString(reason) > instruction.MaxText || !utf8.ValidString(reason) {
		s.answer(w, http.StatusBadRequest, "bad reason")

		return
	}

	if s.desk == nil {
		s.answer(w, http.StatusServiceUnavailable, errNoDesk.Error())

		return
	}

	s.instructionDone(w, s.desk.RejectInstruction(r.Context(), id, reason), fmt.Sprintf("instruction #%d rejected", id))
}

func (s *Server) instructionDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := s.instructionID(w, r)
	if !ok {
		return
	}

	if s.desk == nil {
		s.answer(w, http.StatusServiceUnavailable, errNoDesk.Error())

		return
	}

	s.instructionDone(w, s.desk.DeleteInstruction(r.Context(), id), fmt.Sprintf("instruction #%d deleted", id))
}

func (s *Server) issueNew(w http.ResponseWriter, r *http.Request) {
	if onPhone(r.Context()) {
		s.phoneIssueNew(w, r)

		return
	}

	kind, text := tracker.Category(r.PostFormValue("kind")), strings.TrimSpace(r.PostFormValue("text"))
	if !slices.Contains(tracker.Categories(), kind) || text == "" || len(text) > maxSay || !utf8.ValidString(text) {
		s.answer(w, http.StatusBadRequest, "bad issue")

		return
	}

	if s.desk == nil {
		s.answer(w, http.StatusServiceUnavailable, errNoDesk.Error())

		return
	}

	images, docs, err := uploadedBlobs(r)
	if err != nil {
		s.answer(w, http.StatusBadRequest, err.Error())

		return
	}

	id, err := s.desk.NewIssue(r.Context(), kind, text, images, docs)
	if err != nil && id != 0 {
		err = fmt.Errorf("issue #%d filed; uploads: %w", id, err)
	}

	if err != nil {
		s.posted(w, err, "")

		return
	}

	s.filed(w, id)
}

// chatNew runs the `chat` page command with the uploads stored and their paths added to its text.
func (s *Server) chatNew(w http.ResponseWriter, r *http.Request) {
	const cmd = "chat"

	c, ok := s.hub.commands[cmd]
	if !ok {
		s.refuse(w, cmd, "bad command: "+cmd)

		return
	}

	args := map[string]json.RawMessage{}
	if err := json.Unmarshal([]byte(r.PostFormValue("args")), &args); err != nil {
		s.refuse(w, cmd, "bad command: "+cmd+": args are not a JSON object")

		return
	}

	images, docs, err := uploadedBlobs(r)
	if err != nil {
		s.answer(w, http.StatusBadRequest, err.Error())

		return
	}

	if s.desk == nil {
		s.answer(w, http.StatusServiceUnavailable, errNoDesk.Error())

		return
	}

	paths, err := s.desk.ChatFiles(images, docs)
	if err != nil {
		s.posted(w, err, "")

		return
	}

	if len(paths) > 0 {
		var text string
		if raw, ok := args["text"]; ok {
			if err := json.Unmarshal(raw, &text); err != nil {
				s.refuse(w, cmd, "bad command: "+cmd+": text is not a string")

				return
			}
		}

		raw, err := json.Marshal(text + bus.FilesMark + strings.Join(paths, ", "))
		if err != nil {
			s.answer(w, http.StatusInternalServerError, err.Error())

			return
		}

		args["text"] = raw
	}

	s.runCommand(w, cmd, &c, args)
}

// posted answers a post: bad uploads are the user's, other errors patrol's.
func (s *Server) posted(w http.ResponseWriter, err error, done string) {
	switch {
	case isCommentInput(err):
		s.answer(w, http.StatusBadRequest, err.Error())
	case err != nil:
		s.answer(w, http.StatusInternalServerError, err.Error())
	default:
		s.answer(w, http.StatusOK, done)
	}
}

// issueComment is the user's comment on an issue, with screenshots (image) and documents (doc).
func (s *Server) issueComment(w http.ResponseWriter, r *http.Request) {
	if onPhone(r.Context()) {
		s.phoneIssueComment(w, r)

		return
	}

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	text := strings.TrimSpace(r.PostFormValue("text"))

	if err != nil || id <= 0 || len(text) > maxSay || !utf8.ValidString(text) {
		s.answer(w, http.StatusBadRequest, "bad comment")

		return
	}

	if s.desk == nil {
		s.answer(w, http.StatusServiceUnavailable, errNoDesk.Error())

		return
	}

	images, docs, err := uploadedBlobs(r)
	if err != nil {
		s.answer(w, http.StatusBadRequest, err.Error())

		return
	}

	_, err = s.desk.CommentIssue(r.Context(), id, text, images, docs)
	s.commentDone(w, r, id, err)
}

func (s *Server) commentDone(w http.ResponseWriter, r *http.Request, id int64, err error) {
	switch {
	case errors.Is(err, tracker.ErrNoItem):
		s.answer(w, http.StatusNotFound, err.Error())
	case isCommentInput(err), errors.Is(err, tracker.ErrInvalid):
		s.answer(w, http.StatusBadRequest, err.Error())
	case err != nil:
		s.answer(w, http.StatusInternalServerError, err.Error())
	default:
		s.noteUserAct(r.Context(), actComment, onIssue+strconv.FormatInt(id, 10))
		s.answer(w, http.StatusOK, fmt.Sprintf("issue #%d commented", id))
	}
}

func uploadedBlobs(r *http.Request) (images, docs []tracker.Blob, err error) {
	if r.MultipartForm == nil {
		return nil, nil, nil
	}

	if images, err = readBlobs(r.MultipartForm.File["image"]); err != nil {
		return nil, nil, err
	}

	docs, err = readBlobs(r.MultipartForm.File["doc"])

	return images, docs, err
}

func isCommentInput(err error) bool {
	for _, bad := range []error{tracker.ErrImageType, tracker.ErrImageSize, tracker.ErrImageCount,
		tracker.ErrDocType, tracker.ErrDocSize, tracker.ErrDocCount} {
		if errors.Is(err, bad) {
			return true
		}
	}

	return false
}

// readBlobs reads the uploads, each capped one byte over the larger limit so the steward's check refuses it.
func readBlobs(headers []*multipart.FileHeader) ([]tracker.Blob, error) {
	var out []tracker.Blob

	for _, h := range headers {
		f, err := h.Open()
		if err != nil {
			return nil, fmt.Errorf("open %s: %w", h.Filename, err)
		}

		data, err := io.ReadAll(io.LimitReader(f, tracker.MaxImage+1))
		_ = f.Close()

		if err != nil {
			return nil, fmt.Errorf("read %s: %w", h.Filename, err)
		}

		out = append(out, tracker.Blob{Name: h.Filename, Data: data})
	}

	return out, nil
}

// taskComment is the user's note to a task's planner, with screenshots (image) and documents (doc).
func (s *Server) taskComment(w http.ResponseWriter, r *http.Request) {
	key, text := r.PathValue("key"), strings.TrimSpace(r.PostFormValue("text"))
	if !taskKeyArg.MatchString(key) || len(text) > maxSay || !utf8.ValidString(text) {
		s.answer(w, http.StatusBadRequest, "bad comment")

		return
	}

	if s.desk == nil {
		s.answer(w, http.StatusServiceUnavailable, errNoDesk.Error())

		return
	}

	images, docs, err := uploadedBlobs(r)
	if err != nil {
		s.answer(w, http.StatusBadRequest, err.Error())

		return
	}

	if text == "" && len(images)+len(docs) == 0 {
		s.answer(w, http.StatusBadRequest, "empty comment")

		return
	}

	err = s.desk.CommentTask(r.Context(), key, text, images, docs)
	if err == nil {
		s.noteUserAct(r.Context(), actComment, onTask+key)
	}

	s.posted(w, err, key+": sent to the planner")
}

// sharedFile serves one of a task's shared files; a document goes out as text.
func (s *Server) sharedFile(w http.ResponseWriter, r *http.Request) {
	if s.desk == nil || !taskKeyArg.MatchString(r.PathValue("key")) {
		http.NotFound(w, r)

		return
	}

	path, image := s.desk.SharedFile(r.PathValue("key"), r.PathValue("name"))
	if path == "" {
		http.NotFound(w, r)

		return
	}

	b, err := os.ReadFile(path)
	if err != nil {
		http.NotFound(w, r)

		return
	}

	mime := mimeText
	if image {
		mime = http.DetectContentType(b)
	}

	writeStored(w, mime, b)
}

func (s *Server) issueDiff(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "bad issue", http.StatusBadRequest)

		return
	}

	s.reply(w, r, func(ctx context.Context) (any, error) { return s.desk.IssueDiff(ctx, id) })
}

func (s *Server) issueView(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "bad issue", http.StatusBadRequest)

		return
	}

	s.reply(w, r, func(ctx context.Context) (any, error) { return s.desk.IssueView(ctx, id) })
}

// issueBanter serves the page of an item's banter below the cursor `before`.
func (s *Server) issueBanter(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "bad issue", http.StatusBadRequest)

		return
	}

	before := r.URL.Query().Get("before")
	if _, err = BanterBefore(before); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)

		return
	}

	s.reply(w, r, func(ctx context.Context) (any, error) { return s.desk.IssueBanter(ctx, id, before) })
}

// areaBanter serves the page of an agent's banter below the cursor `before`.
func (s *Server) areaBanter(w http.ResponseWriter, r *http.Request) {
	agent, before := r.PathValue("agent"), r.URL.Query().Get("before")
	if !areaArg.MatchString(agent) {
		http.Error(w, "bad agent", http.StatusBadRequest)

		return
	}

	if _, err := BanterBefore(before); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)

		return
	}

	s.reply(w, r, func(ctx context.Context) (any, error) { return s.desk.AreaBanter(ctx, agent, before) })
}

// itemDocs serves every version of one kind of an item's documents, a groom's with what each changed.
func (s *Server) itemDocs(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "bad issue", http.StatusBadRequest)

		return
	}

	kind := r.PathValue("kind")
	if !slices.Contains([]string{tracker.DocGroom, tracker.DocPlan, tracker.DocResult, tracker.DocSpec, tracker.DocThreads,
		tracker.DocDescription}, kind) {
		http.Error(w, "bad kind", http.StatusBadRequest)

		return
	}

	s.reply(w, r, func(ctx context.Context) (any, error) { return s.desk.ItemDocs(ctx, id, kind) })
}

// areaMessage reads a message for an agent: its text, screenshots and documents; ok false once it has answered.
func (s *Server) areaMessage(w http.ResponseWriter, r *http.Request) (text string, images, docs []tracker.Blob, ok bool) {
	text = strings.TrimSpace(r.PostFormValue("text"))
	if !areaArg.MatchString(r.PathValue("agent")) || len(text) > maxSay || !utf8.ValidString(text) {
		s.answer(w, http.StatusBadRequest, "bad message")

		return "", nil, nil, false
	}

	images, docs, err := uploadedBlobs(r)
	if err != nil {
		s.answer(w, http.StatusBadRequest, err.Error())

		return "", nil, nil, false
	}

	if text == "" && len(images)+len(docs) == 0 {
		s.answer(w, http.StatusBadRequest, "empty message")

		return "", nil, nil, false
	}

	return text, images, docs, true
}

// areaSay is the user's message to an agent, with screenshots (image) and documents (doc).
func (s *Server) areaSay(w http.ResponseWriter, r *http.Request) {
	if s.desk == nil {
		s.answer(w, http.StatusServiceUnavailable, errNoDesk.Error())

		return
	}

	text, images, docs, ok := s.areaMessage(w, r)
	if !ok {
		return
	}

	agent := r.PathValue("agent")
	err := s.desk.SayArea(r.Context(), agent, text, images, docs)

	switch {
	case errors.Is(err, ErrNoArea):
		s.answer(w, http.StatusNotFound, err.Error())
	case err == nil:
		s.noteUserAct(r.Context(), actComment, onArea+agent)
		s.answer(w, http.StatusOK, agent+": sent")
	default:
		s.posted(w, err, "")
	}
}

// areaFile serves file n of an agent message; id and n are digits, so no request text reaches a path.
func (s *Server) areaFile(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 63)
	n, err2 := strconv.ParseUint(r.PathValue("n"), 10, 31)

	if s.desk == nil || err != nil || err2 != nil {
		http.NotFound(w, r)

		return
	}

	path, kind := s.desk.AreaFile(int64(id), int(n))
	serveStored(w, r, path, kind)
}

// deliveryFile serves file n of a delivery; id and n are digits, so no request text reaches a path.
func (s *Server) deliveryFile(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 63)
	n, err2 := strconv.ParseUint(r.PathValue("n"), 10, 31)

	if s.desk == nil || err != nil || err2 != nil {
		http.NotFound(w, r)

		return
	}

	path, kind := s.desk.DeliveryFile(int64(id), int(n))
	serveStored(w, r, path, kind)
}

// issueFile serves one stored file by its artifact id; id and aid are digits, so no request text reaches a path.
func (s *Server) issueFile(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 63)
	aid, err2 := strconv.ParseUint(r.PathValue("aid"), 10, 63)

	if s.desk == nil || err != nil || err2 != nil {
		http.NotFound(w, r)

		return
	}

	path, kind := s.desk.IssueFile(int64(id), int64(aid))
	serveStored(w, r, path, kind)
}

// serveStored answers with the file at path: an image by its sniffed type, a doc as text; 404 for no path or file.
func serveStored(w http.ResponseWriter, r *http.Request, path, kind string) {
	if path == "" {
		http.NotFound(w, r)

		return
	}

	b, err := os.ReadFile(path)
	if err != nil {
		http.NotFound(w, r)

		return
	}

	mime := http.DetectContentType(b)
	if kind == tracker.ArtDoc {
		mime = mimeText
	}

	writeStored(w, mime, b)
}

// writeStored sends stored file bytes under a CSP that runs no script; any type but a raster image goes out as text.
func writeStored(w http.ResponseWriter, mime string, b []byte) {
	switch mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
	default:
		mime = mimeText
	}

	h := w.Header()
	h.Set("Content-Type", mime)
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox; frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cache-Control", "no-store")

	_, _ = w.Write(b) //nolint:gosec // text/plain or a raster image, under a sandbox CSP
}

func (s *Server) reply(w http.ResponseWriter, r *http.Request, get func(context.Context) (any, error)) {
	if s.desk == nil {
		http.Error(w, errNoDesk.Error(), http.StatusServiceUnavailable)

		return
	}

	v, err := get(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)

		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, v)
}

const epochScript = `<script>(function(v){var k="patrol-preview:epoch";` +
	`if(localStorage.getItem(k)!==v){localStorage.clear();localStorage.setItem(k,v)}})("%s")</script>`

var hexValue = regexp.MustCompile(`^[0-9a-f]+$`)

// showApp serves the page's single-page app; its routes live in the URL fragment.
func (s *Server) showApp(w http.ResponseWriter, r *http.Request) {
	if s.dashboard == nil {
		http.Error(w, "patrol is not running", http.StatusServiceUnavailable)

		return
	}

	b, err := fs.ReadFile(s.page, "index.html")
	if err != nil {
		http.Error(w, "the page is not built: npm run build in ui/", http.StatusInternalServerError)

		return
	}

	head := s.entryMeta(r.Context()) + `<link rel="stylesheet" href="/patrol/theme.css">`
	// A classic inline script runs ahead of the deferred entry module.
	if s.epoch != nil {
		if v := s.epoch(); hexValue.MatchString(v) {
			head = fmt.Sprintf(epochScript, v) + head
		}
	}

	if s.open {
		head = `<meta name="patrol-fixture">` + head
	}

	b = bytes.Replace(b, []byte("</head>"), []byte(head+"</head>"), 1)

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
}

func (s *Server) asset(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, appPrefix) {
		s.appFile(w, r)

		return
	}

	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	http.StripPrefix("/patrol/", http.FileServerFS(s.page)).ServeHTTP(w, r)
}
