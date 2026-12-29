package tracker

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/store"
)

const classDay = 24 * time.Hour

// classClock is a store whose clock the test moves.
func classClock(t *testing.T) (s *Store, now *time.Time) {
	t.Helper()

	at := time.Unix(1_800_000_000, 0)
	s = newStore(t)
	s.SetClock(func() time.Time { return at })

	return s, &at
}

// stepEnded adds an ended step with the output to the item.
func stepEnded(t *testing.T, s *Store, item int64, step, result string, at time.Time, output map[string]any) {
	t.Helper()

	b, err := json.Marshal(output)
	noErr(t, err)

	_, err = s.db.ExecContext(t.Context(), `INSERT INTO item_step (item, attempt, step, round, role, started, ended, result, output)
		VALUES (?1, 1, ?2, 1 + (SELECT count(*) FROM item_step WHERE item = ?1), 'reviewer', ?3, ?3, ?4, ?5)`,
		item, step, at.Unix(), result, string(b))
	noErr(t, err)
}

func says(findings ...contract.Finding) map[string]any { return map[string]any{"findings": findings} }

func cites(rule string) contract.Finding {
	return contract.Finding{Check: contract.CheckDesignMD, Severity: contract.SeverityShould, Text: rule + " · #/tasks · a small target"}
}

// reviewed files n issues, each with one review step that finds f.
//
//nolint:gocritic // a finding of a test
func reviewed(t *testing.T, s *Store, n int, f contract.Finding) []int64 {
	t.Helper()

	ids := make([]int64, 0, n)

	for range n {
		id := file(t, s, "x")
		stepEnded(t, s, id, StepReview, ResFindings, s.now(), says(f))
		ids = append(ids, id)
	}

	return ids
}

func collect(t *testing.T, s *Store) {
	t.Helper()

	noErr(t, s.CollectFindings(t.Context(), strings.Fields))
	noErr(t, s.SettleClasses(t.Context()))
}

func classOf(t *testing.T, s *Store, key string) FindingClass {
	t.Helper()

	rows, err := s.FindingClasses(t.Context())
	noErr(t, err)

	k := slices.IndexFunc(rows, func(c FindingClass) bool { return c.Key == key })
	if k < 0 {
		return FindingClass{}
	}

	return rows[k]
}

// dueClasses is the next batch, whose due classes must be keys.
func dueClasses(t *testing.T, s *Store, keys ...string) *ClassBatch {
	t.Helper()

	b, err := s.DueClasses(t.Context())
	noErr(t, err)

	got := make([]string, 0, len(b.Due))
	for k := range b.Due {
		got = append(got, b.Due[k].Key)
	}

	if !slices.Equal(got, keys) {
		t.Fatalf("due %q, want %q", got, keys)
	}

	return &b
}

func sendClasses(t *testing.T, s *Store, b *ClassBatch) int64 {
	t.Helper()

	var id int64

	noErr(t, s.SendClasses(t.Context(), b, func(q store.Querier) (int64, error) {
		var err error

		id, err = bus.Insert(t.Context(), q, &bus.Row{At: s.now().Unix(), Channel: bus.ChannelRun, Recipient: classAgent,
			Sender: bus.SubscriberPatrol, Blocks: bus.TextBlocks("classes"), Expects: bus.ExpectsAnswer})

		return id, err
	}))

	return id
}

func refsOf(b *ClassBatch) []int64 {
	refs := make([]int64, 0, len(b.Hits))
	for k := range b.Hits {
		refs = append(refs, b.Hits[k].ID)
	}

	return refs
}

func readMessage(t *testing.T, s *Store, id int64) {
	t.Helper()

	_, err := s.db.ExecContext(t.Context(), `UPDATE delivery SET transport = 'read', read_at = 2 WHERE id = ?`, id)
	noErr(t, err)
}

func landClass(t *testing.T, s *Store, id int64) {
	t.Helper()

	_, err := s.db.ExecContext(t.Context(), `UPDATE item SET state = 'landed', closed = ? WHERE id = ?`, s.now().Unix(), id)
	noErr(t, err)
}

