package web

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"io"
	"maps"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/features"
	"patrol/internal/journal"
	"patrol/internal/remote"
	"patrol/internal/remote/remotetest"
	"patrol/internal/store"
)

const (
	otherToken = "tok-other"
	pngHead    = "\x89PNG\r\n\x1a\n"
)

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
		features.PageCommand(cmdDeliveryRead, ids),
		features.PageCommand(cmdReviewSeen, ids),
		features.PageCommand(cmdSeen, task, features.Field("upto", features.ArgID).Opt()),
		features.PageCommand(cmdAreaAsk, id, features.Enum(actAnswer, "done", "refused", "reply"),
			features.Field("text", features.ArgText).Opt()),
		features.PageCommand("unchecked"),
		features.PageCommand(cmdFeature, features.Enum("state", "on", "off"), features.Field("name", features.ArgSlug)),
		features.PageCommand("sample-recheck").MacOnly(),
		features.PageCommand("remote-tailnet-on").MacOnly(),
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

// upload sends form with the page token and a PNG of pad more bytes under field, as one multipart body.
func (rig *phoneRig) upload(t *testing.T, token, path string, form url.Values, field string, pad int) *httptest.ResponseRecorder {
	t.Helper()

	var body bytes.Buffer

	mw := multipart.NewWriter(&body)
	form = maps.Clone(form)
	form.Set("t", rig.s.TailnetToken(rig.side.t.Name))

	for name, values := range form {
		for _, v := range values {
			if err := mw.WriteField(name, v); err != nil {
				t.Fatal(err)
			}
		}
	}

	part, err := mw.CreateFormFile(field, "shot.png")
	if err == nil {
		_, err = part.Write(append([]byte(pngHead), make([]byte, pad)...))
	}

	if err == nil {
		err = mw.Close()
	}

	if err != nil {
		t.Fatal(err)
	}

	req := rig.side.phone(t, http.MethodPost, path, nil, deviceOfToken(token))
	req.Body, req.ContentLength = io.NopCloser(&body), int64(body.Len())
	req.Header.Set("Content-Type", mw.FormDataContentType())

	return rig.side.send(rig.s, req)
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

// Every page command and page action a paired phone signs reaches patrol and the journal; a Mac-only command does not.
func TestPhoneCommands(t *testing.T) {
	t.Parallel()

	rig := phoneSeeded(t)

	for _, c := range []struct{ cmd, args, ran, target string }{
		{cmdDeliveryRead, `{"ids":[4,5]}`, "delivery-read 4 5", "delivery:4 delivery:5"},
		{cmdReviewSeen, `{"ids":[7]}`, "review-seen 7", "review:7"},
		{cmdSeen, `{"task":"DEMO-1"}`, "seen DEMO-1", "task:DEMO-1"},
		{cmdAreaAsk, `{"id":4,"answer":"done"}`, "area-ask 4 done", "ask:4"},
		{"unchecked", `{}`, "unchecked", ""},
		{cmdFeature, `{"state":"off","name":"reviews"}`, "feature off reviews", ""},
	} {
		form := url.Values{"args": {c.args}}
		rig.wantUnsigned(t, "/patrol/"+c.cmd, form)

		w := rig.post(t, phoneToken, "/patrol/"+c.cmd, form)
		if w.Code != http.StatusOK || len(rig.ran) != 1 || rig.ran[0] != c.ran {
			t.Errorf("%s %s: %d %q, ran %q, want %q", c.cmd, c.args, w.Code, w.Body.String(), rig.ran, c.ran)
		}

		rig.ran = nil

		if e := rig.wantAct(t, c.cmd, c.target, actSent); e.ID == "" {
			t.Errorf("%s %s: the event has no command id", c.cmd, c.args)
		}
	}

	for _, c := range []struct {
		path, action, target string
		form                 url.Values
	}{
		{"/patrol/api/ask/11", actAnswer, "ask:11", url.Values{"key": {"A"}, "text": {"secret"}}},
		{"/patrol/api/task/DEMO-1/ask/21", actAnswer, "task:DEMO-1", url.Values{"key": {""}, "text": {"secret"}}},
		{issueNewPath, actNewIssue, "issue:9", url.Values{"kind": {"bug"}, "text": {"secret"}}},
		{"/patrol/api/issue/7/comment", actComment, "issue:7", url.Values{"text": {"secret"}}},
	} {
		if w := rig.post(t, phoneToken, c.path, c.form); w.Code != http.StatusOK || len(rig.desk.said) == 0 {
			t.Errorf("%s: %d %q, desk %q", c.path, w.Code, w.Body.String(), rig.desk.said)
		}

		rig.desk.said = nil

		for _, e := range rig.j.events {
			if e.Kind == remote.KindAct && strings.Contains(e.Text+string(e.Payload), "secret") {
				t.Errorf("%s: the event holds the text", c.path)
			}
		}

		rig.wantAct(t, c.action, c.target, answerOK)
	}

	if w := rig.post(t, phoneToken, "/patrol/sample-recheck", url.Values{"args": {`{}`}}); !refusedEntry(w) || len(rig.ran) > 0 {
		t.Errorf("a Mac-only command: %d %q, ran %q, want a refusal", w.Code, w.Body.String(), rig.ran)
	}

	off := url.Values{"args": {`{"state":"off","name":"remote"}`}}
	if w := rig.post(t, phoneToken, "/patrol/"+cmdFeature, off); w.Code != http.StatusForbidden || len(rig.ran) > 0 {
		t.Errorf("turning remote off: %d %q, ran %q, want a refusal", w.Code, w.Body.String(), rig.ran)
	}

	rig.wantAct(t, cmdFeature, "", actRefused)
}

// A phone's files reach the upload paths alone, under the desktop's cap.
func TestPhoneMultipart(t *testing.T) {
	t.Parallel()

	rig := phoneSeeded(t)
	now := time.Now()

	rig.windowed(time.Hour, func() time.Time { return now })
	rig.open(t, phoneToken, phonePost{"/patrol/" + cmdDeliveryRead, url.Values{"args": {`{"ids":[4]}`}}})

	for _, c := range []struct {
		path, field string
		form        url.Values
		said        string
	}{
		{issueNewPath, "image", url.Values{"kind": {"bug"}, "text": {"see"}}, `phone issue bug "see" 1 0`},
		{"/patrol/api/issue/7/comment", "doc", url.Values{"text": {"see"}}, `phone comment 7 "see" 0 1`},
	} {
		if w := rig.upload(t, phoneToken, c.path, c.form, c.field, 0); w.Code != http.StatusOK || len(rig.desk.said) != 1 ||
			rig.desk.said[0] != c.said {
			t.Errorf("%s: %d %q, desk %q", c.path, w.Code, w.Body.String(), rig.desk.said)
		}

		rig.desk.said = nil
	}

	if w := rig.upload(t, phoneToken, "/patrol/"+cmdDeliveryRead, url.Values{"args": {`{"ids":[4]}`}}, "image", 0); w.Code != http.StatusForbidden ||
		len(rig.ran) > 0 {
		t.Errorf("files to a command: %d %q, ran %q", w.Code, w.Body.String(), rig.ran)
	}

	rig.wantRefused(t, remote.RefusedAction)

	big := url.Values{"kind": {"bug"}, "text": {"see"}}
	if w := rig.upload(t, phoneToken, issueNewPath, big, "image", maxIssueUpload); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("an upload over the cap: %d %q", w.Code, w.Body.String())
	}

	// The worst urlencoded size of an 8000-rune ask reply.
	rig.open(t, phoneToken, phonePost{"/patrol/" + cmdDeliveryRead, url.Values{"args": {`{"ids":[4]}`}, "pad": {strings.Repeat("🦊", 8000)}}})

	pad := url.Values{"args": {`{"ids":[4]}`}, "pad": {strings.Repeat("a", phoneBody)}}
	if w := rig.unsigned(t, phoneToken, "/patrol/"+cmdDeliveryRead, pad); w.Code == http.StatusOK {
		t.Errorf("a form over the body cap: %d", w.Code)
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
		if w := rig.post(t, phoneToken, "/patrol/"+cmdDeliveryRead, read); w.Code != http.StatusOK {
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

// windowActions are a page command and each page action, as a phone posts them.
func windowActions() []phonePost {
	return []phonePost{
		commandOf(cmdAreaAsk, `{"id":1,"answer":"refused"}`), commandOf("unchecked", `{}`),
		{"/patrol/api/ask/11", url.Values{"key": {"A"}, "text": {""}}},
		{"/patrol/api/task/DEMO-1/ask/21", url.Values{"key": {""}, "text": {"yes"}}},
		{issueNewPath, url.Values{"kind": {"bug"}, "text": {"a new one"}}},
		{"/patrol/api/issue/7/comment", url.Values{"text": {"a comment"}}},
	}
}

// wantWindow fails unless the window of token stays open for left: then each action passes unsigned, a command with its
// event, else it is refused.
func (rig *phoneRig) wantWindow(t *testing.T, name, token string, left time.Duration) {
	t.Helper()

	code, done := http.StatusForbidden, 0
	if left > 0 {
		code, done = http.StatusOK, 1
	}

	for _, p := range append(windowActions(), commandOf(cmdDeliveryRead, `{"ids":[4]}`)) {
		w := rig.unsigned(t, token, p.path, p.form)
		if w.Code != code || len(rig.ran)+len(rig.desk.said) != done || w.Header().Get(confirmHeader) != strconv.Itoa(int(left.Seconds())) {
			t.Errorf("%s: %s unsigned: %d %q, %s %q, ran %q, desk %q", name, p.path, w.Code, w.Body.String(), confirmHeader,
				w.Header().Get(confirmHeader), rig.ran, rig.desk.said)
		}

		rig.ran, rig.desk.said = nil, nil

		if left == 0 {
			rig.wantRefused(t, remote.RefusedPasskey)
		} else if _, ok := rig.last(t, remote.KindAct); !ok {
			t.Errorf("%s: %s: no event of the phone's act", name, p.path)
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

func TestPhoneRunCallback(t *testing.T) {
	t.Parallel()

	rig := phoneSeeded(t)
	now := time.Now()

	var phoned []string

	rig.s.OnPhoneRun(func(cmd, arg, _ string) { phoned = append(phoned, strings.TrimSpace(cmd+" "+arg)) })
	rig.s.SetModules([]features.Command{features.PageCommand("chat", features.Field("text", features.ArgText).Opt())}, nil)
	rig.windowed(time.Hour, func() time.Time { return now })

	form := url.Values{"args": {`{}`}}
	if w := rig.post(t, otherToken, "/patrol/chat", form); w.Code != http.StatusOK {
		t.Fatalf("chat: %d %q", w.Code, w.Body.String())
	}

	if w := rig.upload(t, otherToken, chatNewPath, form, "doc", 0); w.Code != http.StatusOK {
		t.Fatalf("chat/new: %d %q", w.Code, w.Body.String())
	}

	if len(phoned) != 2 || len(rig.ran) != 0 {
		t.Fatalf("phone posts reached phone %q, loopback %q", phoned, rig.ran)
	}

	if code := postForm(t, rig.s, "chat/new", url.Values{"args": {`{}`}}); code != http.StatusOK {
		t.Fatalf("loopback chat/new: %d", code)
	}

	if len(phoned) != 2 || len(rig.ran) != 1 {
		t.Errorf("a loopback post reached phone %q, loopback %q", phoned, rig.ran)
	}
}

// One accepted assertion opens the window in which every action of the phone passes unsigned, until it ends.
func TestPhoneWindow(t *testing.T) {
	t.Parallel()

	const length = 30 * time.Minute

	rig := phoneSeeded(t)
	now := time.Now()

	rig.windowed(length, func() time.Time { return now })
	rig.wantWindow(t, "before", phoneToken, 0)

	for _, p := range windowActions() {
		now = now.Add(length)

		rig.open(t, phoneToken, p)
		rig.wantWindow(t, "after "+p.path, phoneToken, length)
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

	refuse := windowActions()[0]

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

	addDevice(t, rig.db, fresh, 0, 0, false)
	addDevice(t, rig.db, late, time.Hour, time.Hour, false)

	rig.keys[fresh], rig.keys[late] = remotetest.NewKey(t), remotetest.NewKey(t)

	as := func(form url.Values) func(url.Values) { return func(f url.Values) { maps.Copy(f, form) } }
	refused := func(name string, w *httptest.ResponseRecorder, want error, reason string) {
		t.Helper()

		if a := passkeyAnswerOf(t, w); w.Code != http.StatusForbidden || a.Flash != want.Error() || len(rig.ran)+len(rig.desk.said) > 0 {
			t.Errorf("%s: %d %+v, ran %q, desk %q", name, w.Code, a, rig.ran, rig.desk.said)
		}

		rig.wantRefused(t, reason)
	}

	path := "/patrol/" + cmdDeliveryRead
	read, other := url.Values{"args": {`{"ids":[4]}`}}, url.Values{"args": {`{"ids":[5]}`}}

	for _, get := range []string{"/patrol", "/patrol/api/task/DEMO-1", "/patrol/api/issue/5"} {
		if w := rig.side.send(rig.s, rig.side.phone(t, http.MethodGet, get, nil, deviceOfToken(fresh))); w.Code != http.StatusOK {
			t.Errorf("a read without a passkey: %s %d", get, w.Code)
		}
	}

	refused("no passkey", rig.unsigned(t, fresh, path, read), remote.ErrNoPasskey, remote.RefusedNoPasskey)
	refused("an issue without a passkey", rig.unsigned(t, fresh, issueNewPath, url.Values{"kind": {"bug"}, "text": {"x"}}),
		remote.ErrNoPasskey, remote.RefusedNoPasskey)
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
