//go:build preview

package web

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/agents"
	"patrol/internal/area"
	"patrol/internal/features"
	"patrol/internal/jobrun"
	"patrol/internal/journal"
	"patrol/internal/preview"
	"patrol/internal/profile"
	"patrol/internal/tracker"
	"patrol/internal/vitals"
)

// checkPreviewDecks says the fixture decks hold a tip line and the user's break line.
func checkPreviewDecks(t *testing.T, decks map[string][]DeckLine) {
	t.Helper()

	has := func(member, sub string) bool {
		return slices.ContainsFunc(decks[member], func(l DeckLine) bool { return l.Sub == sub })
	}

	if !has("steward", "tip") || !has("renovator", "tip") {
		t.Errorf("decks %v lack a tip line", decks)
	}

	if !has("user", "Time for a break") {
		t.Errorf("decks %v lack the user's break line", decks)
	}
}

func TestPreview(t *testing.T) {
	t.Parallel()

	view, desk := Preview(testRoles, testMan, testAreas)
	board := view()

	if _, err := encode(board); err != nil {
		t.Fatal(err)
	}

	checkPreviewDecks(t, board.Decks)

	for _, g := range board.Groups {
		for i := range g.Tasks {
			if _, err := desk.Task(t.Context(), g.Tasks[i].Key); err != nil {
				t.Errorf("task %s of %s: %v", g.Tasks[i].Key, g.Name, err)
			}
		}
	}

	secs := DeskSections(desk, nil)
	if i := slices.IndexFunc(secs, func(s features.BoardSection) bool { return s.Key == features.LocalKey("dotfiles") }); i < 0 {
		t.Error("the preview serves no Status rows of the local feature")
	} else if v, err := secs[i].Build(t.Context()); err != nil {
		t.Error(err)
	} else if rows, ok := v.([]features.PageRow); !ok || len(rows) == 0 {
		t.Errorf("local rows %v", v)
	}

	s, err := New(&Config{Manifest: testMan, Addr: "127.0.0.1:7308"}, nil)
	if err != nil {
		t.Fatal(err)
	}

	var ran []string

	s.OnDashboard(func(Want) Dashboard { return view() }, func(cmd, arg, _ string) { ran = append(ran, cmd+" "+arg) })
	s.SetModules(fixtureCommands(), nil)
	s.OnDesk(desk)

	addr := "127.0.0.1:7308"

	w := do(t, s, http.MethodGet, "/patrol/api/board", addr, "", nil)
	checkPreviewBoard(t, w.Code, w.Body.String(), s.token)

	if w = do(t, s, http.MethodPost, "/patrol/refresh", addr, "http://"+addr, url.Values{"t": {s.token}, "args": {`{"jobs":["items"]}`}}); w.Code != http.StatusOK || len(ran) != 1 ||
		ran[0] != "refresh items" {
		t.Errorf("command %d %v", w.Code, ran)
	}

	for _, tc := range []struct {
		method, target, origin string
		form                   url.Values
		want                   int
	}{
		{http.MethodGet, "/patrol/api/task/DEMO-101", "", nil, http.StatusOK},
		{http.MethodGet, "/patrol/api/task/NOPE-1", "", nil, http.StatusNotFound},
		{http.MethodPost, "/patrol/api/review/1/verdict", "http://" + addr, url.Values{"t": {s.token}, "v": {"approve"}}, http.StatusNotFound},
	} {
		if w = do(t, s, tc.method, tc.target, addr, tc.origin, tc.form); w.Code != tc.want {
			t.Errorf("%s %s: %d", tc.method, tc.target, w.Code)
		}
	}
}

func TestPreviewItemFilter(t *testing.T) {
	t.Parallel()

	_, desk := Preview(testRoles, testMan, testAreas)

	s, err := New(&Config{Manifest: testMan, Addr: "127.0.0.1:7309"}, nil)
	if err != nil {
		t.Fatal(err)
	}

	bus, ok := desk.(busSource)
	if !ok {
		t.Fatal("the preview desk serves no deliveries or subscriptions")
	}

	s.OnDeliveries(bus)
	s.OnSubscriptions(bus)

	checkItemRows(t, s, "/patrol/api/deliveries?settled=true&item=97", func(r DeliveryRow) int64 { return r.Item })
	checkItemRows(t, s, "/patrol/api/subscriptions?item=97", func(r SubscriptionRow) int64 { return r.Item })

	for _, bad := range []string{"x", "0x", "0", "-1"} {
		for _, p := range []string{"deliveries", "subscriptions"} {
			if w := do(t, s, http.MethodGet, "/patrol/api/"+p+"?item="+bad, "127.0.0.1:7309", "", nil); w.Code != http.StatusBadRequest {
				t.Errorf("%s item=%s: %d, want 400", p, bad, w.Code)
			}
		}
	}
}

// checkItemRows says target answers rows, none of them another item than 97.
func checkItemRows[R any](t *testing.T, s *Server, target string, item func(R) int64) {
	t.Helper()

	w := do(t, s, http.MethodGet, target, "127.0.0.1:7309", "", nil)

	var rows []R

	if err := json.Unmarshal(w.Body.Bytes(), &rows); err != nil || w.Code != http.StatusOK || len(rows) == 0 {
		t.Fatalf("%s: %d %v %s", target, w.Code, err, w.Body.String())
	}

	for _, r := range rows {
		if item(r) != 97 {
			t.Errorf("%s: row %+v has item %d, want 97", target, r, item(r))
		}
	}
}

func checkPreviewBoard(t *testing.T, code int, body, token string) {
	t.Helper()

	if code != http.StatusOK || !strings.Contains(body, `"token":"`+token) || !strings.Contains(body, `"leaders":[`) {
		t.Fatalf("board %d %s", code, body)
	}
}

func TestPreviewFeatureWork(t *testing.T) {
	t.Parallel()

	view, _ := Preview(testRoles, testMan, testAreas)
	d := view()

	rows := map[string]FeatureRow{}
	for _, r := range d.Features {
		rows[r.Name] = r
	}

	if !slices.Contains(rows["tasks"].Now, "item:201:coder:1") || !slices.Contains(rows["issues"].Now, "item:97:coder:2") {
		t.Errorf("now: tasks %v, issues %v", rows["tasks"].Now, rows["issues"].Now)
	}

	if got := rows["tasks"].Recent; len(got) != 1 || got[0].Name != "item:203:coder:1" {
		t.Errorf("tasks recent %v", got)
	}

	if got := rows["issues"].Recent; len(got) != 2 || got[0].Name != "area:steward:11" {
		t.Errorf("issues recent %v, want the steward run first", got)
	}
}

func TestPreviewAccounts(t *testing.T) {
	t.Parallel()

	now := int64(1_700_000_000)
	rows := map[string]FeatureRow{}

	for _, r := range previewFeatures(testRoles, testMan, now) {
		rows[r.Name] = r
	}

	have := map[string]bool{}
	for _, c := range previewChecks(now) {
		have[c.Name] = true
	}

	profiles := make([]string, 0, 4)
	for _, a := range previewAccounts(now) {
		profiles = append(profiles, a.Profile)
	}

	if !slices.Equal(profiles, []string{"patrol", "work", "extra", "ultra"}) {
		t.Fatalf("accounts of %v, want patrol, work, extra, ultra", profiles)
	}

	for _, p := range profiles {
		wantSubRow(t, rows, p)

		if !have["usage-"+p] || !have["limit-"+p] {
			t.Errorf("no usage and limit checks for %s", p)
		}
	}

	wantUltraWeekly(t, now)

	if r := rows["claude/work"]; r.Live || r.Holder != "limit-work" {
		t.Errorf("claude/work live %v held by %q, want held by limit-work", r.Live, r.Holder)
	}
}

// wantUltraWeekly says the ultra account shows weekly windows only.
func wantUltraWeekly(t *testing.T, now int64) {
	t.Helper()

	accounts := previewAccounts(now)
	for i := range accounts {
		if accounts[i].Profile != "ultra" {
			continue
		}

		if w := accounts[i].Windows; len(w) == 0 || slices.ContainsFunc(w, func(w AccountWindow) bool { return w.Name == "five_hour" }) {
			t.Errorf("ultra windows %+v, want weekly only", w)
		}
	}
}

