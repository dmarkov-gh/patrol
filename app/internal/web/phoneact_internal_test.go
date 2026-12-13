package web

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/bus"
	"patrol/internal/features"
	"patrol/internal/journal"
	"patrol/internal/remote"
	"patrol/internal/remote/remotetest"
	"patrol/internal/store"
	"patrol/internal/tracker"
)

const otherToken = "tok-other"

// phoneRig is a server with the phones of phoneToken and otherToken paired on serve, each with its passkey in keys; each
// request comes by the transport of side, a minute after the last.
type phoneRig struct {
	s    *Server
	side *phoneSide
	db   *sql.DB
	desk *fakeDesk
	j    *memJournal
	ran  []string
	keys map[string]*remotetest.Key
}

func phoneSeeded(t *testing.T) *phoneRig {
	t.Helper()

	db := devicesDB(t)
	rig := &phoneRig{s: seeded(t), side: serveSide(), db: db, desk: &fakeDesk{}, j: &memJournal{}, keys: map[string]*remotetest.Key{}}

	for _, token := range []string{phoneToken, otherToken} {
		addDevice(t, db, token, time.Hour, time.Hour, false)
		rig.keys[token] = addPasskey(t, db, token)
	}

	withDevices(rig.s, db, rig.j)
	rig.s.OnDesk(rig.desk)
	rig.s.OnDashboard(func(Want) Dashboard { return Dashboard{} }, func(cmd, arg, _ string) {
		rig.ran = append(rig.ran, strings.TrimSpace(cmd+" "+arg))
	})

	task, id, ids := features.Field("task", features.ArgTask), features.Field("id", features.ArgID), features.Field("ids", features.ArgIDs)
	rig.s.SetModules([]features.Command{
		features.PageCommand(cmdDeliveryRead, ids).OnTailnet(),
		features.PageCommand(cmdReviewSeen, ids).OnTailnet(),
		features.PageCommand(cmdSeen, task, features.Field("upto", features.ArgID).Opt()).OnTailnet(),
		features.PageCommand(cmdDesignApprove, task, features.Field("hash", features.ArgDigest).Opt()).OnTailnet(),
		features.PageCommand(cmdAreaAsk, id, features.Enum(actAnswer, "done", "refused", "reply"),
			features.Field("text", features.ArgText).Opt()).OnTailnet(),
		features.PageCommand("unchecked").OnTailnet(),
		features.PageCommand("sample-recheck"),
	}, nil)

	now := time.Now()

	rig.clock(func() time.Time {
		now = now.Add(phoneWindow)

		return now
	})

	return rig
}

// clock gives every limit of a phone's requests now.
func (rig *phoneRig) clock(now func() time.Time) {
	for _, l := range []*phoneLimit{rig.s.phone, rig.s.challenges, rig.s.phoneIssues, rig.s.phoneComments} {
		l.now = now
	}
}

// unsigned sends form from the phone of token with the transport's page token and no passkey assertion.
func (rig *phoneRig) unsigned(t *testing.T, token, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()

	form = maps.Clone(form)
	form.Set("t", rig.s.TailnetToken(rig.side.t.Name))

	return rig.side.send(rig.s, rig.side.phone(t, http.MethodPost, path, form, deviceOfToken(token)))
}

// challenge asks for the challenge of posting form to path.
func (rig *phoneRig) challenge(t *testing.T, token, path string, form url.Values) (string, *httptest.ResponseRecorder) {
	t.Helper()

	form = maps.Clone(form)
	form.Set(fieldPath, path)

	w := rig.unsigned(t, token, webauthnChallengePath, form)

	return passkeyAnswerOf(t, w).Challenge, w
}

// signed is form with the assertion of challenge by the passkey of token.
func (rig *phoneRig) signed(t *testing.T, token, challenge string, form url.Values) url.Values {
	t.Helper()

	a := rig.keys[token].Assert(t, rig.side.t.Host, challenge, rig.side.named)
	form = maps.Clone(form)

	for name, b := range map[string][]byte{fieldCredential: a.Credential, fieldClient: a.ClientData, fieldAuth: a.AuthData,
		fieldSignature: a.Signature} {
		form.Set(name, base64.RawURLEncoding.EncodeToString(b))
	}

	return form
}

// post does an action as the phone of token does: it signs the action's challenge, then sends form to path.
func (rig *phoneRig) post(t *testing.T, token, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()

	challenge, w := rig.challenge(t, token, path, form)
	if w.Code != http.StatusOK {
		return w
	}

	return rig.unsigned(t, token, path, rig.signed(t, token, challenge, form))
}

// wantUnsigned fails unless the action without an assertion gets 403 and reaches neither the desk nor the commands.
func (rig *phoneRig) wantUnsigned(t *testing.T, path string, form url.Values) {
	t.Helper()

	if w := rig.unsigned(t, phoneToken, path, form); w.Code != http.StatusForbidden || len(rig.ran)+len(rig.desk.said) > 0 {
		t.Errorf("%s unsigned: %d %q, ran %q, desk %q", path, w.Code, w.Body.String(), rig.ran, rig.desk.said)
	}

	rig.wantRefused(t, remote.RefusedPasskey)
}