func TestCollectFindings(t *testing.T) {
	t.Parallel()

	s, now := classClock(t)
	ctx := t.Context()

	_, err := s.db.ExecContext(ctx, `INSERT INTO finding_class (key, kind, count_only) VALUES ('states', 'check', 1)`)
	noErr(t, err)

	a, b, old := file(t, s, "a"), file(t, s, "b"), file(t, s, "old")
	correct := contract.Finding{Check: "correctness", Severity: contract.SeverityBlocker, Text: "an error is dropped"}

	stepEnded(t, s, a, StepReview, ResFindings, *now, says(correct, contract.Finding{Check: "states", Severity: contract.SeverityShould, Text: "no empty state"}))
	stepEnded(t, s, a, StepReview, ResFindings, *now, says(correct))
	stepEnded(t, s, a, StepDesign, ResFindings, *now, map[string]any{"rules": []string{"a badge sits right"},
		"findings": []contract.Finding{{Check: contract.CheckDesignMD, Text: "phone-targets · #/a · small; one-row · #/b · two rows"}}})
	stepEnded(t, s, b, StepMockup, ResFindings, *now, says(contract.Finding{Check: checkUX, Severity: contract.SeverityNit, Text: "phone-targets · #/a · small"},
		contract.Finding{Check: checkUX, Severity: contract.SeverityNit, Text: "cites nothing"}))
	stepEnded(t, s, b, StepChecks, ResFailed, *now, map[string]any{"log": "TestA TestFlaky", "flaky": []string{"TestFlaky"},
		"runs": []map[string]any{{"red": []string{"src/a.test.tsx", "TestA"}}}})
	stepEnded(t, s, b, StepChecks, ResFailed, *now, map[string]any{"log": "TestMainRed", "main_red": "abc"})
	stepEnded(t, s, b, StepChecks, ResFailed, *now, map[string]any{"log": "TestBatch", "batch": BatchRun{Tip: "abc"}})
	stepEnded(t, s, b, StepChecks, ResFindings, *now, map[string]any{"log": "TestPassedLater"})
	stepEnded(t, s, old, StepReview, ResFindings, now.Add(-15*classDay), says(cites("phone-targets")))

	collect(t, s)
	collect(t, s)

	rows, err := s.FindingClasses(ctx)
	noErr(t, err)

	got := make([]string, 0, len(rows))
	for k := range rows {
		got = append(got, fmt.Sprintf("%s %s %v", rows[k].Kind, rows[k].Key, rows[k].Items))
	}

	slices.Sort(got)

	want := []string{fmt.Sprintf("check states [%d]", a), fmt.Sprintf("rule one-row [%d]", a), fmt.Sprintf("rule phone-targets [%d %d]", a, b),
		fmt.Sprintf("test TestA [%d]", b), fmt.Sprintf("test src/a.test.tsx [%d]", b)}
	if !slices.Equal(got, want) {
		t.Errorf("classes %q, want %q", got, want)
	}

	hits, err := findingHits(ctx, s.db, `class = 0 ORDER BY id`)
	noErr(t, err)

	loose := make([]string, 0, len(hits))
	for k := range hits {
		loose = append(loose, hits[k].Source+" "+hits[k].Check+": "+hits[k].Text)
	}

	if wantLoose := []string{"review correctness: an error is dropped", "design rules: a badge sits right", "mockup ux: cites nothing"}; !slices.Equal(
		loose, wantLoose) {
		t.Errorf("ungrouped %q, want %q", loose, wantLoose)
	}

	*now = now.Add(29 * classDay)

	collect(t, s)

	if c := classOf(t, s, "phone-targets"); c.ID != 0 {
		t.Errorf("a class past its keep stays: %+v", c)
	}

	if c := classOf(t, s, "states"); c.ID == 0 || c.Issues != 0 {
		t.Errorf("the count-only class %+v, want it kept at 0", c)
	}
}

