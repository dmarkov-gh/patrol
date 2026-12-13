package web

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/tracker"
)

// phoneGone is the one answer for an issue or file a phone may not read, whatever the reason.
const phoneGone = "not found"

var shotNames = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

type (
	// PhoneIssue is an open issue as a phone reads it. Each field is named here, never taken over from a tracker type.
	PhoneIssue struct {
		ID        int64           `json:"id"`
		Title     string          `json:"title"`
		Body      string          `json:"body,omitempty"`
		Category  string          `json:"category,omitempty"`
		Size      string          `json:"size,omitempty"`
		State     string          `json:"state"`
		Step      string          `json:"step,omitempty"` // the step that runs now
		Wait      string          `json:"wait,omitempty"`
		Created   int64           `json:"created"`
		FromPhone bool            `json:"from_phone,omitempty"`
		Triage    *PhoneReport    `json:"triage,omitempty"`
		Groom     *PhoneReport    `json:"groom,omitempty"`
		DoneWhen  []string        `json:"done_when"`
		Steps     []PhoneStep     `json:"steps"` // oldest first
		Asks      []PhoneQuestion `json:"asks"`  // oldest first, the actions asked of the user included
		Comments  []PhoneComment  `json:"comments"`
		Shots     []PhoneShot     `json:"shots"`
	}

	// PhoneReport is what the latest ended run of a step reported.
	PhoneReport struct {
		At     int64  `json:"at"`
		Result string `json:"result"`
		Text   string `json:"text"`
	}

	PhoneStep struct {
		ID      int64  `json:"id"`
		Step    string `json:"step"`
		Attempt int    `json:"attempt"`
		Round   int    `json:"round"`
		Result  string `json:"result,omitempty"`
		Started int64  `json:"started"`
		Ended   int64  `json:"ended,omitempty"`
	}

	// PhoneQuestion is an ask; Answered without a key and a text is one closed unanswered.
	PhoneQuestion struct {
		ID         int64         `json:"id"`
		At         int64         `json:"at"`
		Step       int64         `json:"step,omitempty"`
		Question   string        `json:"question"`
		Options    []PhoneOption `json:"options"`
		Answered   int64         `json:"answered,omitempty"`
		AnswerKey  string        `json:"answer_key,omitempty"` // an option's key, or the state an action ended in
		AnswerText string        `json:"answer_text,omitempty"`
		Refused    string        `json:"refused,omitempty"`    // why a phone answers none of it
		ShotsHash  string        `json:"shots_hash,omitempty"` // of the shots an open mockup ask follows; its answer carries it
		Land       *PhoneLand    `json:"land,omitempty"`       // of an open land ask
	}

	PhoneOption struct {
		Key     string `json:"key"`
		Label   string `json:"label"`
		Reply   bool   `json:"reply,omitempty"`   // takes a text
		Refused string `json:"refused,omitempty"` // why a phone may not answer with it
	}

	// PhoneLand is what a phone's Land would land; its answer carries Tree.
	PhoneLand struct {
		Refused string       `json:"-"`
		Tree    string       `json:"tree"`
		Behind  bool         `json:"behind,omitempty"` // main moved on: the checks run again first
		Files   []string     `json:"files"`
		Report  *PhoneReport `json:"report,omitempty"`
		Checks  *PhoneReport `json:"checks,omitempty"`
		Review  *PhoneReview `json:"review,omitempty"`
	}

	// PhoneReview counts the findings of the newest review round.
	PhoneReview struct {
		At       int64 `json:"at"`
		Blockers int   `json:"blockers"`
		Shoulds  int   `json:"shoulds"`
		Nits     int   `json:"nits"`
	}

	PhoneComment struct {
		ID        int64  `json:"id"`
		At        int64  `json:"at"`
		Author    string `json:"author"`
		Body      string `json:"body"`
		ReplyTo   int64  `json:"reply_to,omitempty"`
		FromPhone bool   `json:"from_phone,omitempty"`
	}

	// PhoneShot is a shot or mockup of the issue; Name is empty for an upload and for a name outside shotNames.
	PhoneShot struct {
		ID   int64  `json:"id"`
		Kind string `json:"kind"`
		Step int64  `json:"step,omitempty"`
		At   int64  `json:"at"`
		Name string `json:"name,omitempty"`
	}

	// PhoneRefusedReply refuses a phone's answer; Moved says what the phone showed is no longer so: read it again.
	PhoneRefusedReply struct {
		Reply `tstype:",extends"`

		Moved bool `json:"moved,omitempty"`
	}
)