type passkeyAnswer struct {
	OK         bool   `json:"ok"`
	Flash      string `json:"flash"`
	Challenge  string `json:"challenge"`
	RP         string `json:"rp"`
	Handle     string `json:"handle"`
	Name       string `json:"name"`
	Credential string `json:"credential"`
}

func passkeyAnswerOf(t *testing.T, w *httptest.ResponseRecorder) passkeyAnswer {
	t.Helper()

	var a passkeyAnswer
	if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
		t.Fatalf("%d %q: %v", w.Code, w.Body.String(), err)
	}

	return a
}

func (rig *phoneRig) command(t *testing.T, cmd, args string) *httptest.ResponseRecorder {
	t.Helper()

	return rig.post(t, phoneToken, "/patrol/"+cmd, url.Values{"args": {args}})
}

type actEventPayload struct {
	Action  string `json:"action"`
	Target  string `json:"target"`
	Outcome string `json:"outcome"`
	ID      string `json:"id"`
	Login   string `json:"login"`
	Node    string `json:"node"`
	Reason  string `json:"reason"`
	Device  int64  `json:"device"`
}

// wantAct fails unless the newest remote.act is action on target with outcome, naming the phone.
func (rig *phoneRig) wantAct(t *testing.T, action, target, outcome string) actEventPayload {
	t.Helper()

	e, ok := rig.last(t, remote.KindAct)
	if !ok || e.Action != action || e.Target != target || e.Outcome != outcome {
		t.Errorf("%s on %s: event %+v", action, target, e)
	}

	if e.Device == 0 || e.Login != phoneLogin || e.Node == "" {
		t.Errorf("%s on %s: the event names no phone: %+v", action, target, e)
	}

	return e
}

func (rig *phoneRig) wantRefused(t *testing.T, reason string) {
	t.Helper()

	if e, ok := rig.last(t, remote.KindRefused); !ok || e.Reason != reason {
		t.Errorf("refusal event %+v, want %s", e, reason)
	}
}

// last is the payload of the newest event of kind, after which no event of it is left.
func (rig *phoneRig) last(t *testing.T, kind string) (actEventPayload, bool) {
	t.Helper()

	var p actEventPayload

	for i := len(rig.j.events) - 1; i >= 0; i-- {
		if rig.j.events[i].Kind != kind {
			continue
		}

		if err := json.Unmarshal(rig.j.events[i].Payload, &p); err != nil {
			t.Fatal(err)
		}

		rig.j.events = nil

		return p, true
	}

	return p, false
}

func TestPhoneCommands(t *testing.T) {
	t.Parallel()

	rig := phoneSeeded(t)
	rig.desk.asks = map[int64]PhoneAsk{
		1: {Open: true, Action: true},
		2: {Open: true, Action: true, Command: "git rebase main"},
		3: {Open: true, Action: true, Bind: "before:code", Item: 7},
		4: {Open: true, Task: "DEMO-1"},
	}

	hash := strings.Repeat("0a", 32)

	for _, c := range []struct{ cmd, args, ran, target string }{
		{cmdDeliveryRead, `{"ids":[4,5]}`, "delivery-read 4 5", "delivery:4 delivery:5"},
		{cmdReviewSeen, `{"ids":[7]}`, "review-seen 7", "review:7"},
		{cmdSeen, `{"task":"DEMO-1","upto":12}`, "seen DEMO-1 12", "task:DEMO-1"},
		{cmdDesignApprove, `{"task":"DEMO-1","hash":"` + hash + `"}`, "design-approve DEMO-1 " + hash, "task:DEMO-1"},
		{cmdAreaAsk, `{"id":2,"answer":"refused"}`, "area-ask 2 refused", "ask:2"},
		{cmdAreaAsk, `{"id":3,"answer":"reply","text":"not yet"}`, "area-ask 3 reply -- not yet", "ask:3"},
		{cmdAreaAsk, `{"id":1,"answer":"done"}`, "area-ask 1 done", "ask:1"},
	} {
		rig.wantUnsigned(t, "/patrol/"+c.cmd, url.Values{"args": {c.args}})

		w := rig.command(t, c.cmd, c.args)
		if w.Code != http.StatusOK || len(rig.ran) != 1 || rig.ran[0] != c.ran {
			t.Errorf("%s %s: %d %q, ran %q, want %q", c.cmd, c.args, w.Code, w.Body.String(), rig.ran, c.ran)
		}

		rig.ran = nil

		if e := rig.wantAct(t, c.cmd, c.target, actSent); e.ID == "" {
			t.Errorf("%s %s: the event has no command id", c.cmd, c.args)
		}
	}

	for _, c := range []struct{ cmd, args string }{
		{cmdSeen, `{"task":"DEMO-1"}`},
		{cmdDesignApprove, `{"task":"DEMO-1"}`},
		{cmdDesignApprove, `{"task":"DEMO-1","hash":"-"}`},
		{cmdAreaAsk, `{"id":2,"answer":"done"}`},
		{cmdAreaAsk, `{"id":3,"answer":"done"}`},
		{cmdAreaAsk, `{"id":4,"answer":"done"}`},
		{cmdAreaAsk, `{"id":9,"answer":"done"}`},
		{cmdAreaAsk, `{"id":1,"answer":"reply","text":"` + strings.Repeat("a", phoneText+1) + `"}`},
		{"unchecked", `{}`},
	} {
		w := rig.command(t, c.cmd, c.args)
		if w.Code != http.StatusForbidden || len(rig.ran) > 0 {
			t.Errorf("%s %s: %d %q, ran %q, want a refusal", c.cmd, c.args, w.Code, w.Body.String(), rig.ran)
		}

		rig.wantRefused(t, remote.RefusedAction)
	}

	if w := rig.command(t, "sample-recheck", `{}`); w.Code != http.StatusForbidden || len(rig.ran) > 0 {
		t.Errorf("a command off the tailnet: %d %q, ran %q, want a refusal", w.Code, w.Body.String(), rig.ran)
	}
}

