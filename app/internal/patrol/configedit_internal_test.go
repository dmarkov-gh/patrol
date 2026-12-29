package patrol

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"patrol/features/db"
	"patrol/internal/config"
	"patrol/internal/journal"
	"patrol/internal/proposal"
	"patrol/internal/queue"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

const editDoc = `# the queue
issues:
  # slots
  parallel: 11 # mine
  budget: 50
  steps:
    code: {parallel: 12}
    groom:
      slot: true
      parallel: 3
    checks: {commands: 3}
`

// configEdit is a patrol started over body, and the hash of the view the page has last.
type configEdit struct {
	*configWatch

	page string
}

func newConfigEdit(t *testing.T, body string) *configEdit {
	t.Helper()

	w, _ := newConfigWatch(t)
	e := &configEdit{configWatch: w}
	w.p.SetProposals(proposal.New(w.p.db), func(*proposal.Proposal) proposal.Hooks {
		return proposal.Hooks{Effective: stubEffective}
	})
	w.edit(body, time.Now().Add(-time.Hour))
	w.startLive()
	w.p.SetLiveConfig(w.limits, w.p.manifest.Live, func(*web.ConfigView) { e.page = proposal.Sum([]byte(e.body())) })
	w.run()

	return e
}

func (e *configEdit) body() string {
	e.t.Helper()

	data, err := os.ReadFile(e.path)
	noErrT(e.t, err)

	return string(data)
}

func TestEditConfig(t *testing.T) {
	t.Parallel()

	e := newConfigEdit(t, editDoc)
	ctx, runner := t.Context(), e.p.runner

	for _, c := range []struct {
		value, old, line string
		limit            int
	}{
		{" 7", "parallel: 11", "parallel: 7", 7},
		{"", "  parallel: 7 # mine\n", "", 4},
	} {
		want := strings.Replace(e.body(), c.old, c.line, 1)
		noErrT(t, e.p.EditConfig(ctx, "issues.parallel "+e.page+c.value))

		if got := e.body(); got != want {
			t.Errorf("value %q: the file is %q, want %q", c.value, got, want)
		}

		if got := e.p.runner.Limit(tracker.KindIssue); got != c.limit || e.p.runner != runner {
			t.Errorf("value %q: limit %d, want %d on the same runner", c.value, got, c.limit)
		}

		if e.page != proposal.Sum([]byte(want)) {
			t.Errorf("value %q: the page has the old hash", c.value)
		}
	}

	events, err := journal.List(ctx, e.p.db, &journal.Query{Kinds: []string{tracker.EventConfigChanged}})
	noErrT(t, err)

	if len(events) != 2 {
		t.Errorf("%d config.changed, want one per edit", len(events))
	}

	for _, key := range []string{"issues.steps.land.parallel", "issues.steps.checks.commands"} {
		noErrT(t, e.p.EditConfig(ctx, key+" "+e.page+" 0"))
	}

	if got := e.body(); !strings.Contains(got, "commands: 0}") || !strings.Contains(got, "land:\n      parallel: 0\n") {
		t.Errorf("the zeros are not written: %q", got)
	}

	if l := e.p.levels(); l.StepLimit(queue.StepLand) != 0 || l.CommandLimit() != 0 {
		t.Errorf("land %d, commands %d, want both 0", l.StepLimit(queue.StepLand), l.CommandLimit())
	}

	checkWaitingEdits(t, e)
}

// checkWaitingEdits: a key that acts after a reload is written alone and named as waiting, a duration's 0 as 0s.
func checkWaitingEdits(t *testing.T, e *configEdit) {
	t.Helper()

	ctx := t.Context()
	want := strings.Replace(e.body(), "budget: 50", "budget: 60", 1)
	noErrT(t, e.p.EditConfig(ctx, "issues.budget "+e.page+" 60"))

	if got := e.body(); got != want {
		t.Errorf("the file is %q, want %q", got, want)
	}

	e.wantPending("issues.budget")

	for _, zero := range []string{"0", "0s"} {
		noErrT(t, e.p.EditConfig(ctx, "db.keep "+e.page+" 5m"))
		noErrT(t, e.p.EditConfig(ctx, "db.keep "+e.page+" "+zero))

		if got := e.body(); got != want+"db:\n  keep: 0s\n" {
			t.Errorf("%s of db.keep: the file is %q", zero, got)
		}
	}

	y, err := config.Bytes([]byte(e.body()))
	noErrT(t, err)

	sec, ok := e.p.manifest.Section("db").(*db.Section)
	if !ok {
		t.Fatal("no db section")
	}

	noErrT(t, config.ParseSection(y, "db", sec))

	if sec.Keep != 0 {
		t.Errorf("db.keep loads as %s", sec.Keep)
	}
}

func TestEditConfigRefuses(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		body, key, value string
		want             error
		text             string
	}{
		"text key":        {editDoc, "app.paths.repos", "../x", errNoForm, ""},
		"security key":    {editDoc, "security.gate.timeout", "1m", errNoForm, ""},
		"remote key":      {editDoc, "remote.confirm_minutes", "9", errNoForm, ""},
		"no value of it":  {editDoc, "issues.parallel", "0", config.ErrValue, ""},
		"anchor":          {"issues: &i\n  parallel: 11\n", "issues.parallel", "3", config.ErrEdit, "`parallel: 3`"},
		"flow style":      {"issues: {parallel: 11, budget: 5}\n", "issues.parallel", "", config.ErrEdit, "`parallel`"},
		"multi-line":      {"issues:\n  parallel:\n    11\n  budget: 5\n", "issues.parallel", "", config.ErrEdit, "`parallel`"},
		"not the default": {editDoc, "issues.steps.groom.parallel", "", proposal.ErrNotDefault, ""},
		"another setting": {"issues:\n  steps:\n    groom: {parallel: 3}\n", "issues.steps.groom.parallel", "",
			proposal.ErrOtherSetting, "issues.steps.groom.slot"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			e := newConfigEdit(t, c.body)

			err := e.p.EditConfig(t.Context(), strings.TrimSpace(c.key+" "+e.page+" "+c.value))
			if !errors.Is(err, c.want) || !isRefusal(err) || !strings.Contains(err.Error(), c.text) {
				t.Errorf("error %v, want a refusal %v naming %q", err, c.want, c.text)
			}

			if e.body() != c.body {
				t.Errorf("the file changed: %q", e.body())
			}
		})
	}
}

func TestEditConfigOfMovedFile(t *testing.T) {
	t.Parallel()

	e := newConfigEdit(t, editDoc)
	seen, moved := e.page, strings.Replace(editDoc, "11", "5", 1)
	e.edit(moved, time.Now())

	if err := e.p.EditConfig(t.Context(), "issues.parallel "+seen+" 7"); !errors.Is(err, errConfigMoved) {
		t.Errorf("error %v, want %v", err, errConfigMoved)
	}

	if e.body() != moved || e.page != proposal.Sum([]byte(moved)) || e.p.runner.Limit(tracker.KindIssue) != 5 {
		t.Errorf("file %q, limit %d; want the user's own edit on the page and in effect", e.body(), e.p.runner.Limit(tracker.KindIssue))
	}

	e.msg = "bad"
	e.edit(editDoc, time.Now().Add(time.Minute))

	if err := e.p.EditConfig(t.Context(), "issues.parallel "+e.page+" 7"); !errors.Is(err, errConfigBroken) {
		t.Errorf("error %v, want %v", err, errConfigBroken)
	}
}