func TestClassesSentOnce(t *testing.T) {
	t.Parallel()

	s, now := classClock(t)
	ctx := t.Context()

	_, err := s.db.ExecContext(ctx, `INSERT INTO finding_class (key, kind, count_only) VALUES ('layout', 'check', 1)`)
	noErr(t, err)

	ids := reviewed(t, s, 3, cites("phone-targets"))
	reviewed(t, s, 2, cites("one-row"))
	reviewed(t, s, 4, contract.Finding{Check: "layout", Severity: contract.SeverityShould, Text: "in the wrong package"})
	reviewed(t, s, 3, contract.Finding{Check: "naming", Severity: contract.SeverityNit, Text: "a nit"})
	dropped := reviewed(t, s, 3, contract.Finding{Check: "correctness", Severity: contract.SeverityBlocker, Text: "an error is dropped"})
	reviewed(t, s, 2, contract.Finding{Check: "tests", Severity: contract.SeverityShould, Text: "no test"})
	collect(t, s)

	b := dueClasses(t, s, "phone-targets")
	if !slices.Equal(b.Due[0].Items, ids) || len(b.Due[0].Hits) != 3 || !strings.HasPrefix(b.Due[0].Hits[0].Text, "phone-targets · ") {
		t.Errorf("due %+v, want the issues and the texts", b.Due[0])
	}

	if len(b.Hits) != 3 || b.Hits[0].Check != "correctness" || b.Left != 0 {
		t.Fatalf("ungrouped %+v, want the three of correctness", b.Hits)
	}

	message := sendClasses(t, s, b)

	dueClasses(t, s)

	if serr := s.SendClasses(ctx, b, func(store.Querier) (int64, error) { return 99, nil }); !errors.Is(serr, ErrState) {
		t.Errorf("a second send of the batch: %v, want ErrState", serr)
	}

	filed, err := s.AnswerClass(ctx, []int64{message}, &ClassAnswer{Key: "phone-targets", Title: "Lint it", Body: "A lint rule."})
	noErr(t, err)

	named, err := s.AnswerClass(ctx, []int64{message}, &ClassAnswer{Key: "error-dropped", Refs: refsOf(b), Title: "Lint it", Body: "A rule."})
	noErr(t, err)

	if c := classOf(t, s, "error-dropped"); c.Filed != named || c.State != ClassStateFiled || !slices.Equal(c.Items, dropped) {
		t.Errorf("named class %+v", c)
	}

	readMessage(t, s, message)

	*now = now.Add(7 * classDay)

	reviewed(t, s, 3, cites("phone-targets"))
	collect(t, s)
	dueClasses(t, s)

	if c := classOf(t, s, "phone-targets"); c.State != ClassStateFiled || c.Filed != filed || c.Issues != 6 {
		t.Errorf("a class with an open issue %+v, want it counted only", c)
	}

	if c := classOf(t, s, "layout"); c.State != ClassStateCounted || c.Issues != 4 {
		t.Errorf("count-only class %+v", c)
	}
}