func TestPhoneAnswers(t *testing.T) {
	t.Parallel()

	options := func(actions ...string) bus.QuestionBlock {
		q := bus.QuestionBlock{Text: "?", Free: true, Options: []bus.Option{{Key: "plain", Label: "plain"}}}
		for _, a := range actions {
			q.Options = append(q.Options, bus.Option{Key: a, Label: a, Action: a})
		}

		return q
	}
	all := options(tracker.ActApprove, tracker.ActReply, tracker.ActDrop, tracker.ActContinue, tracker.ActAccept, tracker.ActShip,
		tracker.ActPost)
	land := options(tracker.ActLand, tracker.ActReply, tracker.ActDrop)
	land.Options = append(land.Options, bus.Option{Key: "Land and reload", Label: "reload", Action: tracker.ActLand, Switch: true})
	required := options(tracker.ActLand)
	required.Options = append(required.Options, bus.Option{Key: "Land and reload", Label: "reload", Action: tracker.ActLand, Switch: true,
		On: true, Required: true})

	rig := phoneSeeded(t)
	rig.desk.asks = map[int64]PhoneAsk{
		11: {Item: 7, Kind: tracker.KindIssue, Step: tracker.StepGroom, Open: true, Question: all},
		12: {Item: 7, Kind: tracker.KindIssue, Step: tracker.StepMockup, Open: true, Question: all},
		13: {Item: 7, Kind: tracker.KindIssue, Step: tracker.StepReview, Open: true, Question: all},
		14: {Item: 7, Kind: tracker.KindIssue, Step: tracker.StepGroom, Question: all},
		15: {Item: 7, Open: true, Action: true},
		16: {Item: 7, Kind: tracker.KindIssue, Step: tracker.StepReview, Open: true, Question: land},
		17: {Item: 7, Kind: tracker.KindIssue, Step: tracker.StepReview, Open: true, Question: land},
		18: {Item: 7, Kind: tracker.KindIssue, Step: tracker.StepReview, Open: true, Question: required},
		19: {Item: 8, Kind: tracker.KindPart, Step: tracker.StepReview, Open: true, Question: all},
		21: {Task: "DEMO-1", Open: true, Question: all},
	}
	rig.desk.lands = map[int64]PhoneLand{16: {Tree: "t1"}, 17: {Refused: "the change touches app/internal/web/"}, 18: {Tree: "t1"}}

	mockup := tracker.ItemView{ID: 7, Kind: tracker.KindIssue, State: tracker.StateAsking,
		Steps: []tracker.Step{{ID: 70, Step: tracker.StepMockup, Ended: 1}}, Asks: []tracker.Ask{{ID: 12, Step: 70}},
		Artifacts: []tracker.Artifact{
			{ID: 1, Item: 7, Step: 70, Kind: tracker.ArtMockup, Path: storedFileOf(t, "after.png", pngBytes)},
			{ID: 2, Item: 7, Step: 70, Kind: tracker.ArtShot, Path: storedFileOf(t, "before.jpg", jpegBytes)},
		}}
	rig.desk.views = map[int64]tracker.ItemView{7: mockup}

	shots, err := shotsHash(&mockup, 70)
	if err != nil {
		t.Fatal(err)
	}

	const (
		item = "/patrol/api/ask/"
		task = "/patrol/api/task/DEMO-1/ask/"
		said = "keep the secret retry"
	)

	long := strings.Repeat("ж", phoneText)

	seen := url.Values{"shots": {shots}}

	for _, c := range []struct {
		path, option, text, target string
		shown                      url.Values
		desk                       string
	}{
		{item + "11", tracker.ActApprove, "", "ask:11", nil, ""},
		{item + "11", tracker.ActReply, said, "ask:11", nil, ""},
		{item + "12", tracker.ActApprove, "", "ask:12", seen, `answer 12 approve ""`},
		{item + "12", tracker.ActReply, said, "ask:12", seen, `answer 12 reply "` + said + `"`},
		{item + "13", tracker.ActReply, said, "ask:13", nil, `answer 13 reply "` + said + `"`},
		{item + "13", tracker.ActContinue, "", "ask:13", nil, `answer 13 continue ""`},
		{item + "16", tracker.ActLand, "", "ask:16", url.Values{"tree": {"t1"}}, "land 16 land t1"},
		{task + "21", "plain", "", "task:DEMO-1", nil, ""},
		{task + "21", "", said, "task:DEMO-1", nil, ""},
		{task + "21", "", long, "task:DEMO-1", nil, ""},
	} {
		form := url.Values{"key": {c.option}, "text": {c.text}}
		maps.Copy(form, c.shown)
		rig.wantUnsigned(t, c.path, form)

		w := rig.post(t, phoneToken, c.path, form)
		if w.Code != http.StatusOK || len(rig.desk.said) != 1 || c.desk != "" && rig.desk.said[0] != c.desk {
			t.Errorf("%s %s: %d %q, desk %q", c.path, c.option, w.Code, w.Body.String(), rig.desk.said)
		}

		rig.desk.said = nil

		acts := 0

		for _, e := range rig.j.events {
			if e.Kind == remote.KindAct {
				acts++
			}
		}

		if acts != 1 {
			t.Errorf("%s %s: %d events of the phone's act, want one", c.path, c.option, acts)
		}

		// The answer opened no window: the same form needs its own assertion.
		events := rig.j.events
		rig.wantUnsigned(t, c.path, form)
		rig.j.events = events

		if !slices.ContainsFunc(rig.j.events, func(e journal.Event) bool { return e.Kind == "act.answer" }) {
			t.Errorf("%s %s: no act.answer in %+v", c.path, c.option, rig.j.events)
		}

		for _, e := range rig.j.events {
			if e.Kind == remote.KindAct && c.text != "" && strings.Contains(e.Text+string(e.Payload), c.text) {
				t.Errorf("%s: the event holds the text", c.path)
			}
		}

		rig.wantAct(t, actAnswer, c.target, answerOK)
	}

	for _, c := range []struct{ path, option, text string }{
		{item + "11", tracker.ActDrop, ""},
		{item + "11", "plain", ""},
		{item + "11", "unknown", ""},
		{item + "11", tracker.ActReply, long + "ж"},
		{item + "11", tracker.ActContinue, ""},
		{item + "12", tracker.ActApprove, ""},
		{item + "12", tracker.ActReply, said},
		{item + "13", tracker.ActApprove, ""},
		{item + "13", tracker.ActDrop, ""},
		{item + "13", tracker.ActAccept, ""},
		{item + "13", tracker.ActShip, ""},
		{item + "13", tracker.ActPost, ""},
		{item + "16", tracker.ActLand, ""},
		{item + "16", tracker.ActReply, said},
		{item + "16", tracker.ActDrop, ""},
		{item + "16", "Land and reload", ""},
		{item + "17", tracker.ActLand, ""},
		{item + "18", tracker.ActLand, ""},
		{item + "18", "Land and reload", ""},
		{item + "19", tracker.ActReply, said},
		{item + "14", tracker.ActApprove, ""},
		{item + "15", tracker.ActApprove, ""},
		{item + "21", "plain", ""},
		{item + "99", tracker.ActApprove, ""},
		{"/patrol/api/task/DEMO-2/ask/21", "plain", ""},
		{task + "11", tracker.ActApprove, ""},
		{task + "15", "", said},
		{task + "21", tracker.ActLand, ""},
		{task + "21", tracker.ActShip, ""},
		{task + "21", tracker.ActPost, ""},
		{task + "21", tracker.ActDrop, ""},
		{task + "21", "unknown", ""},
		{task + "21", "", long + "ж"},
	} {
		w := rig.post(t, phoneToken, c.path, url.Values{"key": {c.option}, "text": {c.text}})
		if w.Code != http.StatusForbidden || len(rig.desk.said) > 0 {
			t.Errorf("%s %q: %d %q, desk %q, want a refusal", c.path, c.option, w.Code, w.Body.String(), rig.desk.said)
		}

		rig.wantRefused(t, remote.RefusedAction)
	}

	rig.wantMoved(t, item, shots)
}

