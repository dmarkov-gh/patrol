package web

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/features"
	"patrol/internal/journal"
	"patrol/internal/testkit"
	"patrol/internal/tracker"
)

const (
	pngBytes  = "\x89PNG\r\n\x1a\n0000"
	jpegBytes = "\xff\xd8\xff\xe0\x00\x10JFIF"
	gifBytes  = "GIF89a0000"

	// markerPID stands for a withheld number, every other withheld value starts with zz-marker.
	markerPID = 7654321987
	marker    = "zz-marker"
)

func mark(s string) string { return marker + "-" + s }

func getPhone(t *testing.T, s *Server, path string) *httptest.ResponseRecorder {
	t.Helper()

	return onEntry(t, s, features.EntryTailnet, http.MethodGet, "/patrol/api/phone/issue/"+path)
}

func phoneAnswer(t *testing.T, s *Server, path string) PhoneIssue {
	t.Helper()

	w := getPhone(t, s, path)
	if w.Code != http.StatusOK {
		t.Fatalf("issue %s: %d %s", path, w.Code, w.Body.String())
	}

	var issue PhoneIssue
	if err := json.Unmarshal(w.Body.Bytes(), &issue); err != nil {
		t.Fatal(err)
	}

	return issue
}

// storedFileOf is a file of body in a new dir named by a marker.
func storedFileOf(t *testing.T, name, body string) string {
	t.Helper()

	dir := filepath.Join(t.TempDir(), mark("dir"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

// markedSummary is an open issue whose withheld fields each hold a marker.
func markedSummary(id int64) tracker.ItemSummary {
	return tracker.ItemSummary{
		ID: id, Kind: tracker.KindIssue, State: tracker.StateWorking, Title: "shown title", Origin: tracker.OriginUser,
		Transcript: mark("transcript"), Branch: mark("branch"), SHA: mark("sha"), Files: []string{mark("files")},
		Extra: tracker.Extra{Head: mark("head"), Base: mark("base"), Described: mark("described"), Replies: []string{mark("replies")}},
		Held:  "reload failed: " + mark("held") + "\n" + mark("held output"),
		Lane:  mark("lane"), Cause: mark("cause"), Result: []string{mark("result")}, Wait: mark("wait"),
		Artifacts: []tracker.Artifact{{ID: 1, Item: id, Kind: tracker.ArtLog, Path: mark("path"), Label: mark("label")}},
		Events:    []journal.Event{{Kind: mark("event")}}, Calls: []journal.Event{{Kind: mark("call")}},
		Trail: []tracker.StepHead{{ID: 3, Step: tracker.StepCode, Started: 5, Role: mark("role"), Model: mark("model"), Said: mark("said")}},
	}
}

// markedDashboard holds a marker in each field of the board a phone must not get.
func markedDashboard() Dashboard {
	issue := markedSummary(11)
	issue.Body, issue.Comments = mark("body"), []tracker.Comment{{ID: 1, Body: mark("comment")}}

	closed := tracker.ItemSummary{ID: 12, Kind: tracker.KindIssue, State: tracker.StateDone, Title: mark("settled")}

	review := issue
	review.ID, review.Kind, review.Column = 21, tracker.KindReview, tracker.ColPick

	listed := review
	listed.ID, listed.Column, listed.Title = 22, "", mark("review")

	part := tracker.ItemView{ItemSummary: issue, Docs: map[string]json.RawMessage{tracker.DocPlan: json.RawMessage(`"` + mark("doc") + `"`)},
		Steps: []tracker.Step{{ID: 4, Session: mark("session"), Tree: mark("tree"), PID: markerPID, Output: tracker.Output{Log: mark("log")}}}}
	part.Kind = tracker.KindPart

	return Dashboard{
		Leaders: []LeaderCard{
			{Role: tracker.RoleSteward, Last: mark("last"), Cards: []tracker.ItemSummary{issue, closed},
				Messages: []area.Message{{Body: mark("message")}}},
			{Role: tracker.RoleInspector, Cards: []tracker.ItemSummary{review, listed}},
			{Role: tracker.RoleForeman, Cards: []tracker.ItemSummary{{ID: 31, State: tracker.StateWorking, Title: mark("foreman")}}},
		},
		Tasks: []TaskCard{{Key: "DEMO-1", Summary: "shown task", Parts: []tracker.ItemView{part}}},
		Groups: []TaskGroup{{Name: "In Progress", Tasks: []TaskRow{{Key: "DEMO-1", Trees: []WorktreeRow{{Path: mark("worktree")}},
			Repos: []string{mark("repo")}, Events: []EventRow{{Text: mark("mr event")}}}}}},
		Areas: []AreaCard{{Area: area.Area{Agent: "keeper", Paths: []string{mark("area path")}}, Profile: mark("profile"),
			Runs: []area.Run{{Session: mark("area run")}}}},
		Proposals: []Proposal{{ID: 1, Path: "CLAUDE.md", File: mark("file"), Current: mark("current"), Patch: mark("patch")}},
	}
}

// markedView is issue 11 whole, each field a phone must not get holding a marker.
func markedView(t *testing.T) tracker.ItemView {
	t.Helper()

	sum := markedSummary(11)
	sum.FromPhone = true
	sum.Body, sum.Comments = "shown body", []tracker.Comment{{ID: 1, Item: 11, Author: tracker.AuthorUser, Body: "shown comment", FromPhone: true,
		Blocks: &bus.Blocks{Commands: []bus.Command{{Command: mark("block command")}}}}}
	sum.Actions = []tracker.Action{{ID: 8, Text: "shown action", Command: mark("command"), Dir: mark("action dir"), Tried: mark("tried"),
		State: "open"}, {ID: 9, Agent: "guard", Text: mark("check")}}
	sum.Artifacts = []tracker.Artifact{
		{ID: 1, Item: 11, Step: 2, Kind: tracker.ArtShot, Path: storedFileOf(t, "after-list.png", pngBytes), Label: mark("label")},
		{ID: 2, Item: 11, Step: 2, Kind: tracker.ArtMockup, Path: storedFileOf(t, "Zz-Marker_Outside.png", pngBytes)},
		// The upload's name is one a step's shot could have.
		{ID: 3, Item: 11, Kind: tracker.ArtShot, Path: storedFileOf(t, mark("upload")+".png", pngBytes)},
		{ID: 4, Item: 11, Step: 2, Kind: tracker.ArtLog, Path: mark("log path")},
		{ID: 5, Item: 11, Step: 2, Kind: tracker.ArtDoc, Path: mark("doc path")},
		{ID: 6, Item: 11, Step: 2, Kind: tracker.ArtProposed, Path: mark("proposed path")},
	}

	return tracker.ItemView{
		ItemSummary: sum,
		Docs: map[string]json.RawMessage{
			tracker.DocPlan:  json.RawMessage(`{"plan":"` + mark("plan") + `"}`),
			tracker.DocGroom: json.RawMessage(`{"cause":"` + mark("groom cause") + `","done_when":["shown line"],"fix":[{"path":"` + mark("fix") + `"}]}`)},
		Steps: []tracker.Step{
			{ID: 1, Step: tracker.StepTriage, Started: 1, Ended: 2, Output: tracker.Output{Report: "shown triage"}},
			{ID: 2, Step: tracker.StepGroom, Started: 2, Ended: 3, Session: mark("session"), PID: markerPID, Tree: mark("tree"), Base: mark("base"),
				Role: mark("role"), Model: mark("model"), Output: tracker.Output{Report: "shown groom", Log: mark("log"), Shots: []string{mark("shot")}}},
			{ID: 3, Step: tracker.StepCode, Started: 4, Output: tracker.Output{Report: mark("code report")}},
		},
		Asks: []tracker.Ask{
			{ID: 7, Step: 2, Question: "shown question", Options: []tracker.Option{{Key: "a", Label: "Approve", Action: mark("option")}}},
			{ID: 10, At: 1, Step: 2, Question: "closed question", Answered: 2, AnswerKey: tracker.AnswerClosed},
			{ID: 11, At: 2, Step: 2, Question: "answered question", Answered: 3, AnswerKey: "a"},
		},
	}
}

func TestPhoneAnswersWithholdFields(t *testing.T) {
	t.Parallel()

	var moved atomic.Bool

	s := tailnetSeeded(t)
	s.OnDashboard(func(Want) Dashboard {
		d := markedDashboard()
		if moved.Load() {
			d.Leaders[0].Cards[0].Title = "moved title"
			d.Tasks[0].Summary, d.Groups[0].Tasks[0].Summary, d.Areas[0].Area.Title, d.Proposals[0].Why = "moved", "moved", "moved", "moved"
		}

		return d
	}, nil)

	every := []string{features.AllRoutes, pocketRoute}
	s.SetModules(nil, []features.BoardSection{{Key: leadersKey, Routes: every}, {Key: tasksKey, Routes: every},
		{Key: groupsKey, Routes: every}, {Key: areasKey, Routes: every}, {Key: proposalsKey, Routes: every}})

	desk := &fakeDesk{views: map[int64]tracker.ItemView{11: markedView(t), 12: askedView(t)}, lands: map[int64]PhoneLand{
		22: {Tree: "t1", Files: []string{"app/a.go"}, Report: &PhoneReport{Text: "done"}, Checks: &PhoneReport{Result: tracker.ResPassed},
			Review: &PhoneReview{Nits: 2}},
		23: {Refused: "the change touches app/internal/web/", Tree: mark("tree"), Files: []string{mark("file")}}}}
	s.OnDesk(desk)

	go s.hub.run(t.Context())

	phone, stop := openStream(t, s, features.EntryTailnet, "")
	defer stop()

	testkit.Eventually(t, "the first frame", func() bool { return strings.Contains(phone.String(), "data: ") })

	first := firstFrame(t, phone.String())
	for _, k := range []string{leadersKey, cardKey(tracker.RoleSteward, 11), cardKey(tracker.RoleInspector, 21), tasksKey, groupsKey, areasKey, proposalsKey} {
		if first[k] == nil {
			t.Errorf("the first frame lacks %s", k)
		}
	}

	if got := string(first[cardKey(tracker.RoleSteward, 11)]); !strings.Contains(got, "shown title") ||
		!strings.Contains(got, `"held":"reload failed"`) {
		t.Errorf("card %s, want its title and why it is held up to the colon", got)
	}

	moved.Store(true)
	s.Push()
	testkit.Eventually(t, "the moved rows", func() bool { return len(lastPatch(t, phone.String()).Set) == 5 })

	answer := getPhone(t, s, "11")
	shown := phoneAnswer(t, s, "11")

	if shown.Body != "shown body" || shown.Step != tracker.StepCode || shown.Triage.Text != "shown triage" || shown.Groom.Text != "shown groom" ||
		len(shown.DoneWhen) != 1 || len(shown.Steps) != 3 || len(shown.Asks) != 4 || len(shown.Comments) != 1 {
		t.Errorf("issue %+v, want its body, reports, done when, steps, asks and comment", shown)
	}

	checkShown(t, &shown)
	checkWithheld(t, "the stream", phone.String())
	checkWithheld(t, "the issue", answer.Body.String()+fmt.Sprint(answer.Header()))

	for _, aid := range []string{"1", "2", "3"} {
		w := getPhone(t, s, "11/file/"+aid)
		checkWithheld(t, "file "+aid, w.Body.String()+fmt.Sprint(w.Header()))

		if w.Code != http.StatusOK || strings.Contains(fmt.Sprint(w.Header()), "after-list") {
			t.Errorf("file %s: %d %v, want the bytes and no name", aid, w.Code, w.Header())
		}
	}

	checkAsked(t, s, desk)
}

// askedView is issue 12 with an open ask of each kind: a mockup's, a land's the phone may press, one it may not, and a
// steward's question.
func askedView(t *testing.T) tracker.ItemView {
	t.Helper()

	sum := tracker.ItemSummary{ID: 12, Kind: tracker.KindIssue, State: tracker.StateAsking, Title: "asked"}
	sum.Artifacts = []tracker.Artifact{
		{ID: 1, Item: 12, Step: 1, Kind: tracker.ArtMockup, Path: storedFileOf(t, "after.png", pngBytes)},
		{ID: 2, Item: 12, Step: 1, Kind: tracker.ArtShot, Path: storedFileOf(t, "before.jpg", jpegBytes)},
	}

	option := func(action string) tracker.Option { return tracker.Option{Key: action, Label: action, Action: action} }
	reply, drop := option(tracker.ActReply), option(tracker.ActDrop)
	land := []tracker.Option{option(tracker.ActLand), reply, drop}

	return tracker.ItemView{ItemSummary: sum,
		Steps: []tracker.Step{{ID: 1, Step: tracker.StepMockup, Ended: 1}, {ID: 2, Step: tracker.StepReview, Ended: 2}},
		Asks: []tracker.Ask{
			{ID: 21, Step: 1, Options: []tracker.Option{option(tracker.ActApprove), reply, drop}},
			{ID: 22, Step: 2, Options: land},
			{ID: 23, Step: 2, Options: land},
			{ID: 24, Step: 2, Options: []tracker.Option{option(tracker.ActContinue), option(tracker.ActAccept), reply}},
		}}
}

// checkAsked checks what a phone gets to answer the asks of askedView with.
func checkAsked(t *testing.T, s *Server, desk *fakeDesk) {
	t.Helper()

	checkWithheld(t, "the asked issue", getPhone(t, s, "12").Body.String())

	shown := phoneAnswer(t, s, "12").Asks
	asks, refused := map[int64]*PhoneQuestion{}, map[int64][]string{}

	for i := range shown {
		q := &shown[i]
		asks[q.ID] = q

		for _, o := range q.Options {
			if o.Refused != "" {
				refused[q.ID] = append(refused[q.ID], o.Key)
			}

			if o.Reply != (o.Key == tracker.ActReply) {
				t.Errorf("ask %d: %s takes a text %t", q.ID, o.Key, o.Reply)
			}
		}
	}

	if want := map[int64][]string{21: {tracker.ActDrop}, 22: {tracker.ActReply, tracker.ActDrop}, 23: {tracker.ActReply, tracker.ActDrop},
		24: {tracker.ActAccept}}; !reflect.DeepEqual(refused, want) {
		t.Errorf("refused options %v, want %v", refused, want)
	}

	if land := desk.lands[22]; asks[22].Refused != "" || !reflect.DeepEqual(asks[22].Land, &land) {
		t.Errorf("land ask %+v, want its tree, files, report, checks and review", asks[22])
	}

	if q := asks[23]; q.Land != nil || q.Refused != desk.lands[23].Refused {
		t.Errorf("refused land ask %+v, want its reason alone", q)
	}

	if len(asks[21].ShotsHash) != 64 || asks[21].Refused != "" || asks[22].ShotsHash+asks[24].ShotsHash+asks[24].Refused != "" {
		t.Errorf("asks %+v, want a hash of the shots at the mockup alone", asks)
	}

	if err := os.Remove(desk.views[12].Artifacts[1].Path); err != nil {
		t.Fatal(err)
	}

	if q := phoneAnswer(t, s, "12").Asks[0]; q.ShotsHash != "" || q.Refused != errPhoneNoShots.Error() {
		t.Errorf("mockup ask with a lost shot %+v, want it refused", q)
	}
}

// checkShown checks the phone marks, the shot names and the answer keys of markedView's issue.
func checkShown(t *testing.T, shown *PhoneIssue) {
	t.Helper()

	if !shown.FromPhone || !shown.Comments[0].FromPhone {
		t.Errorf("from a phone: the issue %v, its comment %v", shown.FromPhone, shown.Comments[0].FromPhone)
	}

	names, keys := map[int64]string{}, map[int64]string{}
	for _, a := range shown.Shots {
		names[a.ID] = a.Name
	}

	for i := range shown.Asks {
		keys[shown.Asks[i].ID] = shown.Asks[i].AnswerKey
	}

	if want := map[int64]string{1: "after-list", 2: "", 3: ""}; !maps.Equal(names, want) {
		t.Errorf("shot names %v, want %v", names, want)
	}

	if want := map[int64]string{7: "", 8: "", 10: "", 11: "a"}; !maps.Equal(keys, want) {
		t.Errorf("answer keys %v, want %v", keys, want)
	}
}

// checkWithheld fails when text, an answer of the tailnet entry, holds a marker.
func checkWithheld(t *testing.T, name, text string) {
	t.Helper()

	if at := strings.Index(strings.ToLower(text), marker); at >= 0 {
		t.Errorf("%s holds %q", name, text[at:min(len(text), at+40)])
	}

	if strings.Contains(text, strconv.Itoa(markerPID)) {
		t.Errorf("%s holds a pid", name)
	}
}

func TestNarrowKeyDropsUndecodable(t *testing.T) {
	t.Parallel()

	for _, k := range []string{leadersKey, cardKey(tracker.RoleSteward, 11), tasksKey, groupsKey, areasKey, proposalsKey} {
		if got, ok := narrowKey(k, json.RawMessage(`"`+marker+`"`)); ok {
			t.Errorf("%s: %s sent, want it dropped", k, got)
		}
	}
}

func TestPhoneIssueRefusals(t *testing.T) {
	t.Parallel()

	shot := func(id, item int64, kind, body string) tracker.Artifact {
		return tracker.Artifact{ID: id, Item: item, Step: 1, Kind: kind, Path: storedFileOf(t, "shot.png", body)}
	}

	view := func(id int64, kind tracker.Kind, state tracker.State, files ...tracker.Artifact) tracker.ItemView {
		return tracker.ItemView{ID: id, Kind: kind, State: state, Artifacts: files}
	}

	s := tailnetSeeded(t)
	s.OnDesk(&fakeDesk{views: map[int64]tracker.ItemView{
		11: view(11, tracker.KindIssue, tracker.StateLanded, shot(1, 11, tracker.ArtShot, pngBytes), shot(2, 11, tracker.ArtMockup, jpegBytes),
			shot(3, 11, tracker.ArtLog, pngBytes), shot(4, 11, tracker.ArtDoc, pngBytes), shot(5, 11, tracker.ArtProposed, pngBytes),
			shot(6, 11, tracker.ArtShot, gifBytes), shot(7, 11, tracker.ArtShot, "plain text"), shot(8, 12, tracker.ArtShot, pngBytes),
			tracker.Artifact{ID: 9, Item: 11, Kind: tracker.ArtShot, Path: "/no/such/zz-marker.png"}),
		12: view(12, tracker.KindIssue, tracker.StateWorking, shot(20, 12, tracker.ArtShot, pngBytes)),
		13: view(13, tracker.KindIssue, tracker.StateDone, shot(30, 13, tracker.ArtShot, pngBytes)),
		14: view(14, tracker.KindPart, tracker.StateWorking, shot(40, 14, tracker.ArtShot, pngBytes)),
	}})

	for path, mime := range map[string]string{"11": "application/json", "11/file/1": "image/png", "11/file/2": "image/jpeg"} {
		if w := getPhone(t, s, path); w.Code != http.StatusOK || w.Header().Get("Content-Type") != mime {
			t.Errorf("%s: %d %s, want %s", path, w.Code, w.Header().Get("Content-Type"), mime)
		}
	}

	for name, path := range map[string]string{
		"a settled issue": "13", "a part": "14", "no such issue": "99", "no id": "x", "a negative id": "-11",
		"a settled issue's file": "13/file/30", "a part's file": "14/file/40", "another issue's file": "11/file/20",
		"a file said to be another issue's": "11/file/8", "a log": "11/file/3", "a doc": "11/file/4", "a proposed file": "11/file/5",
		"a gif": "11/file/6", "a text": "11/file/7", "a lost file": "11/file/9", "no file id": "11/file/x",
	} {
		w := getPhone(t, s, path)
		if w.Code != http.StatusNotFound || strings.TrimSpace(w.Body.String()) != phoneGone {
			t.Errorf("%s: %d %q, want 404 %q", name, w.Code, w.Body.String(), phoneGone)
		}
	}
}