// phoneIssueOf is v for a phone; false for an item that is settled or no issue.
func phoneIssueOf(v *tracker.ItemView) (PhoneIssue, bool) {
	if v.Kind != tracker.KindIssue || !v.Open() {
		return PhoneIssue{}, false
	}

	out := PhoneIssue{ID: v.ID, Title: v.Title, Body: v.Body, Category: string(v.Category), Size: v.Size, State: string(v.State),
		Wait: phoneWait(v), Created: v.Created, FromPhone: v.FromPhone, Triage: phoneReport(v.Steps, tracker.StepTriage),
		Groom: phoneReport(v.Steps, tracker.StepGroom), DoneWhen: phoneDoneWhen(v.Docs[tracker.DocGroom]), Asks: phoneAsks(v)}

	for i := range v.Steps {
		st := &v.Steps[i]
		if st.Ended == 0 {
			out.Step = st.Step
		}

		out.Steps = append(out.Steps, PhoneStep{ID: st.ID, Step: st.Step, Attempt: st.Attempt, Round: st.Round, Result: st.Result,
			Started: st.Started, Ended: st.Ended})
	}

	for i := range v.Comments {
		c := &v.Comments[i]
		out.Comments = append(out.Comments, PhoneComment{ID: c.ID, At: c.At, Author: c.Author, Body: c.Body, ReplyTo: c.ReplyTo,
			FromPhone: c.FromPhone})
	}

	for i := range v.Artifacts {
		if a := &v.Artifacts[i]; phoneShows(a, v.ID) {
			out.Shots = append(out.Shots, PhoneShot{ID: a.ID, Kind: a.Kind, Step: a.Step, At: a.At, Name: shotName(a)})
		}
	}

	return out, true
}

// phoneWait is why a waiting issue waits, "" for any other; the item's own Wait may hold a step's raw output.
func phoneWait(v *tracker.ItemView) string {
	if v.Waiting.Reason == "" {
		return ""
	}

	ref := cmp.Or(v.Waiting.Ref, strings.ReplaceAll(v.Waiting.Reason, "_", " "))

	return "waits for " + strings.TrimPrefix(ref, "waits for ")
}

func phoneReport(steps []tracker.Step, step string) *PhoneReport {
	for i := range slices.Backward(steps) {
		if st := &steps[i]; st.Step == step && st.Ended != 0 {
			return &PhoneReport{At: st.Ended, Result: st.Result, Text: st.Output.Report}
		}
	}

	return nil
}

func phoneDoneWhen(doc json.RawMessage) []string {
	var g struct {
		DoneWhen []string `json:"done_when"`
	}

	if len(doc) == 0 || json.Unmarshal(doc, &g) != nil {
		return nil
	}

	return g.DoneWhen
}

// phoneAsks are the questions and the actions put to the user; an action's command and dir stay on the Mac.
func phoneAsks(v *tracker.ItemView) []PhoneQuestion {
	var out []PhoneQuestion

	for i := range v.Asks {
		a := &v.Asks[i]

		q := PhoneQuestion{ID: a.ID, At: a.At, Step: a.Step, Question: a.Question, Answered: a.Answered, AnswerText: a.AnswerText}
		if tracker.AnsweredAsk(a) {
			q.AnswerKey = a.AnswerKey
		}

		for k := range a.Options {
			o := &a.Options[k]
			q.Options = append(q.Options, PhoneOption{Key: o.Key, Label: o.Label, Reply: o.Action == tracker.ActReply})
		}

		out = append(out, q)
	}

	for i := range v.Actions {
		a := &v.Actions[i]
		if a.Agent != "" {
			continue
		}

		q := PhoneQuestion{ID: a.ID, At: a.At, Question: a.Text, Answered: a.AnsweredAt, AnswerText: a.Answer}
		if a.AnsweredAt != 0 {
			q.AnswerKey = a.State
		}

		out = append(out, q)
	}

	slices.SortStableFunc(out, func(x, y PhoneQuestion) int { return cmp.Compare(x.At, y.At) })

	return out
}

// phoneShows says a phone may read artifact a of issue id.
func phoneShows(a *tracker.Artifact, id int64) bool {
	return a.Item == id && (a.Kind == tracker.ArtShot || a.Kind == tracker.ArtMockup)
}

// shotName is the bare file name of a step's shot, "" for an upload or a name outside shotNames.
func shotName(a *tracker.Artifact) string {
	base := filepath.Base(a.Path)

	name := strings.TrimSuffix(base, filepath.Ext(base))
	if a.Step == 0 || !shotNames.MatchString(name) {
		return ""
	}

	return name
}