// wantMoved fails unless a form whose shots or tree are not what stands now is refused as moved, and reaches no desk.
func (rig *phoneRig) wantMoved(t *testing.T, item, shots string) {
	t.Helper()

	refused := func(name, ask string, form url.Values, moved bool) {
		t.Helper()

		w := rig.post(t, phoneToken, item+ask, form)

		var a PhoneRefusedReply
		if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
			t.Fatal(err)
		}

		if w.Code != http.StatusForbidden || a.Moved != moved || len(rig.desk.said) > 0 {
			t.Errorf("%s: %d %+v, desk %q; want a refusal, moved %t", name, w.Code, a, rig.desk.said, moved)
		}

		rig.wantRefused(t, remote.RefusedAction)
	}

	approve := url.Values{"key": {tracker.ActApprove}, "text": {""}, "shots": {shots}}

	refused("another tree", "16", url.Values{"key": {tracker.ActLand}, "tree": {"t0"}}, true)
	refused("a refused land", "17", url.Values{"key": {tracker.ActLand}, "tree": {"t1"}}, false)
	refused("a land that must reload", "18", url.Values{"key": {tracker.ActLand}, "tree": {"t1"}}, false)

	path := rig.desk.views[7].Artifacts[1].Path
	for name, body := range map[string]string{"a changed shot": jpegBytes + "1", "a shot of another type": gifBytes} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}

		refused(name, "12", approve, true)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	refused("a lost file", "12", approve, true)

	v := rig.desk.views[7]
	v.Artifacts = v.Artifacts[:1]
	rig.desk.views[7] = v

	refused("a missing shot", "12", approve, true)

	v.Artifacts = nil
	rig.desk.views[7] = v

	refused("no shots", "12", url.Values{"key": {tracker.ActApprove}, "shots": {""}}, true)
}