func TestAnswerClassFilesOnce(t *testing.T) {
	t.Parallel()

	s, _ := classClock(t)
	ctx := t.Context()

	ids := reviewed(t, s, 3, cites("phone-targets"))
	reviewed(t, s, 2, cites("one-row"))
	reviewed(t, s, 3, contract.Finding{Check: "correctness", Severity: contract.SeverityBlocker, Text: "an error is dropped"})
	collect(t, s)

	b := dueClasses(t, s, "phone-targets")
	refs, message := refsOf(b), sendClasses(t, s, b)

	for name, bad := range map[string]ClassAnswer{
		"nothing decided":     {Key: "phone-targets"},
		"no body":             {Key: "phone-targets", Title: "Add a lint"},
		"refs of a rule":      {Key: "phone-targets", Refs: refs, Why: "x"},
		"two issues":          {Key: "error-dropped", Refs: refs[:2], Why: "x"},
		"an unknown ref":      {Key: "error-dropped", Refs: []int64{9999}, Why: "x"},
		"a key that is prose": {Key: "Error dropped", Refs: refs, Why: "x"},
		"never sent":          {Key: "one-row", Why: "x"},
	} {
		if _, aerr := s.AnswerClass(ctx, []int64{message}, &bad); !errors.Is(aerr, ErrInvalid) {
			t.Errorf("%s: %v, want ErrInvalid", name, aerr)
		}
	}

	lint := ClassAnswer{Key: "phone-targets", Title: "Lint the phone targets", Body: "A lint rule."}
	if _, aerr := s.AnswerClass(ctx, []int64{message + 1}, &lint); !errors.Is(aerr, ErrInvalid) {
		t.Errorf("an answer to another message: %v, want ErrInvalid", aerr)
	}

	filed, err := s.AnswerClass(ctx, []int64{message}, &lint)
	noErr(t, err)

	if _, aerr := s.AnswerClass(ctx, []int64{message}, &lint); !errors.Is(aerr, ErrInvalid) {
		t.Errorf("a second issue of the class: %v, want ErrInvalid", aerr)
	}

	i, err := s.Get(ctx, filed)
	noErr(t, err)

	if i.Origin != OriginArea+classAgent || len(i.Approvals) != 0 || !strings.Contains(i.Body, fmt.Sprintf("#%d", ids[0])) {
		t.Errorf("filed %+v", i)
	}
}

// A message without an answer goes again at once, at most ClassSends times; then the class is dismissed and named once.
func TestClassSendsLostAgain(t *testing.T) {
	t.Parallel()

	s, _ := classClock(t)
	ctx := t.Context()

	reviewed(t, s, 3, cites("phone-targets"))
	collect(t, s)

	for range ClassSends {
		readMessage(t, s, sendClasses(t, s, dueClasses(t, s, "phone-targets")))
	}

	dueClasses(t, s)

	for _, want := range []int{1, 0} {
		if lost, err := s.GiveUpClasses(ctx); err != nil || len(lost) != want {
			t.Errorf("gave up %v, %v, want %d", lost, err, want)
		}
	}

	if c := classOf(t, s, "phone-targets"); c.State != ClassStateDismissed || c.Why == "" {
		t.Errorf("class %+v, want it dismissed with a why", c)
	}
}

func TestClassRecount(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name  string
		after int
		want  ClassState
	}{
		{"as many issues", 3, ClassStateReturned},
		{"fewer issues", 2, ClassStateResolved},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			s, now := classClock(t)
			ctx := t.Context()

			reviewed(t, s, 3, cites("phone-targets"))
			collect(t, s)

			message := sendClasses(t, s, dueClasses(t, s, "phone-targets"))
			filed, err := s.AnswerClass(ctx, []int64{message}, &ClassAnswer{Key: "phone-targets", Title: "Lint it", Body: "A rule."})
			noErr(t, err)
			readMessage(t, s, message)

			*now = now.Add(2 * classDay)

			landClass(t, s, filed)

			*now = now.Add(classDay)

			reviewed(t, s, c.after, cites("phone-targets"))
			collect(t, s)

			if got := classOf(t, s, "phone-targets"); got.State != ClassStateFiled || got.Landed == 0 {
				t.Fatalf("a landed class %+v, want it to wait for its recount", got)
			}

			*now = now.Add(14 * classDay)

			collect(t, s)

			got := classOf(t, s, "phone-targets")
			if got.State != c.want || got.Before != 3 {
				t.Fatalf("recounted %+v, want %s", got, c.want)
			}

			if c.want == ClassStateResolved {
				dueClasses(t, s)

				return
			}

			b := dueClasses(t, s, "phone-targets")
			if b.Due[0].Was != filed || b.Due[0].Filed != 0 {
				t.Errorf("due %+v, want #%d as the rule that did not help", b.Due[0], filed)
			}

			again, err := s.AnswerClass(ctx, []int64{sendClasses(t, s, b)}, &ClassAnswer{Key: "phone-targets", Title: "Make a part", Body: "Kit."})
			noErr(t, err)

			i, err := s.Get(ctx, again)
			noErr(t, err)

			if !strings.Contains(i.Body, fmt.Sprintf("#%d", filed)) {
				t.Errorf("body %q names no earlier issue", i.Body)
			}
		})
	}
}