// wantSubRow says the preview has the sub-feature row of profile p under claude.
func wantSubRow(t *testing.T, rows map[string]FeatureRow, p string) {
	t.Helper()

	r, ok := rows["claude/"+p]
	if !ok || r.Parent != "claude" || !slices.Equal(r.Needs, []string{"claude"}) || r.Profile != p ||
		!slices.Equal(r.LiveChecks, []string{"limit-" + p}) || !slices.Equal(r.ReadyChecks, []string{"usage-" + p}) {
		t.Errorf("claude/%s row = %+v", p, r)
	}

	if !slices.Contains(rows["claude"].NeededBy, "claude/"+p) {
		t.Errorf("claude is not needed by claude/%s: %v", p, rows["claude"].NeededBy)
	}
}

func TestPreviewFeaturesMatchManifest(t *testing.T) {
	t.Parallel()

	set := testMan.Builtin()
	rows := map[string]FeatureRow{}
	jobs := map[string]bool{}

	for _, j := range previewOtherJobs(testMan, 1_700_000_000) {
		jobs[j.Name] = true
	}

	for _, r := range previewFeatures(testRoles, testMan, 1_700_000_000) {
		rows[r.Name] = r

		for _, d := range r.Duties {
			if d.Job != "" && (!jobs[d.Job] || !slices.Contains(r.Jobs, d.Job)) {
				t.Errorf("%s duty %+v links a job the sample lacks", r.Name, d)
			}
		}
	}

	sample, ok := rows["dotfiles"]
	if !ok || sample.Class != classCustom {
		t.Errorf("preview sample row %+v, want a custom dotfiles row", sample)
	}

	delete(rows, "dotfiles")
	delete(rows, "dotfiles-sync")

	if r := rows["sample"]; r.Class != classCustom || !r.Live || !r.Ready {
		t.Errorf("preview sample row %+v, want a live and ready custom row", r)
	}

	delete(rows, "sample")

	for name := range rows {
		if strings.HasPrefix(name, "claude/") {
			delete(rows, name)
		}
	}

	if len(rows) != len(set) {
		t.Errorf("%d preview rows, want one per manifest feature (%d)", len(rows), len(set))
	}

	for name, f := range set {
		r, ok := rows[name]
		if !ok {
			t.Errorf("no preview row for %s", name)

			continue
		}

		checkPreviewRow(t, name, &r, &f)
	}
}

func checkPreviewRow(t *testing.T, name string, r *FeatureRow, f *features.Feature) {
	t.Helper()

	pubs, hears := eventsOf(f)
	got := []any{r.What, r.Icon, r.Needs, r.LiveChecks, r.ReadyChecks, r.Expert, r.Lead, r.Route, r.Parent, r.Pages, r.Publishes, r.Hears}
	want := []any{f.What, f.Icon, f.Needs, f.Live, f.Ready, f.Expert, f.Lead, f.Route, f.Parent, f.Pages, pubs, hears}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s preview row %v, want the manifest's %v", name, got, want)
	}

	if len(r.Jobs) < len(f.Jobs) || !slices.Equal(r.Jobs[:len(f.Jobs)], f.Jobs) {
		t.Errorf("%s jobs %v, want the manifest's %v first", name, r.Jobs, f.Jobs)
	}

	if len(r.Settings) != len(f.Settings) {
		t.Errorf("%s settings %+v, want the keys %v", name, r.Settings, f.Settings)
	}

	for _, s := range r.Settings {
		if s.Value == "" {
			t.Errorf("%s setting %s has no sample value", name, s.Key)
		}
	}
}

func TestPreviewSketchStates(t *testing.T) {
	t.Parallel()

	want := map[int64]string{96: "due", 97: "busy", 90: "open", 103: "open"}

	for _, c := range previewIssues(nil, nil) {
		if c.Sketch != want[c.ID] {
			t.Errorf("issue %d sketch %q, want %q", c.ID, c.Sketch, want[c.ID])
		}
	}
}

// Not parallel: it sets the preview clock env var.
func TestPreviewClockEnv(t *testing.T) {
	t.Setenv(preview.PreviewClockEnv, "1700000000")

	if now, ago := PreviewNow(), previewAgo("2m"); now != 1_700_000_000 || ago != now-120 {
		t.Errorf("now %d, 2m ago %d, want them counted from the env clock", now, ago)
	}
}

// Not parallel: a TMPDIR of its own, so no other test writes these files meanwhile.
func TestPreviewAttachmentsReused(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)

	images, docs := previewAttachments()
	if len(images) != 3 || len(docs) != 1 {
		t.Fatalf("images %v, docs %v", images, docs)
	}

	paths := slices.Concat(images, docs)
	before := make([]os.FileInfo, len(paths))

	for i, p := range paths {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}

		before[i] = fi
	}

	again, againDocs := previewAttachments()
	if !slices.Equal(again, images) || !slices.Equal(againDocs, docs) {
		t.Fatalf("second call returns %v %v, want %v %v", again, againDocs, images, docs)
	}

	for i, p := range paths {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}

		if !os.SameFile(before[i], fi) || !fi.ModTime().Equal(before[i].ModTime()) {
			t.Errorf("%s rewritten", p)
		}
	}

	if dirs, err := os.ReadDir(tmp); err != nil || len(dirs) != 1 {
		t.Errorf("temp dir holds %v, %v, want one dir", dirs, err)
	}
}

func TestPreviewLandAskShots(t *testing.T) {
	t.Parallel()

	images, docs := previewAttachments()

	for _, c := range previewIssues(images, docs) {
		if c.ID != 109 {
			continue
		}

		if len(c.Asks) != 1 || !slices.ContainsFunc(c.Asks[0].Options, func(o tracker.Option) bool { return o.Action == tracker.ActLand }) {
			t.Fatalf("asks %+v, want one with the Land action", c.Asks)
		}

		var got []string

		for _, a := range c.Artifacts {
			if a.Step/100 != 109 || a.Step%100 != 1 {
				continue
			}

			got = append(got, filepath.Base(a.Path))

			if _, err := os.Stat(a.Path); err != nil {
				t.Errorf("shot %s not on disk: %v", a.Path, err)
			}
		}

		if !slices.Equal(got, []string{"before-view.png", "after-view.png"}) {
			t.Fatalf("design shots %v, want the before and after pair", got)
		}

		return
	}

	t.Fatal("no fixture issue 109")
}

func TestPreviewVariantAskShots(t *testing.T) {
	t.Parallel()

	images, docs := previewAttachments()

	for _, c := range previewIssues(images, docs) {
		if c.ID != 85 {
			continue
		}

		p, err := IssueBanter(&c, nil, nil, "", DefaultLimits().Window)
		if err != nil {
			t.Fatal(err)
		}

		if p.Shots == nil {
			t.Fatal("the open ask shows no shots")
		}

		got := make([]string, 0, len(p.Shots.Files))

		for _, f := range p.Shots.Files {
			got = append(got, f.Caption)
		}

		if !slices.Equal(slices.Compact(got), []string{"Before", "Variant A", "Variant B", "Variant C"}) {
			t.Fatalf("captions %q", got)
		}

		for _, a := range c.Artifacts {
			if _, err := os.Stat(a.Path); err != nil {
				t.Errorf("shot %s not on disk: %v", a.Path, err)
			}
		}

		return
	}

	t.Fatal("no fixture issue 85")
}

func TestPreviewIssueStates(t *testing.T) {
	t.Parallel()

	seen := map[tracker.State]bool{}
	for _, c := range previewIssues(nil, nil) {
		seen[c.State] = true
	}

	for _, s := range []tracker.State{tracker.StateNew, tracker.StateWorking, tracker.StateLanded, tracker.StateDone, tracker.StateWontfix} {
		if !seen[s] {
			t.Errorf("no preview issue in state %q", s)
		}
	}
}

func TestPreviewItemDocsTwoGrooms(t *testing.T) {
	t.Parallel()

	_, desk := Preview(testRoles, testMan, testAreas)

	for _, id := range []int64{97, previewLandedIssue} {
		vs, err := desk.ItemDocs(t.Context(), id, tracker.DocGroom)
		if err != nil || len(vs) != 2 {
			t.Fatalf("issue %d: %d groom versions: %v, want 2", id, len(vs), err)
		}

		if len(vs[0].Changes) != 0 || vs[0].At >= vs[1].At || vs[0].Actor == "" {
			t.Errorf("issue %d versions %+v: want the first without changes, the second later, both with an actor", id, vs)
		}

		if got := changedFields(vs[1].Changes); !slices.Equal(got, []string{tracker.ChangeCause, tracker.ChangeFix, tracker.ChangeDoneWhen}) {
			t.Errorf("issue %d changed %v, want cause, fix and done when", id, got)
		}
	}
}