func TestPhoneMultipart(t *testing.T) {
	t.Parallel()

	rig := phoneSeeded(t)
	rig.desk.asks = map[int64]PhoneAsk{
		11: {Item: 7, Kind: tracker.KindIssue, Step: tracker.StepGroom, Open: true,
			Question: bus.QuestionBlock{Text: "?", Options: []bus.Option{{Key: "Go", Label: "Go", Action: tracker.ActApprove}}}},
		21: {Task: "DEMO-1", Open: true, Question: bus.QuestionBlock{Text: "?", Free: true}},
	}

	for _, path := range []string{"/patrol/api/ask/11", "/patrol/api/task/DEMO-1/ask/21", issueNewPath, "/patrol/api/issue/7/comment"} {
		for _, kind := range []string{"multipart/form-data; boundary=x", " Multipart/Form-Data; boundary=x"} {
			req := phone(t, http.MethodPost, path, url.Values{"t": {rig.s.TailnetToken(remote.TransportServe)}, "key": {"Go"}, "text": {"yes"}},
				&http.Cookie{Name: deviceCookie, Value: phoneToken}) //nolint:gosec // a request cookie
			req.Header.Set("Content-Type", kind)

			if w := onTailnet(rig.s, req); w.Code != http.StatusForbidden {
				t.Errorf("%s as %s: %d %q", path, kind, w.Code, w.Body.String())
			}

			rig.wantRefused(t, remote.RefusedAction)
		}

		big := url.Values{"key": {"Go"}, "text": {"yes"}, "pad": {strings.Repeat("a", phoneBody)}}
		if w := rig.post(t, phoneToken, path, big); w.Code == http.StatusOK {
			t.Errorf("%s over the body cap: %d", path, w.Code)
		}
	}

	if len(rig.desk.said) > 0 {
		t.Errorf("the desk got %q", rig.desk.said)
	}
}

func TestPhoneLimit(t *testing.T) {
	t.Parallel()

	rig := phoneSeeded(t)
	now := time.Now()

	rig.clock(func() time.Time { return now })

	read := url.Values{"args": {`{"ids":[4]}`}}

	for i := range phoneActs {
		path, want := "/patrol/"+cmdDeliveryRead, http.StatusOK
		if i%2 == 1 {
			path, want = "/patrol/unchecked", http.StatusForbidden
		}

		if w := rig.post(t, phoneToken, path, read); w.Code != want {
			t.Errorf("action %d: %d %q", i+1, w.Code, w.Body.String())
		}
	}

	rig.ran = nil

	if w := rig.post(t, phoneToken, "/patrol/"+cmdDeliveryRead, read); w.Code != http.StatusTooManyRequests || len(rig.ran) > 0 {
		t.Errorf("over the limit: %d %q, ran %q", w.Code, w.Body.String(), rig.ran)
	}

	rig.wantRefused(t, remote.RefusedLimit)

	if w := rig.post(t, otherToken, "/patrol/"+cmdDeliveryRead, read); w.Code != http.StatusOK {
		t.Errorf("the other phone: %d %q", w.Code, w.Body.String())
	}

	now = now.Add(phoneWindow)

	if w := rig.post(t, phoneToken, "/patrol/"+cmdDeliveryRead, read); w.Code != http.StatusOK {
		t.Errorf("after the minute: %d %q", w.Code, w.Body.String())
	}

	now = now.Add(phoneWindow)

	var last string

	for i := range phoneChallenges {
		c, w := rig.challenge(t, phoneToken, "/patrol/"+cmdDeliveryRead, read)
		if w.Code != http.StatusOK {
			t.Fatalf("challenge %d: %d %q", i+1, w.Code, w.Body.String())
		}

		last = c
	}

	if _, w := rig.challenge(t, phoneToken, "/patrol/"+cmdDeliveryRead, read); w.Code != http.StatusTooManyRequests {
		t.Errorf("challenges over the limit: %d %q", w.Code, w.Body.String())
	}

	rig.wantRefused(t, remote.RefusedLimit)

	if w := rig.unsigned(t, phoneToken, "/patrol/"+cmdDeliveryRead, rig.signed(t, phoneToken, last, read)); w.Code != http.StatusOK {
		t.Errorf("an action after too many challenges: %d %q", w.Code, w.Body.String())
	}

	if w := rig.unsigned(t, phoneToken, forgetPath, url.Values{}); w.Code != http.StatusOK {
		t.Errorf("forget over the limit: %d %q", w.Code, w.Body.String())
	}
}

// phoneCommands are the built-in page commands the tailnet entry serves; the external tests install them.
var phoneCommands []string

// UsePhoneCommands installs the built-in page commands the tailnet entry serves.
func UsePhoneCommands(names []string) { phoneCommands = names }