// phoneView is the open issue the request's path names, whole and for a phone; nil once it has answered the request itself.
func (s *Server) phoneView(w http.ResponseWriter, r *http.Request) (*tracker.ItemView, *PhoneIssue) {
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 63)
	if err != nil || s.desk == nil {
		http.Error(w, phoneGone, http.StatusNotFound)

		return nil, nil
	}

	v, err := s.desk.IssueView(r.Context(), int64(id))
	if err != nil && !errors.Is(err, tracker.ErrNoItem) {
		fmt.Fprintln(s.log, "web: read a phone's issue:", err)
		http.Error(w, "the issue did not load", http.StatusInternalServerError)

		return nil, nil
	}

	issue, ok := phoneIssueOf(&v)
	if err != nil || !ok {
		http.Error(w, phoneGone, http.StatusNotFound)

		return nil, nil
	}

	return &v, &issue
}

// phoneAnswerable fills what each open question of v needs for a phone's answer, or why it takes none.
func (s *Server) phoneAnswerable(ctx context.Context, v *tracker.ItemView, issue *PhoneIssue) {
	for i := range issue.Asks {
		q := &issue.Asks[i]

		k := slices.IndexFunc(v.Asks, func(a tracker.Ask) bool { return a.ID == q.ID && a.Answered == 0 })
		if k < 0 {
			continue
		}

		a := &v.Asks[k]
		step := stepOf(v, a.Step)

		for o := range q.Options {
			if err := tracker.PhoneMay(v.Kind, step, a.Options, q.Options[o].Key); err != nil {
				q.Options[o].Refused = err.Error()
			}
		}

		switch {
		case tracker.MockupAsk(step, a.Options):
			hash, err := shotsHash(v, a.Step)
			if err != nil {
				q.Refused = err.Error()
			}

			q.ShotsHash = hash
		case tracker.LandAsk(a.Options):
			s.phoneLandOf(ctx, q)
		}
	}
}

// phoneLandOf fills the land of the open land ask q.
func (s *Server) phoneLandOf(ctx context.Context, q *PhoneQuestion) {
	l, err := s.desk.PhoneLand(ctx, q.ID)

	switch {
	case err != nil:
		fmt.Fprintln(s.log, "web: read a phone's land:", err)

		q.Refused = errPhoneLand.Error()
	case l.Refused != "":
		q.Refused = l.Refused
	default:
		q.Land = &l
	}
}

// stepOf is the name of the step id of v, "" for none.
func stepOf(v *tracker.ItemView, id int64) string {
	k := slices.IndexFunc(v.Steps, func(st tracker.Step) bool { return st.ID == id })
	if k < 0 {
		return ""
	}

	return v.Steps[k].Step
}

// shotsHash is the hash of the ids and contents of every shot of the step, refused when a phone cannot show one of them.
func shotsHash(v *tracker.ItemView, step int64) (string, error) {
	shots := slices.DeleteFunc(slices.Clone(v.Artifacts), func(a tracker.Artifact) bool {
		return a.Step != step || !phoneShows(&a, v.ID)
	})
	if len(shots) == 0 {
		return "", errPhoneNoShots
	}

	slices.SortFunc(shots, func(a, b tracker.Artifact) int { return cmp.Compare(a.ID, b.ID) })

	all := sha256.New()

	for i := range shots {
		b, _, ok := phoneImage(v, strconv.FormatInt(shots[i].ID, 10))
		if !ok {
			return "", errPhoneNoShots
		}

		fmt.Fprintf(all, "%d %x\n", shots[i].ID, sha256.Sum256(b))
	}

	return hex.EncodeToString(all.Sum(nil)), nil
}

func (s *Server) phoneIssue(w http.ResponseWriter, r *http.Request) {
	v, issue := s.phoneView(w, r)
	if issue == nil {
		return
	}

	s.phoneAnswerable(r.Context(), v, issue)

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, issue)
}

// phoneIssueFile serves a shot or mockup of an open issue that is a png or jpeg by its content.
func (s *Server) phoneIssueFile(w http.ResponseWriter, r *http.Request) {
	v, _ := s.phoneView(w, r)
	if v == nil {
		return
	}

	b, mime, ok := phoneImage(v, r.PathValue("aid"))
	if !ok {
		http.Error(w, phoneGone, http.StatusNotFound)

		return
	}

	writeStored(w, mime, b)
}

func phoneImage(v *tracker.ItemView, aid string) (b []byte, mime string, ok bool) {
	i := slices.IndexFunc(v.Artifacts, func(a tracker.Artifact) bool {
		return strconv.FormatInt(a.ID, 10) == aid && phoneShows(&a, v.ID)
	})
	if i < 0 {
		return nil, "", false
	}

	b, err := os.ReadFile(v.Artifacts[i].Path)
	if err != nil {
		return nil, "", false
	}

	mime = http.DetectContentType(b)

	return b, mime, slices.Contains([]string{"png", "jpeg"}, strings.TrimPrefix(mime, "image/"))
}
