package issueflow

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/contract"
	"patrol/internal/deputy"
	"patrol/internal/flow"
	"patrol/internal/tracker"
)

func TestDeputyLandCaseCutsBigDiff(t *testing.T) {
	t.Parallel()

	const (
		right = "app/internal/cli/sys.go"
		rows  = judgeDiffMax / 10
		row   = "// a long line\n"
	)

	skipped := tracker.Output{Findings: []contract.Finding{{Severity: contract.SeverityShould, Text: "no test"}}}

	r, _, _ := newRunner(t)
	id := takeLane(t, r)
	put(t, filepath.Join(r.Worktree(id), right), "package cli\n")
	passRounds(t, r, id, &phoneRounds{review: skipped}, judgedFile, strings.Repeat(row, rows))
	ask := askLand(t, r, id, judgedFile)

	read := func() (map[string]string, error) {
		in, a, err := r.deputyInput(hostCtx(t, r), ask)
		noErr(t, err)

		c := &deputy.Case{}
		facts := &deputy.Facts{Ask: flow.AskFinal, Passed: true, Changed: in.Changed, Tap: []flow.Reason{{Kind: flow.ReasonAccepted}}}
		err = (&deputyPass{Runner: r, around: quietly(t)}).read(hostCtx(t, r), c, in, a, facts)

		if c.Passed || !c.Skipped {
			t.Errorf("an accepted land: passed %t, skipped %t, want its review told as skipped", c.Passed, c.Skipped)
		}

		blocks := map[string]string{}
		for _, d := range c.Data {
			blocks[d.Name] = d.Text
		}

		return blocks, err
	}

	blocks, err := read()
	noErr(t, err)

	if diff := blocks["diff"]; !strings.Contains(diff, "+package cli") || strings.Contains(diff, judgedFile) {
		t.Errorf("the cut diff of %d bytes holds more or less than %s", len(diff), right)
	}

	if got, want := blocks["other files"], judgedFile+" +20480 -0"; got != want {
		t.Errorf("other files %q, want %q", got, want)
	}

	if !strings.Contains(blocks["skipped findings"], "no test") {
		t.Errorf("skipped findings %q, want the review's", blocks["skipped findings"])
	}

	put(t, filepath.Join(r.Worktree(id), right), "package cli\n"+strings.Repeat(row, rows))

	if _, err = read(); !errors.Is(err, errUnshown) {
		t.Errorf("a right's diff over the limit: %v, want %v", err, errUnshown)
	}
}

// wantAnswer checks the last ask holds the deputy's answer on by's verdict, or none for an empty key.
func wantAnswer(t *testing.T, r *Runner, id int64, key, by, text string) {
	t.Helper()

	asks := asksOf(t, r, id)
	if a := asks[len(asks)-1]; a.AnswerKey != key || key != "" && (a.By != tracker.AuthorDeputy || !slices.Equal(a.Basis, []string{by}) ||
		a.AnswerText != text) {
		t.Errorf("ask %+v, want %q of the deputy", a, key)
	}
}