func TestPhoneLevelsCoverEveryRoute(t *testing.T) {
	t.Parallel()

	levels := phoneLevels()
	actions := slices.Clone(phoneCommands)
	noAction := []string{"POST " + forgetPath, "POST " + claimPath, "POST " + pollPath, "POST " + webauthnOptionsPath,
		"POST " + webauthnRegisterPath, "POST " + webauthnChallengePath}

	for _, rt := range seeded(t).routes() {
		if strings.HasPrefix(rt.pattern, "POST ") && rt.entries.Serves(features.EntryTailnet) && !slices.Contains(noAction, rt.pattern) {
			actions = append(actions, rt.pattern)
		}
	}

	if len(phoneCommands) == 0 || len(actions) == len(phoneCommands) {
		t.Fatalf("actions %q of commands %q", actions, phoneCommands)
	}

	for _, name := range actions {
		if _, ok := levels[name]; !ok {
			t.Errorf("%s has no level in phoneLevels", name)
		}
	}

	for name := range levels {
		if !slices.Contains(actions, name) {
			t.Errorf("phoneLevels has %s, which no phone posts", name)
		}
	}

	if got, want := PhoneWindowCommands(), []string{cmdDeliveryRead, cmdReviewSeen, cmdSeen}; !slices.Equal(got, want) {
		t.Errorf("window commands %q, want %q", got, want)
	}

	for path, want := range map[string]confirmLevel{"/patrol/" + cmdSeen: confirmWindow, "/patrol/unchecked": confirmAlways} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path+"?level=1", http.NoBody)
		if got := levelOf(r, commandRoute); got != want {
			t.Errorf("%s: level %d, want %d", path, got, want)
		}
	}
}

type phonePost struct {
	path string
	form url.Values
}

func commandOf(cmd, args string) phonePost {
	return phonePost{"/patrol/" + cmd, url.Values{"args": {args}}}
}

// windowed gives the rig's server devices on the clock now whose windows last length.
func (rig *phoneRig) windowed(length time.Duration, now func() time.Time) {
	st := remote.SQLDevices(func() remote.TxQuerier { return dbTx{rig.db} }, func() store.Querier { return rig.db })
	d := remote.NewDevices(st, func(ctx context.Context, e *journal.Event) { _, _ = rig.j.Record(ctx, e) }, func() {}, now)
	d.SetWindow(length)
	rig.s.SetDevices(d, rig.side.t)
}

// wantWindow fails unless the window of token stays open for left: then each read mark passes unsigned with its event,
// else it is refused.
func (rig *phoneRig) wantWindow(t *testing.T, name, token string, left time.Duration) {
	t.Helper()

	code, ran := http.StatusForbidden, 0
	if left > 0 {
		code, ran = http.StatusOK, 1
	}

	for _, p := range []phonePost{
		commandOf(cmdDeliveryRead, `{"ids":[4]}`), commandOf(cmdReviewSeen, `{"ids":[7]}`), commandOf(cmdSeen, `{"task":"DEMO-1","upto":12}`),
	} {
		w := rig.unsigned(t, token, p.path, p.form)
		if w.Code != code || len(rig.ran) != ran || w.Header().Get(confirmHeader) != strconv.Itoa(int(left.Seconds())) {
			t.Errorf("%s: %s unsigned: %d %q, %s %q, ran %q", name, p.path, w.Code, w.Body.String(), confirmHeader,
				w.Header().Get(confirmHeader), rig.ran)
		}

		rig.ran = nil

		if left == 0 {
			rig.wantRefused(t, remote.RefusedPasskey)
		} else if e, ok := rig.last(t, remote.KindAct); !ok || e.Outcome != actSent {
			t.Errorf("%s: %s: event %+v", name, p.path, e)
		}
	}

	page := rig.side.send(rig.s, rig.side.phone(t, http.MethodGet, "/patrol", nil, deviceOfToken(token))).Body.String()
	if got := strings.Contains(page, `<meta name="patrol-confirm" content="`); got != (left > 0) {
		t.Errorf("%s: the page's confirm tag %v, want %v", name, got, left > 0)
	}
}

// open signs p as the phone of token, which must pass and, with windows on, opens its window.
func (rig *phoneRig) open(t *testing.T, token string, p phonePost) {
	t.Helper()

	if w := rig.post(t, token, p.path, p.form); w.Code != http.StatusOK {
		t.Fatalf("%s signed: %d %q", p.path, w.Code, w.Body.String())
	}

	rig.ran, rig.desk.said = nil, nil
}