func TestPreviewItemDocsResult(t *testing.T) {
	t.Parallel()

	_, desk := Preview(testRoles, testMan, testAreas)

	if vs, err := desk.ItemDocs(t.Context(), previewLandedIssue, tracker.DocResult); err != nil || len(vs) != 1 || vs[0].At == 0 {
		t.Errorf("result versions %+v: %v", vs, err)
	}
}

func TestPreviewItemDocsPartPlans(t *testing.T) {
	t.Parallel()

	_, desk := Preview(testRoles, testMan, testAreas)

	spec, err := desk.ItemDocs(t.Context(), 201, tracker.DocSpec)
	if err != nil || len(spec) != 1 {
		t.Fatalf("spec versions %+v: %v", spec, err)
	}

	plans, err := desk.ItemDocs(t.Context(), 201, tracker.DocPlan)
	if err != nil || len(plans) != 2 {
		t.Fatalf("plan versions %+v: %v, want 2", plans, err)
	}

	if len(plans[0].Changes) != 0 || plans[0].At >= plans[1].At {
		t.Errorf("plan versions %+v: want the first without changes, the second later", plans)
	}

	if got := changedFields(plans[1].Changes); !slices.Equal(got, []string{tracker.ChangeCause, tracker.ChangeFix}) {
		t.Errorf("plan v2 changed %v, want cause and fix", got)
	}
}

func TestPreviewReviewDescription(t *testing.T) {
	t.Parallel()

	_, desk := Preview(testRoles, testMan, testAreas)

	for id, want := range map[int64]int{7: 2, 11: 1, 8: 1, 15: 1} {
		vs, err := desk.ItemDocs(t.Context(), id, tracker.DocDescription)
		if err != nil || len(vs) != want {
			t.Errorf("review %d description versions %+v: %v, want %d", id, vs, err, want)
		}
	}

	if fx, ok := desk.(reviewFixtures); !ok || fx.Review("15") == nil {
		t.Error("review 15 has no detail")
	}
}

// The fixture holds each state a keyboard walk of the Reviews desk needs.
func TestPreviewReviewDesk(t *testing.T) {
	t.Parallel()

	view, desk := Preview(testRoles, testMan, testAreas)
	board := view()

	states := map[int64]tracker.State{}
	for _, c := range board.Leader("inspector").Cards {
		states[c.ID] = c.State
	}

	fx, ok := desk.(reviewFixtures)
	if !ok {
		t.Fatal("the fixture desk serves no review")
	}

	for id, want := range map[int64]int{7: 0, 16: 2} {
		picked := 0

		for _, f := range fx.Review(strconv.FormatInt(id, 10)).Findings {
			picked += boolInt(f.Picked)
		}

		if states[id] != tracker.StateAsking || picked != want {
			t.Errorf("review %d is %s with %d picked, want asking with %d", id, states[id], picked, want)
		}
	}

	if states[13] != tracker.StateWorking {
		t.Errorf("review 13 is %s, want a running step", states[13])
	}

	if d, err := desk.ReviewDiff(t.Context(), 7); err != nil || d.Patch == "" {
		t.Errorf("diff of review 7: %+v, %v", d, err)
	}

	if d, err := desk.ReviewDiff(t.Context(), previewUnreadReview); err == nil || d != nil || states[previewUnreadReview] == "" {
		t.Errorf("review 8 needs a diff that cannot be read: %+v, %v", d, err)
	}
}

func TestPreviewReviewRule(t *testing.T) {
	t.Parallel()

	view, _ := Preview(testRoles, testMan, testAreas)
	board := view()

	var cards []tracker.ItemSummary

	for _, l := range board.Leaders {
		if l.Role == "inspector" {
			cards = l.Cards
		}
	}

	rule := map[int64]int64{}
	for _, c := range cards {
		rule[c.ID] = c.Rule
	}

	if !slices.ContainsFunc(board.Rules, func(r RuleRow) bool { return r.ID == rule[13] }) || rule[13] == 0 {
		t.Errorf("review 13 rule %d is not in Board.Rules", rule[13])
	}

	if rule[7] != 0 || rule[8] != 0 {
		t.Errorf("reviews 7 and 8 rules %d, %d, want none", rule[7], rule[8])
	}
}

// changedFields are the fields of changes, each once, in order.
func changedFields(changes []tracker.GroomChange) []string {
	var out []string

	for _, c := range changes {
		if !slices.Contains(out, c.Field) {
			out = append(out, c.Field)
		}
	}

	return out
}

func TestPreviewBoardVolume(t *testing.T) {
	t.Parallel()

	view, _ := Preview(testRoles, testMan, testAreas)
	board := view()

	var open, settled int

	seen := map[int64]bool{}

	var cards []tracker.ItemSummary

	for _, task := range board.Tasks {
		cards = append(cards, tracker.Summaries(task.Parts)...)
	}

	for _, l := range board.Leaders {
		cards = append(cards, l.Cards...)
	}

	for k := range cards {
		if cards[k].Banter == 0 {
			t.Errorf("%s %d has no banter count", cards[k].Kind, cards[k].ID)
		}
	}

	for _, l := range board.Leaders {
		if l.Role != tracker.RoleSteward {
			continue
		}

		for k := range l.Cards {
			c := &l.Cards[k]
			if seen[c.ID] {
				t.Errorf("issue id %d repeats", c.ID)
			}

			seen[c.ID] = true

			if c.ID >= previewBulkStart && len([]rune(c.Title)) < 70 {
				t.Errorf("generated issue %d title %q fits a 430px line", c.ID, c.Title)
			}

			open += boolInt(slices.Contains([]tracker.State{tracker.StateNew, tracker.StateGroomed}, c.State))
			settled += boolInt(slices.Contains([]tracker.State{tracker.StateDone, tracker.StateWontfix, tracker.StateMerged}, c.State))
		}
	}

	if open < 100 || settled < 450 {
		t.Errorf("open %d, settled %d, want at least 100 and 450", open, settled)
	}
}

// The steward's card of open issue 97 is a summary with a trail; the desk answers its full record and an open review's.
func TestPreviewIssueViewIsFull(t *testing.T) {
	t.Parallel()

	view, desk := Preview(testRoles, testMan, testAreas)
	b := view()

	i := slices.IndexFunc(b.Leader(tracker.RoleSteward).Cards, func(c tracker.ItemSummary) bool { return c.ID == 97 })
	if i < 0 {
		t.Fatal("no steward card 97")
	}

	raw, err := encode(b.Leader(tracker.RoleSteward).Cards[i])
	if err != nil {
		t.Fatal(err)
	}

	var fields map[string]json.RawMessage
	if err = json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}

	for _, gone := range []string{"docs", "steps", "asks"} {
		if _, ok := fields[gone]; ok {
			t.Errorf("the board card of 97 carries %s", gone)
		}
	}

	if _, ok := fields["trail"]; !ok {
		t.Error("the board card of 97 has no trail")
	}

	if v, verr := desk.IssueView(t.Context(), 97); verr != nil || len(v.Steps) == 0 || len(v.Docs) == 0 {
		t.Errorf("issue 97: %d steps, %d docs, %v; want both", len(v.Steps), len(v.Docs), verr)
	}

	if v, verr := desk.IssueView(t.Context(), 7); verr != nil || v.Kind != tracker.KindReview || len(v.Steps) == 0 || len(v.Asks) == 0 {
		t.Errorf("review 7: %q with %d steps, %d asks, %v; want both", v.Kind, len(v.Steps), len(v.Asks), verr)
	}
}