// A named class is counted again only once supervisor saw the ungrouped findings from before its recount.
func TestNamedClassWaitsForItsFindings(t *testing.T) {
	t.Parallel()

	s, now := classClock(t)
	ctx := t.Context()
	finding := contract.Finding{Check: "correctness", Severity: contract.SeverityBlocker, Text: "an error is dropped"}

	reviewed(t, s, 3, finding)
	collect(t, s)

	b := dueClasses(t, s)
	message := sendClasses(t, s, b)
	filed, err := s.AnswerClass(ctx, []int64{message}, &ClassAnswer{Key: "error-dropped", Refs: refsOf(b), Title: "Lint it", Body: "A rule."})
	noErr(t, err)
	readMessage(t, s, message)
	landClass(t, s, filed)

	*now = now.Add(13 * classDay)

	reviewed(t, s, 3, finding)
	collect(t, s)

	*now = now.Add(2 * classDay)

	collect(t, s)

	if c := classOf(t, s, "error-dropped"); c.State != ClassStateFiled {
		t.Fatalf("class %+v was counted before its findings were read", c)
	}

	b = dueClasses(t, s)
	if len(b.Hits) != 3 || len(b.Named) != 1 {
		t.Fatalf("batch %+v, want the three findings and the named class", b)
	}

	message = sendClasses(t, s, b)
	_, err = s.AnswerClass(ctx, []int64{message}, &ClassAnswer{Key: "error-dropped", Refs: refsOf(b)})
	noErr(t, err)
	readMessage(t, s, message)
	collect(t, s)

	if c := classOf(t, s, "error-dropped"); c.State != ClassStateReturned || c.Was != filed {
		t.Errorf("class %+v, want it returned", c)
	}

	*now = now.Add(14 * classDay)

	collect(t, s)

	message = sendClasses(t, s, dueClasses(t, s, "error-dropped"))
	if c := classOf(t, s, "error-dropped"); c.Issues != 0 || c.Before != 3 {
		t.Errorf("class %+v sent again, want its count before kept", c)
	}

	again, err := s.AnswerClass(ctx, []int64{message}, &ClassAnswer{Key: "error-dropped", Title: "Test it", Body: "A test."})
	noErr(t, err)
	readMessage(t, s, message)
	landClass(t, s, again)

	*now = now.Add(15 * classDay)

	collect(t, s)

	if c := classOf(t, s, "error-dropped"); c.State != ClassStateResolved {
		t.Errorf("class %+v without findings, want it resolved", c)
	}
}

func TestClassFollowsItsIssue(t *testing.T) {
	t.Parallel()

	s, _ := classClock(t)
	ctx := t.Context()

	reviewed(t, s, 3, cites("phone-targets"))
	reviewed(t, s, 3, cites("one-row"))
	collect(t, s)

	message := sendClasses(t, s, dueClasses(t, s, "one-row", "phone-targets"))
	filed := map[string]int64{}

	for _, key := range []string{"one-row", "phone-targets"} {
		id, err := s.AnswerClass(ctx, []int64{message}, &ClassAnswer{Key: key, Title: "Lint " + key, Body: "A rule."})
		noErr(t, err)

		filed[key] = id
	}

	into := file(t, s, "the other")
	noErr(t, s.Merge(ctx, filed["one-row"], into, RolePatrol))
	noErr(t, s.SetState(ctx, filed["phone-targets"], RolePatrol, StateWontfix, Waiting{}))
	collect(t, s)

	if c := classOf(t, s, "one-row"); c.State != ClassStateFiled || c.Filed != into {
		t.Errorf("class of a merged issue %+v, want #%d", c, into)
	}

	if c := classOf(t, s, "phone-targets"); c.State != ClassStateDismissed || c.Why == "" {
		t.Errorf("class of an issue closed without a land %+v", c)
	}
}