func TestPhoneWindow(t *testing.T) {
	t.Parallel()

	const length = 10 * time.Minute

	rig := phoneSeeded(t)
	rig.desk.asks = map[int64]PhoneAsk{
		1: {Open: true, Action: true},
		11: {Item: 7, Kind: tracker.KindIssue, Step: tracker.StepGroom, Open: true, Question: bus.QuestionBlock{Text: "?", Free: true, Options: []bus.Option{
			{Key: "Go", Label: "Go", Action: tracker.ActApprove}, {Key: "Rework", Label: "Rework", Action: tracker.ActReply}}}},
		21: {Task: "DEMO-1", Open: true, Question: bus.QuestionBlock{Text: "?", Free: true}},
	}

	now := time.Now()

	rig.windowed(length, func() time.Time { return now })

	refuse := commandOf(cmdAreaAsk, `{"id":1,"answer":"refused"}`)
	always := []phonePost{
		refuse, commandOf(cmdAreaAsk, `{"id":1,"answer":"reply","text":"not yet"}`), commandOf(cmdAreaAsk, `{"id":1,"answer":"done"}`),
		commandOf(cmdDesignApprove, `{"task":"DEMO-1","hash":"`+strings.Repeat("0a", 32)+`"}`),
		{"/patrol/api/ask/11", url.Values{"key": {"Go"}, "text": {""}}},
		{"/patrol/api/ask/11", url.Values{"key": {"Rework"}, "text": {"smaller"}}},
		{"/patrol/api/task/DEMO-1/ask/21", url.Values{"key": {""}, "text": {"yes"}}},
		{issueNewPath, url.Values{"kind": {"bug"}, "text": {"a new one"}}},
		{"/patrol/api/issue/7/comment", url.Values{"text": {"a comment"}}},
	}

	rig.wantWindow(t, "before", phoneToken, 0)

	for _, p := range always {
		now = now.Add(length)

		rig.open(t, phoneToken, p)
		rig.wantWindow(t, "after "+p.path, phoneToken, length)

		for _, again := range always {
			rig.wantUnsigned(t, again.path, again.form)
		}
	}

	rig.wantWindow(t, "another device", otherToken, 0)

	now = now.Add(length - time.Second)

	rig.wantWindow(t, "a second before the end", phoneToken, time.Second)

	now = now.Add(time.Second)

	rig.wantWindow(t, "at the end", phoneToken, 0)

	rig.open(t, phoneToken, commandOf(cmdDeliveryRead, `{"ids":[4]}`))

	bad := commandOf(cmdDeliveryRead, `{"ids":[4]}`)
	for _, field := range []string{fieldClient, fieldSignature} {
		form := maps.Clone(bad.form)
		form.Set(field, "")
		rig.wantUnsigned(t, bad.path, form)
	}

	rig.windowLimit(t, bad)
	rig.windowCloses(t, refuse, length)

	rig.windowed(0, func() time.Time { return now })
	rig.open(t, phoneToken, refuse)
	rig.wantWindow(t, "length 0", phoneToken, 0)
}

// windowLimit spends the limit of a minute on p, unsigned within the open window.
func (rig *phoneRig) windowLimit(t *testing.T, p phonePost) {
	t.Helper()

	at := time.Now().Add(24 * time.Hour)

	rig.clock(func() time.Time { return at })

	for i := range phoneActs + 1 {
		want := http.StatusOK
		if i == phoneActs {
			want = http.StatusTooManyRequests
		}

		if w := rig.unsigned(t, phoneToken, p.path, p.form); w.Code != want {
			t.Errorf("unsigned action %d: %d %q", i+1, w.Code, w.Body.String())
		}
	}

	rig.wantRefused(t, remote.RefusedLimit)

	rig.ran = nil

	rig.clock(func() time.Time {
		at = at.Add(phoneWindow)

		return at
	})
}

// windowCloses ends the window of a phone by its transport's stop, the other transport's staying, and by Forget.
func (rig *phoneRig) windowCloses(t *testing.T, p phonePost, length time.Duration) {
	t.Helper()

	rig.open(t, phoneToken, p)

	devices := rig.s.tail.devices

	v, err := devices.View(t.Context())
	if err != nil || len(v.Devices) != 2 {
		t.Fatalf("devices %+v, %v", v.Devices, err)
	}

	mine, other := &v.Devices[0], &v.Devices[1]
	if serve, lan := devices.Window(mine, remote.TransportServe), devices.Window(mine, remote.TransportLAN); serve != length || lan != 0 {
		t.Errorf("a window of serve: serve %v, lan %v", serve, lan)
	}

	devices.OpenWindow(mine, remote.TransportLAN)

	stopped, cancel := context.WithCancel(t.Context())
	cancel()

	listen := func() net.Listener {
		var lc net.ListenConfig

		ln, lerr := lc.Listen(t.Context(), "tcp4", "127.0.0.1:0")
		if lerr != nil {
			t.Fatal(lerr)
		}

		return ln
	}

	if err = rig.s.ServeTailnet(stopped, listen(), remote.TransportServe, rig.side.refuse); err != nil {
		t.Error(err)
	}

	rig.wantWindow(t, "serve stopped", phoneToken, 0)

	if lan := devices.Window(mine, remote.TransportLAN); lan != length {
		t.Errorf("the LAN window after serve stopped: %v", lan)
	}

	side := &remote.LANSide{Cert: &remote.LANCert{Name: "mac-studio.local"}, Port: 7443, Net: netip.MustParsePrefix("127.0.0.0/8"),
		Own: func() ([]netip.Addr, error) { return nil, nil }}
	if err = rig.s.ServeLAN(stopped, listen(), side); err != nil {
		t.Error(err)
	}

	if lan := devices.Window(mine, remote.TransportLAN); lan != 0 {
		t.Errorf("the LAN window after the LAN stopped: %v", lan)
	}

	rig.open(t, phoneToken, p)
	rig.open(t, otherToken, p)

	if err = devices.Forget(t.Context(), other.ID, remote.ByDesktop); err != nil {
		t.Fatal(err)
	}

	if gone, kept := devices.Window(other, remote.TransportServe), devices.Window(mine, remote.TransportServe); gone != 0 || kept != length {
		t.Errorf("after Forget: the forgotten %v, the other %v", gone, kept)
	}
}