// On the previewBulk board a changed card's title sends that card's key alone, a small share of the leaders key.
func TestBulkPatchIsOneCard(t *testing.T) {
	t.Parallel()

	view, _ := Preview(testRoles, testMan, testAreas)
	b := view()
	b.Leaders = slices.Clone(b.Leaders)

	wire := func(d *Dashboard) (keys, wire boardKeys) {
		raw, err := encode(d)
		if err != nil {
			t.Fatal(err)
		}

		if keys, err = splitKeys(raw); err != nil {
			t.Fatal(err)
		}

		if wire, err = wireKeys(keys, nil); err != nil {
			t.Fatal(err)
		}

		return keys, wire
	}

	keys, before := wire(&b)
	steward := b.Leader(tracker.RoleSteward)
	steward.Cards = slices.Clone(steward.Cards)

	i := slices.IndexFunc(steward.Cards, func(c tracker.ItemSummary) bool { return c.ID == previewBulkStart })
	if i < 0 {
		t.Fatal("no bulk card")
	}

	steward.Cards[i].Title += " again"
	_, after := wire(&b)

	p := diffKeys(before, after)
	if set := slices.Sorted(maps.Keys(p.Set)); !slices.Equal(set, []string{cardKey(tracker.RoleSteward, previewBulkStart)}) ||
		len(p.Del) != 0 {
		t.Fatalf("patch sets %v and deletes %v, want the changed card alone", set, p.Del)
	}

	patch, err := encode(p)
	if err != nil {
		t.Fatal(err)
	}

	card, err := encode(steward.Cards[i])
	if err != nil {
		t.Fatal(err)
	}

	t.Logf("board %d B, leaders %d B, card %d B, patch %d B", len(mustEncode(t, keys)), len(keys[leadersKey]), len(card), len(patch))

	if len(patch) >= 2*len(card) || len(patch)*20 >= len(keys[leadersKey]) {
		t.Errorf("patch %d B for a %d B card of a %d B leaders key", len(patch), len(card), len(keys[leadersKey]))
	}
}

func mustEncode(t *testing.T, v any) []byte {
	t.Helper()

	b, err := encode(v)
	if err != nil {
		t.Fatal(err)
	}

	return b
}

func boolInt(b bool) int {
	if b {
		return 1
	}

	return 0
}

func TestPreviewAddInstruction(t *testing.T) {
	t.Parallel()

	view, desk := Preview(testRoles, testMan, testAreas)
	before := len(view().Instructions)

	id, err := desk.AddInstruction(t.Context(), "be brief", "", previewTexts, []string{"group/lesson"}, true)
	if err != nil {
		t.Fatal(err)
	}

	got := view().Instructions
	if len(got) != before+1 {
		t.Fatalf("instructions %d, want %d", len(got), before+1)
	}

	if w := got[len(got)-1]; w.ID != id || w.Text != "be brief" || w.Target != previewTexts || !w.AskOff || w.State != "on" ||
		!slices.Equal(w.Marks, []InstructionMark{{Repo: "group/lesson"}}) {
		t.Errorf("new instruction %+v", w)
	}

	if next, _ := desk.AddInstruction(t.Context(), "again", "", previewTriage, nil, false); next == id {
		t.Errorf("id %d reused", next)
	}
}

func TestPreviewEditInstruction(t *testing.T) {
	t.Parallel()

	view, desk := Preview(testRoles, testMan, testAreas)
	before := stewardUse(view().InstructionUse)

	if err := desk.EditInstruction(t.Context(), 2, "Keep it short.", "recipe", previewTriage, nil, true); err != nil {
		t.Fatal(err)
	}

	got := view()

	if w := got.Instructions[1]; w.Text != "Keep it short." || w.Detail != "recipe" || w.Target != previewTriage || !w.AskOff {
		t.Errorf("edited instruction %+v", w)
	}

	if want := before + len("Keep it short.") - len("Keep the steward's commit subjects under 60 bytes."); stewardUse(got.InstructionUse) != want {
		t.Errorf("steward use %d, want %d", stewardUse(got.InstructionUse), want)
	}

	if err := desk.EditInstruction(t.Context(), 99, "x", "", previewTriage, nil, false); err == nil {
		t.Error("an unknown instruction saved")
	}

	if err := desk.EditInstruction(t.Context(), 4, "x", "", previewRequest, []string{"gitlab/acme/go/lesson"}, false); err != nil {
		t.Fatal(err)
	}

	if m := view().Instructions[3].Marks; len(m) != 1 || m[0].Task != "DEMO-101" {
		t.Errorf("marks after an edit that keeps one repo: %+v", m)
	}
}

func TestPreviewSessions(t *testing.T) {
	t.Parallel()

	var ask bool

	for _, s := range previewSessions() {
		if want := !strings.HasPrefix(s.Name, "chat-"); s.Call != want {
			t.Errorf("%s: call %v, want %v", s.Name, s.Call, want)
		}

		if strings.HasPrefix(s.Name, "item:") && s.Item == "" {
			t.Errorf("%s: no item kind", s.Name)
		}

		ask = ask || s.Name == "ask:sage:3"
	}

	if !ask {
		t.Error("no ask:sage:3 session")
	}
}

func stewardUse(use []InstructionUse) int {
	for _, u := range use {
		if u.Agent == "steward" {
			return u.Used
		}
	}

	return -1
}

var testAreas = area.Areas{
	{Agent: area.Steward, Name: agents.Of(area.Steward).Nick, Title: "Steward", Critter: area.Critter{Kind: "steward"}, Scope: area.ScopeAny,
		Deep: 6 * time.Hour},
	{Agent: "guard", Name: agents.Of("guard").Nick, Title: "Security", Critter: area.Critter{Kind: "badger", Name: "security"}, Scope: area.ScopePatrol,
		Jobs: []area.AgentJob{{Name: "security", Every: 24 * time.Hour, Timeout: 15 * time.Minute}}, Deep: 168 * time.Hour},
}

func TestEncodeLeaderBoard(t *testing.T) {
	t.Parallel()

	view, _ := Preview(testRoles, testMan, testAreas)
	d := view()
	d.Leader("inspector").Cards = []tracker.ItemSummary{{ID: 7, Kind: tracker.KindReview, Shape: tracker.Shape{Level: tracker.LevelApprove},
		Extra: tracker.Extra{Auto: true}, Column: tracker.ColVerdict, Findings: map[string]int{"should": 2}}}

	b, err := encode(d)
	if err != nil {
		t.Fatal(err)
	}

	s := string(b)
	leaders := `"leaders":[{"role":"steward","name":"` + agents.Of("steward").Nick + `","state":"asks you"`

	for _, want := range []string{leaders, `"tasks":[{"key":"DEMO-101"`,
		`"route":[{"step":"plan","status":"done"}`, `"column":"yours"`, `"rules":[{"id":1`, `"matched":1`, `"areas":[`, `"security":{`,
		`"cards":[{"id":`, `"level":"approve"`, `"auto":true`, `"column":"verdict"`, `"findings":{"should":2}`, `"registry":{`} {
		if !strings.Contains(s, want) {
			t.Errorf("board lacks %s", want)
		}
	}

	detail, err := encode(TaskDetail{Key: "K-1", Stage: "design", Design: &PendingDesign{Parts: []tracker.PartSpec{{Name: "api"}}, File: []string{"api"}}})
	if err != nil || !strings.Contains(string(detail), `"design":{"parts":[{"name":"api"`) || !strings.Contains(string(detail), `"stage":"design"`) {
		t.Errorf("task detail %s %v", detail, err)
	}
}

