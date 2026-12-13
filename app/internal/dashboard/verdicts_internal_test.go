package dashboard

import (
	"reflect"
	"testing"

	"patrol/internal/area"
	"patrol/internal/web"
)

func TestJobVerdict(t *testing.T) {
	t.Parallel()

	got := jobVerdict(&web.Job{Name: "sessions", State: jobError, Every: "5m0s"})
	want := &web.Verdict{Kind: VerdictFine, Source: SourceRule, Text: "reruns by itself in 5m",
		Action: &web.VerdictAction{Kind: ActionRefresh, Name: "sessions", Does: "runs the job now"}}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("verdict %+v, want %+v", got, want)
	}

	for name, j := range map[string]web.Job{
		"stuck":    {Name: "x", State: jobOverdue, Every: "5m0s"},
		"no every": {Name: "x", State: jobError},
		"a loop":   {Name: "x", State: jobError, Every: "oops"},
	} {
		if v := jobVerdict(&j); v != nil {
			t.Errorf("%s: verdict %+v, want none", name, v)
		}
	}

	if v := jobVerdict(&web.Job{Name: "x", State: jobError, Every: "1h0m0s", NoRefresh: true}); v == nil || v.Action != nil {
		t.Errorf("no-refresh job verdict %+v, want one without an action", v)
	}
}

func TestMechanicVerdictBroken(t *testing.T) {
	t.Parallel()

	take := func(ended int64, result string, out area.Outcome) *web.MechanicTake {
		return &web.MechanicTake{Run: 4, Ended: ended, Result: result, Broken: true, Outcome: out}
	}

	got := mechanicVerdict(take(9, area.ResFindings, area.Outcome{Issues: []int64{7}}), nil)
	if want := (web.Verdict{Kind: VerdictBroken, Source: SourceMechanic, Issues: []int64{7}}); !reflect.DeepEqual(got, want) {
		t.Errorf("finished verdict %+v, want %+v", got, want)
	}

	for name, tk := range map[string]*web.MechanicTake{
		"open":   take(0, "", area.Outcome{}),
		"failed": take(9, "timeout", area.Outcome{}),
		"errors": take(9, area.ResClean, area.Outcome{Errors: []string{"x"}}),
	} {
		if v := mechanicVerdict(tk, nil); v.Kind != VerdictDiagnosing {
			t.Errorf("%s: verdict %+v, want diagnosing", name, v)
		}
	}
}