// register has the phone of token, whose passkey is in keys, go through the registration routes.
func (rig *phoneRig) register(t *testing.T, token string, edit func(url.Values)) *httptest.ResponseRecorder {
	t.Helper()

	w := rig.unsigned(t, token, webauthnOptionsPath, url.Values{})
	o := passkeyAnswerOf(t, w)

	if !o.OK {
		return w
	}

	if o.RP != rig.side.rp || o.Handle == "" || o.Name != rig.side.login {
		t.Errorf("options %+v", o)
	}

	key := rig.keys[token]
	a := key.Register(t, rig.side.t.Host, o.Challenge, rig.side.named)
	form := url.Values{fieldAlgorithm: {"-7"}}

	for name, b := range map[string][]byte{fieldCredential: a.Credential, fieldClient: a.ClientData, fieldAuth: a.AuthData,
		fieldKey: key.SPKI} {
		form.Set(name, base64.RawURLEncoding.EncodeToString(b))
	}

	edit(form)

	return rig.unsigned(t, token, webauthnRegisterPath, form)
}

func TestPhonePasskey(t *testing.T) {
	t.Parallel()

	const fresh, late = "tok-fresh", "tok-late"

	rig := phoneSeeded(t)
	rig.desk.asks = map[int64]PhoneAsk{21: {Task: "DEMO-1", Open: true, Question: bus.QuestionBlock{Text: "?", Free: true}}}

	addDevice(t, rig.db, fresh, 0, 0, false)
	addDevice(t, rig.db, late, time.Hour, time.Hour, false)

	rig.keys[fresh], rig.keys[late] = remotetest.NewKey(t), remotetest.NewKey(t)

	as := func(form url.Values) func(url.Values) { return func(f url.Values) { maps.Copy(f, form) } }
	refused := func(name string, w *httptest.ResponseRecorder, want error, reason string) {
		t.Helper()

		if a := passkeyAnswerOf(t, w); w.Code != http.StatusForbidden || a.Flash != want.Error() || len(rig.ran) > 0 {
			t.Errorf("%s: %d %+v, ran %q", name, w.Code, a, rig.ran)
		}

		rig.wantRefused(t, reason)
	}

	path := "/patrol/" + cmdDeliveryRead
	read, other := url.Values{"args": {`{"ids":[4]}`}}, url.Values{"args": {`{"ids":[5]}`}}

	refused("no passkey", rig.unsigned(t, fresh, path, read), remote.ErrNoPasskey, remote.RefusedNoPasskey)
	refused("a challenge without a passkey", rig.post(t, fresh, path, read), remote.ErrNoPasskey, remote.RefusedNoPasskey)
	refused("late", rig.register(t, late, as(nil)), remote.ErrPasskeyLate, remote.RefusedPasskey)
	refused("no public key", rig.register(t, fresh, as(url.Values{fieldKey: {""}})), remote.ErrPasskeyKey, remote.RefusedPasskey)
	refused("RS256", rig.register(t, fresh, as(url.Values{fieldAlgorithm: {"-257"}})), remote.ErrPasskeyKey, remote.RefusedPasskey)
	refused("malformed", rig.register(t, fresh, as(url.Values{fieldAuth: {"%"}})), remote.ErrPasskey, remote.RefusedPasskey)

	if w := rig.register(t, fresh, as(nil)); w.Code != http.StatusOK {
		t.Fatalf("register: %d %q", w.Code, w.Body.String())
	}

	refused("second", rig.register(t, fresh, as(nil)), remote.ErrHasPasskey, remote.RefusedPasskey)

	challenge, w := rig.challenge(t, fresh, path, read)
	if a := passkeyAnswerOf(t, w); a.RP != tailnetHost || a.Credential != base64.RawURLEncoding.EncodeToString(rig.keys[fresh].ID) {
		t.Errorf("challenge %+v", a)
	}

	signed := rig.signed(t, fresh, challenge, read)
	if w = rig.unsigned(t, fresh, path, signed); w.Code != http.StatusOK || len(rig.ran) != 1 {
		t.Errorf("signed: %d %q, ran %q", w.Code, w.Body.String(), rig.ran)
	}

	rig.ran = nil

	refused("reused", rig.unsigned(t, fresh, path, signed), remote.ErrPasskey, remote.RefusedPasskey)
	refused("unsigned", rig.unsigned(t, fresh, path, read), remote.ErrPasskey, remote.RefusedPasskey)

	challenge, _ = rig.challenge(t, fresh, path, read)
	refused("another form", rig.unsigned(t, fresh, path, rig.signed(t, fresh, challenge, other)), remote.ErrPasskey, remote.RefusedPasskey)

	challenge, _ = rig.challenge(t, fresh, path, read)
	refused("another path", rig.unsigned(t, fresh, "/patrol/"+cmdReviewSeen, rig.signed(t, fresh, challenge, read)), remote.ErrPasskey,
		remote.RefusedPasskey)

	if w = rig.post(t, fresh, "/patrol/api/task/DEMO%2D1/ask/21", url.Values{"key": {""}, "text": {"да & нет"}}); w.Code != http.StatusOK ||
		len(rig.desk.said) != 1 {
		t.Errorf("an escaped path: %d %q, desk %q", w.Code, w.Body.String(), rig.desk.said)
	}

	now := time.Now().Add(24 * time.Hour)

	rig.clock(func() time.Time { return now })

	for range phoneActs + 1 {
		rig.unsigned(t, fresh, path, read)
	}

	if w = rig.post(t, fresh, path, read); w.Code != http.StatusOK {
		t.Errorf("an action after many unsigned ones: %d %q", w.Code, w.Body.String())
	}
}