// getJSON decodes the 200 answer of path on s into v.
func getJSON(t *testing.T, s *Server, host, path string, v any) {
	t.Helper()

	w := do(t, s, http.MethodGet, path, host, "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
	}

	if err := json.Unmarshal(w.Body.Bytes(), v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

// runtimeSource is what cli/preview.go wires into OnRuntime.
type runtimeSource interface {
	Runtime(ctx context.Context) vitals.Reading
}

func TestPreviewRuntime(t *testing.T) {
	t.Parallel()

	const host = "127.0.0.1:7312"

	_, desk := Preview(testRoles, testMan, testAreas)

	src, ok := desk.(runtimeSource)
	if !ok {
		t.Fatal("the preview desk serves no runtime")
	}

	s, err := New(&Config{Manifest: testMan, Addr: host}, nil)
	if err != nil {
		t.Fatal(err)
	}

	s.OnRuntime(src.Runtime)

	var r vitals.Reading

	getJSON(t, s, host, "/patrol/api/runtime", &r)
	checkRuntimeFixture(t, &r)
}

// previewProfilesServer wires the capture routes from desk as cli/preview.go does.
func previewProfilesServer(t *testing.T, desk Desk, host string) *Server {
	t.Helper()

	src, ok := desk.(Profiles)
	if !ok {
		t.Fatal("the desk serves no captures")
	}

	s, err := New(&Config{Manifest: testMan, Addr: host}, nil)
	if err != nil {
		t.Fatal(err)
	}

	s.OnProfiles(src)

	return s
}

// checkCaptures says s serves newest-first captures, each against the next, a DB-wait group first, the oldest alone, 404 for a stranger.
func checkCaptures(t *testing.T, s *Server, host string) {
	t.Helper()

	var list []profile.Entry

	getJSON(t, s, host, "/patrol/api/profiles", &list)

	if len(list) < 3 {
		t.Fatalf("list %+v", list)
	}

	for i, e := range list {
		var o profile.Opened

		getJSON(t, s, host, "/patrol/api/profiles/"+e.Name, &o)

		var against *profile.Entry
		if i+1 < len(list) {
			against = &list[i+1]
		}

		checkCapture(t, &o, e, against)
	}

	if w := do(t, s, http.MethodGet, "/patrol/api/profiles/nope", host, "", nil); w.Code != http.StatusNotFound {
		t.Errorf("unknown name: %d", w.Code)
	}
}

// checkCapture says o is the capture e opened against the one before it, with a DB-wait group of a stack first.
func checkCapture(t *testing.T, o *profile.Opened, e profile.Entry, against *profile.Entry) {
	t.Helper()

	if o.Name != e.Name || o.Reason != e.Reason || o.At != e.At || len(o.Pools) == 0 {
		t.Errorf("capture %s: %+v", e.Name, o)
	}

	if !reflect.DeepEqual(o.Against, against) {
		t.Errorf("capture %s against %+v, want %+v", e.Name, o.Against, against)
	}

	if len(o.Groups) == 0 || !o.Groups[0].DBWait || len(o.Groups[0].Stack) == 0 {
		t.Errorf("capture %s groups %+v", e.Name, o.Groups)
	}
}

func TestPreviewProfiles(t *testing.T) {
	t.Parallel()

	const host = "127.0.0.1:7314"

	_, desk := Preview(testRoles, testMan, testAreas)

	checkCaptures(t, previewProfilesServer(t, desk, host), host)
}

// checkRuntimeFixture says r is a full fixture Reading: groups summing to Goroutines, two pools one of them saturated, a hold and busy jobs.
func checkRuntimeFixture(t *testing.T, r *vitals.Reading) {
	t.Helper()

	if sum := funcTotal(r.Funcs); len(r.Funcs) < 12 || sum != r.Goroutines {
		t.Errorf("%d groups sum to %d of %d goroutines", len(r.Funcs), sum, r.Goroutines)
	}

	if len(r.Pools) != 2 || !slices.ContainsFunc(slices.Collect(maps.Values(r.Pools)), saturatedPool) {
		t.Errorf("want two pools, one saturated: %+v", r.Pools)
	}

	if !runtimeGauges(r) || len(r.Busy) == 0 {
		t.Errorf("incomplete reading: %+v", r)
	}

	if !openHolds(r.Writer) {
		t.Errorf("want holds with an open one: %+v", r.Writer)
	}

	checkRuntimeLabels(t, r)
}

const longLabel = 40

// checkRuntimeLabels says every pool has callers by total descending, and a query label, a func name and a hold label are long.
func checkRuntimeLabels(t *testing.T, r *vitals.Reading) {
	t.Helper()

	var labels []string

	for pool := range r.Pools {
		qs := r.Queries[pool]
		if len(qs) == 0 {
			t.Errorf("pool %s has no queries", pool)
		}

		if !slices.IsSortedFunc(qs, func(a, b vitals.Query) int { return cmp.Compare(b.TotalUS, a.TotalUS) }) {
			t.Errorf("pool %s queries not sorted by total: %+v", pool, qs)
		}

		for _, q := range qs {
			labels = append(labels, q.Label)
		}
	}

	if !slices.ContainsFunc(labels, func(s string) bool { return len(s) >= longLabel }) {
		t.Errorf("want a query label of %d+ characters: %q", longLabel, labels)
	}

	if !slices.ContainsFunc(r.Funcs, func(f vitals.Func) bool { return len(f.Name) >= longLabel }) {
		t.Errorf("want a func name of %d+ characters: %+v", longLabel, r.Funcs)
	}

	if !slices.ContainsFunc(r.Writer, func(h vitals.Hold) bool { return len(h.Label) >= longLabel }) {
		t.Errorf("want a hold label of %d+ characters: %+v", longLabel, r.Writer)
	}
}

func openHolds(holds []vitals.Hold) bool {
	return len(holds) >= 2 && slices.ContainsFunc(holds, func(h vitals.Hold) bool { return h.Open && h.Label != "" && h.AgeMS > 0 })
}

func funcTotal(funcs []vitals.Func) int {
	sum := 0
	for _, f := range funcs {
		sum += f.Count
	}

	return sum
}

func saturatedPool(p vitals.Pool) bool { return p.InUse == p.Max && p.Waits > 0 && p.WaitMS > 0 }

func runtimeGauges(r *vitals.Reading) bool {
	return r.UptimeS != 0 && r.HeapLive != 0 && r.AllocRate != 0 && r.GCCPU != 0
}

func TestPreviewBus(t *testing.T) {
	t.Parallel()

	const host = "127.0.0.1:7311"

	_, desk := Preview(testRoles, testMan, testAreas)

	s, err := New(&Config{Manifest: testMan, Addr: host}, nil)
	if err != nil {
		t.Fatal(err)
	}

	bus, ok := desk.(busSource)
	if !ok {
		t.Fatal("the preview desk serves no deliveries or subscriptions")
	}

	s.OnDeliveries(bus)
	s.OnSubscriptions(bus)

	var deliveries []DeliveryRow

	getJSON(t, s, host, "/patrol/api/deliveries?settled=true&runs=true", &deliveries)
	checkPreviewDeliveries(t, deliveries)

	var open []DeliveryRow

	getJSON(t, s, host, "/patrol/api/deliveries", &open)

	if len(open) == 0 || len(open) >= len(deliveries) {
		t.Errorf("%d open deliveries of %d", len(open), len(deliveries))
	}

	var subs []SubscriptionRow

	getJSON(t, s, host, "/patrol/api/subscriptions", &subs)
	checkPreviewSubscriptions(t, subs)
}

func TestPreviewRecords(t *testing.T) {
	t.Parallel()

	_, desk := Preview(testRoles, testMan, testAreas)

	r, ok := desk.(Records)
	if !ok {
		t.Fatal("the preview desk serves no records")
	}

	s, err := New(&Config{Manifest: testMan}, nil)
	if err != nil {
		t.Fatal(err)
	}

	s.OnRecords(r)

	for _, c := range []struct {
		table, id string
		out, in   RecordRef
	}{
		{"delivery", "1", RecordRef{Table: "event", Column: "seq", ID: "4021"}, RecordRef{Table: "delivery", Column: "reply_to", ID: "5"}},
		{"delivery", "4", RecordRef{Table: "task", Column: "key", ID: "DEMO-101"}, RecordRef{}},
		{"delivery", "5", RecordRef{Table: "task", Column: "key", ID: "DEMO-101"}, RecordRef{}},
		{"event", "4021", RecordRef{Table: "task", Column: "key", ID: "DEMO-101"}, RecordRef{Table: "delivery", Column: "cause_event", ID: "1"}},
		{"call", "77", RecordRef{Table: "session", Column: "name", ID: "item:203:coder:1"}, RecordRef{}},
	} {
		checkPreviewRecord(t, s, c.table, c.id, c.out, c.in)
	}

	for _, row := range previewSubscriptions(time.Now().Unix()) {
		id := strconv.FormatInt(row.ID, 10)

		var rec RecordView

		getJSON(t, s, defaultAddr, "/patrol/api/record/subscription/"+id, &rec)

		for _, want := range [][2]string{{"id", id}, {"state", strconv.Quote(row.State)}} {
			if !slices.ContainsFunc(rec.Fields, func(f RecordField) bool { return f.Name == want[0] && string(f.Value) == want[1] }) {
				t.Errorf("subscription/%s lacks %s = %s: %+v", id, want[0], want[1], rec.Fields)
			}
		}
	}

	var mr RecordView

	// The MR's id is a URL, escaped as the page sends it.
	getJSON(t, s, defaultAddr, "/patrol/api/record/mr/"+url.PathEscape(previewMR), &mr)

	if mr.Table != "mr" || mr.ID != previewMR ||
		!slices.ContainsFunc(mr.Fields, func(f RecordField) bool { return f.Name == "todo" && len(f.Value) > 2 }) {
		t.Errorf("mr record: %+v", mr)
	}

	if w := do(t, s, http.MethodGet, "/patrol/api/record/event/1", defaultAddr, "", nil); w.Code != http.StatusNotFound {
		t.Errorf("unknown record: %d, want 404", w.Code)
	}
}

func TestPreviewCalls(t *testing.T) {
	t.Parallel()

	_, desk := Preview(testRoles, testMan, testAreas)

	calls, ok := desk.(Calls)
	if !ok {
		t.Fatal("the preview desk serves no calls")
	}

	recs, ok := desk.(Records)
	if !ok {
		t.Fatal("the preview desk serves no records")
	}

	s, err := New(&Config{Manifest: testMan}, nil)
	if err != nil {
		t.Fatal(err)
	}

	s.OnCalls(calls)
	s.OnRecords(recs)

	var page CallPage

	getJSON(t, s, defaultAddr, "/patrol/api/calls", &page)

	all := page.Entries

	for before := page.Before; before != "" && len(all) < page.Total; {
		var next CallPage

		getJSON(t, s, defaultAddr, "/patrol/api/calls?before="+before, &next)

		all, before = append(all, next.Entries...), next.Before
	}

	if page.Before == "" || len(page.Entries) != page.Window || len(all) != page.Total {
		t.Errorf("%d calls of %d, the first portion %d", len(all), page.Total, len(page.Entries))
	}

	kinds, statuses := map[string]bool{}, map[string]bool{}

	for _, c := range all {
		kinds[c.Kind], statuses[c.Status] = true, true

		getJSON(t, s, defaultAddr, "/patrol/api/record/call/"+strconv.FormatInt(c.ID, 10), &RecordView{})
	}

	for _, kind := range append(page.Kinds, "") {
		if !kinds[kind] {
			t.Errorf("no call of kind %q", kind)
		}
	}

	for _, status := range page.Statuses {
		if !statuses[status] {
			t.Errorf("no call of status %q", status)
		}
	}
}

func TestPreviewBanterPages(t *testing.T) {
	t.Parallel()

	_, desk := Preview(testRoles, testMan, testAreas)

	pages := map[string]func(before string) (*BanterPage, error){
		"issue 97": func(before string) (*BanterPage, error) { return desk.IssueBanter(t.Context(), 97, before) },
		"steward":  func(before string) (*BanterPage, error) { return desk.AreaBanter(t.Context(), area.Steward, before) },
	}

	for name, read := range pages {
		checkLongBanter(t, name, read)
	}

	if _, err := desk.AreaBanter(t.Context(), "nobody", ""); err == nil {
		t.Error("an unknown agent has a banter")
	}
}

// busWindows fails unless the window routes of s page the preview deliveries and subscriptions over more than one page.
func busWindows(t *testing.T, s *Server) {
	t.Helper()

	var first, next DeliveryPage

	const deliveries = "/patrol/api/deliveries/window?settled=true&runs=true"

	getJSON(t, s, defaultAddr, deliveries, &first)
	getJSON(t, s, defaultAddr, deliveries+"&before="+url.QueryEscape(first.Before), &next)

	if len(first.Entries) != DefaultLimits().Window || first.Before == "" || first.Counts.Open == 0 ||
		len(next.Entries) != min(DefaultLimits().Window, first.Total-DefaultLimits().Window) ||
		(first.Total <= 2*DefaultLimits().Window) != (next.Before == "") {
		t.Errorf("delivery windows %d and %d of %d, before %q and %q", len(first.Entries), len(next.Entries), first.Total, first.Before, next.Before)
	}

	var subs, rest SubscriptionPage

	const subscriptions = "/patrol/api/subscriptions/window"

	getJSON(t, s, defaultAddr, subscriptions, &subs)
	getJSON(t, s, defaultAddr, subscriptions+"?before="+url.QueryEscape(subs.Before), &rest)

	if len(subs.Entries) != DefaultLimits().Window || subs.Before == "" ||
		len(rest.Entries) != min(DefaultLimits().Window, subs.Total-DefaultLimits().Window) ||
		(subs.Total <= 2*DefaultLimits().Window) != (rest.Before == "") {
		t.Errorf("subscription windows %d and %d of %d, before %q and %q", len(subs.Entries), len(rest.Entries), subs.Total, subs.Before, rest.Before)
	}
}

func TestPreviewItemBanterAndBusWindows(t *testing.T) {
	t.Parallel()

	_, desk := Preview(testRoles, testMan, testAreas)

	checkLongBanter(t, "part 201", func(before string) (*BanterPage, error) {
		return desk.IssueBanter(t.Context(), previewTalkPart, before)
	})

	if p, err := desk.IssueBanter(t.Context(), 12, ""); err != nil || p.Total < 2 || p.Window != DefaultLimits().Window {
		t.Errorf("review 12 banter %+v, %v, want its comments in a window", p, err)
	}

	bus, ok := desk.(busSource)
	if !ok {
		t.Fatal("the preview desk serves no bus pages")
	}

	s, err := New(&Config{Manifest: testMan}, nil)
	if err != nil {
		t.Fatal(err)
	}

	s.OnDeliveries(bus)
	s.OnSubscriptions(bus)
	busWindows(t, s)
}

// checkLongBanter fails unless read answers a full first window with more below and a next page that shares no entry with it.
func checkLongBanter(t *testing.T, name string, read func(before string) (*BanterPage, error)) {
	t.Helper()

	first, err := read("")
	if err != nil {
		t.Fatal(err)
	}

	if got, want := [3]any{len(first.Entries), first.Total > first.Window, first.Before != ""}, [3]any{first.Window, true, true}; got != want {
		t.Fatalf("%s first page holds %v, want a full window with more below", name, got)
	}

	next, err := read(first.Before)
	if err != nil || len(next.Entries) == 0 || next.Total != first.Total {
		t.Fatalf("%s next page %+v, %v", name, next, err)
	}

	for _, k := range keysOf(next) {
		if slices.Contains(keysOf(first), k) {
			t.Errorf("%s: %s is on both pages", name, k)
		}
	}
}

func TestPreviewJobRuns(t *testing.T) {
	t.Parallel()

	_, desk := Preview(testRoles, testMan, testAreas)
	s := serveJobRuns(t, desk)

	var first, rest jobrun.Page

	getJSON(t, s, defaultAddr, "/patrol/api/job-runs?job=backup", &first)

	if len(first.Runs) != JobRunsPage || first.Total != 25 || first.Runs[0].ID < first.Runs[1].ID {
		t.Fatalf("first page %d runs of %d, want %d of 25 newest first", len(first.Runs), first.Total, JobRunsPage)
	}

	last := first.Runs[len(first.Runs)-1].ID

	getJSON(t, s, defaultAddr, "/patrol/api/job-runs?job=backup&before="+strconv.FormatInt(last, 10), &rest)

	if len(rest.Runs) != 5 || rest.Total != 25 || rest.Runs[0].ID >= last {
		t.Errorf("next page %d runs of %d below %d, want 5 of 25", len(rest.Runs), rest.Total, last)
	}

	var none jobrun.Page

	getJSON(t, s, defaultAddr, "/patrol/api/job-runs?job=nothing", &none)

	if none.Runs == nil || len(none.Runs) != 0 || none.Total != 0 {
		t.Errorf("unknown job %+v, want an empty page", none)
	}

	checkPreviewJobRunRecord(t, s, first.Runs[1].ID)
}

func TestPreviewCheckRuns(t *testing.T) {
	t.Parallel()

	_, desk := Preview(testRoles, testMan, testAreas)
	s := serveCheckRuns(t, desk)

	var first, rest CheckRunPage

	getJSON(t, s, defaultAddr, "/patrol/api/check-runs?check=internet", &first)
	wantFirstCheckRuns(t, &first)

	last := first.Runs[len(first.Runs)-1].ID

	getJSON(t, s, defaultAddr, "/patrol/api/check-runs?check=internet&before="+strconv.FormatInt(last, 10), &rest)

	if len(rest.Runs) != CheckRunsPage || rest.Total != 100 || rest.Runs[0].ID >= last {
		t.Errorf("next page %d attempts below %d, want %d", len(rest.Runs), last, CheckRunsPage)
	}

	var none CheckRunPage

	getJSON(t, s, defaultAddr, "/patrol/api/check-runs?check=nothing", &none)

	if none.Runs == nil || len(none.Runs) != 0 || none.Total != 0 {
		t.Errorf("unknown check %+v, want an empty page", none)
	}
}

// wantFirstCheckRuns fails unless p is internet's first page of 100, newest first, with a change to down among them.
func wantFirstCheckRuns(t *testing.T, p *CheckRunPage) {
	t.Helper()

	changed := slices.ContainsFunc(p.Runs, func(r CheckRun) bool { return r.Changed && r.State == "down" && r.Output != "" })
	if len(p.Runs) != CheckRunsPage || p.Total != 100 || p.Runs[0].ID < p.Runs[1].ID || p.Runs[0].At == 0 || !changed {
		t.Fatalf("first page %+v of %d, want %d of 100 newest first with a change to down", p.Runs, p.Total, CheckRunsPage)
	}
}

// serveCheckRuns is a server whose check-runs route the desk answers.
func serveCheckRuns(t *testing.T, desk Desk) *Server {
	t.Helper()

	runs, ok := desk.(CheckRuns)
	if !ok {
		t.Fatal("the desk serves no check runs")
	}

	s, err := New(&Config{Manifest: testMan}, nil)
	if err != nil {
		t.Fatal(err)
	}

	s.OnCheckRuns(runs)

	return s
}

// checkPreviewJobRunRecord fails unless the route serves the job_run record of run id with its status, took, error and output.
func checkPreviewJobRunRecord(t *testing.T, s *Server, id int64) {
	t.Helper()

	var rec RecordView

	getJSON(t, s, defaultAddr, "/patrol/api/record/job_run/"+strconv.FormatInt(id, 10), &rec)

	for _, name := range []string{"status", "took", "error", "output"} {
		if !slices.ContainsFunc(rec.Fields, func(f RecordField) bool { return f.Name == name }) {
			t.Errorf("job_run record lacks %s: %+v", name, rec.Fields)
		}
	}
}

func TestPreviewDeliveryRecordFields(t *testing.T) {
	t.Parallel()

	_, desk := Preview(testRoles, testMan, testAreas)

	r, ok := desk.(Records)
	if !ok {
		t.Fatal("the preview desk serves no records")
	}

	for id, want := range map[string]map[string]string{
		"4": {"reason": `"attempts"`, "last_error": `"no session for chat-1"`},
		"5": {"transport": `"read"`, "reason": `"cancelled"`, "closed_by": `"user"`},
	} {
		rec, err := r.Record(t.Context(), "delivery", id)
		if err != nil {
			t.Fatal(err)
		}

		got := map[string]string{}
		for _, f := range rec.Fields {
			got[f.Name] = string(f.Value)
		}

		for name, v := range want {
			if got[name] != v {
				t.Errorf("delivery/%s %s = %q, want %s", id, name, got[name], v)
			}
		}
	}
}

// checkPreviewRecord fails unless the route serves table/id with the ref out and, unless zero, the ref in.
func checkPreviewRecord(t *testing.T, s *Server, table, id string, out, in RecordRef) {
	t.Helper()

	var rec RecordView

	getJSON(t, s, defaultAddr, "/patrol/api/record/"+table+"/"+id, &rec)

	if rec.Table != table || rec.ID != id || rec.Owner == "" || len(rec.Fields) == 0 {
		t.Errorf("%s/%s: %+v", table, id, rec)
	}

	if !slices.ContainsFunc(rec.Fields, func(f RecordField) bool { return f.Ref != nil && *f.Ref == out }) {
		t.Errorf("%s/%s lacks the ref out %+v", table, id, out)
	}

	if in != (RecordRef{}) && !slices.ContainsFunc(rec.In, func(g RecordIn) bool { return slices.Contains(g.Refs, in) }) {
		t.Errorf("%s/%s lacks the ref in %+v: %+v", table, id, in, rec.In)
	}
}

// busSource is a desk that serves both bus pages.
type busSource interface {
	Deliveries
	Subscriptions
}

func checkPreviewDeliveries(t *testing.T, deliveries []DeliveryRow) {
	t.Helper()

	if len(deliveries) <= 30 {
		t.Errorf("%d deliveries, want more than 30", len(deliveries))
	}

	seen := map[string]bool{}

	for i := range deliveries {
		r := &deliveries[i]
		seen[r.Source+" "+r.State] = true

		if r.Stuck {
			seen["stuck"] = true
		}

		if r.Source != "delivery" && r.Session != "" {
			seen[r.Source+" session"] = true
		}
	}

	for _, want := range []string{"delivery queued", "delivery delivered", "delivery read", "delivery failed", "delivery cancelled", "stuck",
		"step running", "step session", "step done", "run running", "run session", "run findings"} {
		if !seen[want] {
			t.Errorf("deliveries lack %q", want)
		}
	}
}

func checkPreviewSubscriptions(t *testing.T, subs []SubscriptionRow) {
	t.Helper()

	if len(subs) <= 30 {
		t.Errorf("%d subscriptions, want more than 30", len(subs))
	}

	states := map[string]bool{}

	for i := range subs {
		states[subs[i].State] = true

		if subs[i].State == "failed" && subs[i].Failures == 0 {
			t.Errorf("failed subscription %d has no failures", subs[i].ID)
		}
	}

	for _, want := range []string{"open", "failed", "fired", "cancelled", "expired"} {
		if !states[want] {
			t.Errorf("subscriptions lack state %q", want)
		}
	}
}

func TestFilterDeliveries(t *testing.T) {
	t.Parallel()

	rows := []DeliveryRow{
		{ID: 1, Source: "delivery", Member: "steward", Recipient: "area:steward:1", Kind: "message", State: "queued", Transport: "queued", At: 100},
		{ID: 2, Source: "delivery", Member: "coder", Recipient: "item:5:coder:1", Kind: "action", State: "read", Transport: "read", At: 300},
		{ID: 3, Source: "delivery", Member: "planner", Recipient: "DEMO-1", Kind: "question", State: "delivered", Transport: "delivered", Conversation: "open", At: 200},
		{ID: 4, Source: "delivery", Member: "planner", Recipient: "DEMO-1", Kind: "question", State: "delivered", Transport: "delivered", Conversation: "answered", At: 250},
		{ID: 5, Source: "delivery", Member: "steward", Recipient: "area:steward:1", Kind: "action", State: "cancelled", Transport: "read", At: 150},
		{ID: 6, Source: "step", Member: "coder", Recipient: "item:5:coder:1", Kind: "step", State: "running", At: 400},
		{ID: 7, Source: "run", Member: "steward", Recipient: "steward", Kind: "run", State: "findings", At: 120},
	}

	ids := func(f DeliveryFilter) []int64 {
		out := make([]int64, 0, len(rows))

		for _, r := range filterDeliveries(rows, f) {
			out = append(out, r.ID)
		}

		return out
	}

	for name, c := range map[string]struct {
		f    DeliveryFilter
		want []int64
	}{
		"open":                   {DeliveryFilter{}, []int64{1, 3}},
		"settled":                {DeliveryFilter{Settled: true}, []int64{1, 2, 3, 4, 5}},
		"member":                 {DeliveryFilter{Settled: true, Member: "steward"}, []int64{1, 5}},
		"recipient":              {DeliveryFilter{Settled: true, Member: "item:5:coder:1"}, []int64{2}},
		"kind":                   {DeliveryFilter{Settled: true, Kind: "action"}, []int64{2, 5}},
		"state":                  {DeliveryFilter{Settled: true, State: "cancelled"}, []int64{5}},
		"runs open":              {DeliveryFilter{Runs: true}, []int64{6, 3, 1}},
		"runs settled":           {DeliveryFilter{Runs: true, Settled: true}, []int64{6, 2, 4, 3, 5, 7, 1}},
		"runs kind":              {DeliveryFilter{Runs: true, Settled: true, Kind: "run"}, []int64{7}},
		"runs member and state":  {DeliveryFilter{Runs: true, Settled: true, Member: "coder", State: "running"}, []int64{6}},
		"member without matches": {DeliveryFilter{Settled: true, Member: "nobody"}, nil},
	} {
		if got := ids(c.f); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}

	if got := filterDeliveries(nil, DeliveryFilter{}); got == nil {
		t.Error("an empty answer is nil, which encodes as null")
	}
}

// journalRoutes is a server whose journal and record routes desk answers, as cli/preview.go wires them.
func journalRoutes(t *testing.T, desk Desk) *Server {
	t.Helper()

	src, ok := desk.(JournalSource)
	if !ok {
		t.Fatal("the desk serves no journal")
	}

	recs, ok := desk.(Records)
	if !ok {
		t.Fatal("the desk serves no records")
	}

	s, err := New(&Config{Manifest: testMan}, nil)
	if err != nil {
		t.Fatal(err)
	}

	s.OnReadJournal(src.ReadJournal())
	s.OnRecords(recs)

	return s
}

// getJournal is the journal route's answer for query.
func getJournal(t *testing.T, s *Server, query string) []journal.Event {
	t.Helper()

	var events []journal.Event

	getJSON(t, s, defaultAddr, "/patrol/api/journal?"+query, &events)

	return events
}

func TestPreviewJournalPages(t *testing.T) {
	t.Parallel()

	_, desk := Preview(testRoles, testMan, testAreas)
	s := journalRoutes(t, desk)

	all := getJournal(t, s, "limit="+strconv.Itoa(journalMax))
	if len(all) <= 2*DefaultLimits().Window {
		t.Fatalf("%d fixture events, want more than two pages", len(all))
	}

	newest := getJournal(t, s, "")

	if len(newest) != DefaultLimits().Window || !slices.IsSorted(seqsOf(newest)) || newest[DefaultLimits().Window-1].Seq != 4021 {
		t.Fatalf("newest page %d events ending at %d, want %d oldest first ending at 4021", len(newest), newest[len(newest)-1].Seq, DefaultLimits().Window)
	}

	if !slices.ContainsFunc(newest, func(e journal.Event) bool { return len(e.Deliveries) > 0 }) {
		t.Error("no event of the newest page carries deliveries")
	}

	second := getJournal(t, s, "before="+strconv.FormatInt(newest[0].Seq, 10))
	if len(second) != DefaultLimits().Window || second[DefaultLimits().Window-1].Seq != newest[0].Seq-1 {
		t.Fatalf("page before %d: %d events ending at %d", newest[0].Seq, len(second), second[len(second)-1].Seq)
	}

	third := getJournal(t, s, "before="+strconv.FormatInt(second[0].Seq, 10))
	if len(third) != DefaultLimits().Window {
		t.Errorf("third page %d events, want %d", len(third), DefaultLimits().Window)
	}
}

func TestPreviewJournalFilters(t *testing.T) {
	t.Parallel()

	_, desk := Preview(testRoles, testMan, testAreas)
	s := journalRoutes(t, desk)
	all := getJournal(t, s, "limit="+strconv.Itoa(journalMax))
	reviews := testMan.OfItem(tracker.KindReview)

	payloadFeature := func(e *journal.Event) any {
		var p map[string]any

		_ = json.Unmarshal(e.Payload, &p)

		return p[featureKey]
	}

	for name, c := range map[string]struct {
		query string
		keep  func(*journal.Event) bool
	}{
		"task":    {"task=DEMO-102", func(e *journal.Event) bool { return e.Task == "DEMO-102" }},
		"item":    {"item=97", func(e *journal.Event) bool { return e.Item == 97 }},
		"session": {"session=" + url.QueryEscape("item:203:coder:1"), func(e *journal.Event) bool { return e.Session == "item:203:coder:1" }},
		"agent":   {"agent=coder", func(e *journal.Event) bool { return e.Actor == "coder" }},
		"kind and prefix": {"kind=" + url.QueryEscape("job.failed,say.*"), func(e *journal.Event) bool {
			return e.Kind == "job.failed" || strings.HasPrefix(e.Kind, "say.")
		}},
		"feature": {"feature=reviews", func(e *journal.Event) bool { return payloadFeature(e) == "reviews" }},
		"of":      {"of=" + reviews, func(e *journal.Event) bool { return e.Item == 7 }},
		"chatter": {"chatter=0", func(e *journal.Event) bool { return !slices.Contains(journal.Chatter(), e.Kind) }},
	} {
		checkJournalFilter(t, s, name, c.query, c.keep, all)
	}

	if got := filterJournal(all, &journal.Query{ItemKinds: []string{"part"}}, nil); len(got) != 0 {
		t.Errorf("an item of no known kind passed `of`: %d events", len(got))
	}
}

// checkJournalFilter fails unless query selects exactly the events of all that keep accepts, some but not all.
func checkJournalFilter(t *testing.T, s *Server, name, query string, keep func(*journal.Event) bool, all []journal.Event) {
	t.Helper()

	got := getJournal(t, s, query+"&limit="+strconv.Itoa(journalMax))
	want := 0

	for i := range all {
		if keep(&all[i]) {
			want++
		}
	}

	if want == 0 || want == len(all) || len(got) != want {
		t.Errorf("%s: %d events of %d, want %d (neither none nor all)", name, len(got), len(all), want)
	}

	for i := range got {
		if !keep(&got[i]) {
			t.Errorf("%s: event %d (%s) passed the filter", name, got[i].Seq, got[i].Kind)
		}
	}
}

// memoryAnswers are the answers of the memory routes on desk, wired as cli/preview.go wires them, over root.
func memoryAnswers(t *testing.T, desk Desk, root string) []string {
	t.Helper()

	src, ok := desk.(AgentMemory)
	if !ok {
		t.Fatal("the desk serves no agent memory")
	}

	s, err := New(&Config{Manifest: testMan}, nil)
	if err != nil {
		t.Fatal(err)
	}

	s.OnMemory(src)
	s.OnTeam(root, nil)

	paths := []string{
		"steward/memory", "designer/memory", "renovator/memory", "nobody/memory",
		"steward/memory/file?path=notes.md", "designer/memory/file?path=plans%2Fspacing.md", "renovator/memory/file?path=notes.md",
	}
	out := make([]string, 0, len(paths))

	for _, path := range paths {
		w := do(t, s, http.MethodGet, "/patrol/api/agent/"+path, defaultAddr, "", nil)
		out = append(out, strconv.Itoa(w.Code)+" "+strings.TrimSpace(w.Body.String()))
	}

	return out
}

func TestPreviewMemory(t *testing.T) {
	t.Parallel()

	_, desk := Preview(testRoles, testMan, testAreas)
	bare := memoryAnswers(t, desk, t.TempDir())

	if got := memoryAnswers(t, desk, memoryFixture(t)); !slices.Equal(got, bare) {
		t.Errorf("a root with _work answers %q, one without %q", got, bare)
	}

	for i, want := range []string{
		`200 ["notes.md"]`, `200 ["notes.md","plans/crew-tiles.md","plans/spacing.md","plans/stale-token.md"]`, `200 []`, "404 ",
		"200 # Notes", "200 # Spacing", "404 ",
	} {
		if !strings.HasPrefix(bare[i], want) {
			t.Errorf("answer %d: %q, want %q", i, bare[i], want)
		}
	}
}

func TestPreviewEventRecord(t *testing.T) {
	t.Parallel()

	_, desk := Preview(testRoles, testMan, testAreas)
	s := journalRoutes(t, desk)

	for _, e := range getJournal(t, s, "limit="+strconv.Itoa(journalMax)) {
		id := strconv.FormatInt(e.Seq, 10)

		var rec RecordView

		getJSON(t, s, defaultAddr, "/patrol/api/record/event/"+id, &rec)

		if rec.Table != "event" || rec.ID != id || rec.Owner == "" || len(rec.Fields) == 0 {
			t.Fatalf("event %s: %+v", id, rec)
		}
	}

	checkPreviewRecord(t, s, "event", "4021", RecordRef{Table: "task", Column: "key", ID: "DEMO-101"}, RecordRef{Table: "delivery", Column: "cause_event", ID: "1"})
	checkPreviewRecord(t, s, "event", "3902", RecordRef{Table: "item", Column: "id", ID: "201"}, RecordRef{})

	for _, id := range []string{"1", "last"} {
		if w := do(t, s, http.MethodGet, "/patrol/api/record/event/"+id, defaultAddr, "", nil); w.Code != http.StatusNotFound {
			t.Errorf("event %s: %d, want 404", id, w.Code)
		}
	}
}

// previewIssues are the issue cards of previewIssueSet.
func previewIssues(images, docs []string) []tracker.ItemView {
	cards, _ := previewIssueSet(images, docs)

	return cards
}
