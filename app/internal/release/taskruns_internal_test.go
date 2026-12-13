package release

import (
	"context"
	"errors"
	"testing"

	"patrol/internal/card"
	"patrol/internal/web"
)

type gitCalls struct{ has, commit, fetch, contains int }

func (g *gitCalls) src(local bool, tags ...string) repoTags {
	return repoTags{
		has: func(context.Context, string, string) bool {
			g.has++

			return local
		},
		commit: func(context.Context, string, string) bool {
			g.commit++

			return true
		},
		fetch: func(context.Context, string) error {
			g.fetch++

			return nil
		},
		contains: func(context.Context, string, string) ([]string, error) {
			g.contains++

			return tags, nil
		},
	}
}

func runCard() []card.Card {
	return []card.Card{{
		Key:  "A-1",
		Rows: []card.Row{{Repo: "g/ui"}},
		Done: []card.Row{{Repo: "g/pictures", State: card.Merged, MergeSHA: "old"}, {Repo: "g/pictures", State: card.Merged, MergeSHA: "abc"}},
	}}
}

func TestTaskRuns(t *testing.T) {
	t.Parallel()

	p := testReleaser(t)
	ctx := t.Context()
	g := &gitCalls{}
	src := g.src(true, "v1.2.3")
	cards := runCard()
	mine := Runs{Version: "v1.2.3", Tag: "v1.2.3"}
	other := Runs{Version: "v1.2.9", Tag: "v1.2.9"}

	// The cases share one db: the mark of the second makes the third off.
	cases := []struct {
		name        string
		stage, prod []Runs
		stageOff    bool
		prodOff     bool
	}{
		{"never ran", nil, []Runs{other}, false, false},
		{"running", []Runs{mine}, []Runs{mine}, false, false},
		{"replaced on stage", []Runs{other}, []Runs{mine}, true, false},
	}

	for _, tt := range cases {
		out := map[string]map[string][]Runs{"pictures": {"stage": tt.stage, "prod": tt.prod}, "ui": nil}

		got, errs := p.taskRuns(ctx, cards, out, nil, nil, src)
		if len(errs) > 0 || len(got["A-1"]) != 1 || got["A-1"][0].Service != "pictures" {
			t.Fatalf("%s: rows %+v, errors %v", tt.name, got, errs)
		}

		if row := got["A-1"][0]; row.StageOff != tt.stageOff || row.ProdOff != tt.prodOff {
			t.Errorf("%s: %+v", tt.name, row)
		}
	}

	if tag, _ := p.host.Mark(ctx, "runs:A-1:stage:pictures:abc"); tag != "v1.2.3" {
		t.Errorf("mark %q", tag)
	}

	if g.fetch != 0 {
		t.Errorf("fetches = %d, every tag was local", g.fetch)
	}
}

func TestTaskRunsFailedEnv(t *testing.T) {
	t.Parallel()

	p := testReleaser(t)
	g := &gitCalls{}
	prev := map[string][]web.RunsRow{"A-1": {{Service: "pictures", Stage: "old text", StageOff: true}}}
	out := map[string]map[string][]Runs{"pictures": {"stage": {{Version: "v1.2.3", Tag: "v1.2.3"}}}}

	got, errs := p.taskRuns(t.Context(), runCard(), out, map[string]bool{"stage": true}, prev, g.src(true, "v1.2.3"))
	if len(errs) > 0 || len(got["A-1"]) != 1 || !got["A-1"][0].StageOff || got["A-1"][0].Stage != "old text" {
		t.Errorf("rows %+v, errors %v", got, errs)
	}
}

func TestTaskRunsAllEnvsFailed(t *testing.T) {
	t.Parallel()

	p := testReleaser(t)
	g := &gitCalls{}
	prev := map[string][]web.RunsRow{"A-1": {{Service: "pictures", Stage: "old text", StageOff: true}}}
	failed := map[string]bool{"stage": true, "prod": true}

	got, errs := p.taskRuns(t.Context(), runCard(), map[string]map[string][]Runs{}, failed, prev, g.src(true))
	if len(errs) > 0 || len(got["A-1"]) != 1 || got["A-1"][0] != prev["A-1"][0] {
		t.Errorf("rows %+v, errors %v", got, errs)
	}

	got, _ = p.taskRuns(t.Context(), runCard(), map[string]map[string][]Runs{}, nil, prev, g.src(true))
	if len(got["A-1"]) != 0 {
		t.Errorf("rows %+v without a failure", got)
	}
}

func TestTagCacheNonTagImage(t *testing.T) {
	t.Parallel()

	g := &gitCalls{}
	c := &tagCache{src: g.src(false, "v1"), verdict: map[[3]string]bool{}, fetched: map[string]error{}, tags: map[[2]string][]string{}}

	for range 2 {
		if v, err := c.contains(t.Context(), "r", "abc", "dev-image"); v || err != nil {
			t.Fatal(v, err)
		}
	}

	c.fetched = map[string]error{}
	c.tags = map[[2]string][]string{}

	if _, err := c.contains(t.Context(), "r", "abc", "dev-image"); err != nil || g.fetch != 1 {
		t.Errorf("fetches = %d after a cached verdict, err %v", g.fetch, err)
	}
}

func TestTagCacheFetchCreatesTag(t *testing.T) {
	t.Parallel()

	fetched := false
	src := repoTags{
		has:    func(_ context.Context, _, tag string) bool { return tag == "v1" },
		commit: func(context.Context, string, string) bool { return true },
		fetch: func(context.Context, string) error {
			fetched = true

			return nil
		},
		contains: func(context.Context, string, string) ([]string, error) {
			if fetched {
				return []string{"v1", "v2"}, nil
			}

			return []string{"v1"}, nil
		},
	}
	c := &tagCache{src: src, verdict: map[[3]string]bool{}, fetched: map[string]error{}, tags: map[[2]string][]string{}}

	if v, err := c.contains(t.Context(), "r", "abc", "v1"); !v || err != nil {
		t.Fatal(v, err)
	}

	if v, err := c.contains(t.Context(), "r", "abc", "v2"); !v || err != nil {
		t.Errorf("verdict %v, err %v; the list predates the fetch", v, err)
	}
}

func TestTaskRunsLaterTag(t *testing.T) {
	t.Parallel()

	p := testReleaser(t)
	ctx := t.Context()
	g := &gitCalls{}
	cards := runCard()
	run := func(tag string) web.RunsRow {
		out := map[string]map[string][]Runs{"pictures": {"stage": {{Version: tag, Tag: tag}}}}

		got, errs := p.taskRuns(ctx, cards, out, nil, nil, g.src(false, "v1.2.3", "v1.2.4"))
		if len(errs) > 0 || len(got["A-1"]) != 1 {
			t.Fatalf("rows %+v, errors %v", got, errs)
		}

		return got["A-1"][0]
	}

	if run("v1.2.3").StageOff {
		t.Error("ours is off")
	}

	if run("v1.2.4").StageOff {
		t.Error("a later tag containing ours is off")
	}

	if tag, _ := p.host.Mark(ctx, "runs:A-1:stage:pictures:abc"); tag != "v1.2.4" {
		t.Errorf("mark %q", tag)
	}

	if !run("v1.3.0").StageOff {
		t.Error("a tag without ours is not off")
	}

	if g.fetch == 0 {
		t.Error("an unknown tag did not fetch")
	}
}

func TestTaskRunsSteadyState(t *testing.T) {
	t.Parallel()

	p := testReleaser(t)
	g := &gitCalls{}
	out := map[string]map[string][]Runs{"pictures": {"stage": {{Version: "v1.2.3", Tag: "v1.2.3"}}}}

	for range 3 {
		if _, errs := p.taskRuns(t.Context(), runCard(), out, nil, nil, g.src(true, "v1.2.3")); len(errs) > 0 {
			t.Fatal(errs)
		}
	}

	if *g != (gitCalls{has: 1, commit: 1, contains: 1}) {
		t.Errorf("git calls %+v, want one check on the first pass only and no fetch", *g)
	}
}

func TestTagCacheFetchesMissingCommit(t *testing.T) {
	t.Parallel()

	var fetches int

	fetched := false
	src := repoTags{
		has:    func(context.Context, string, string) bool { return true },
		commit: func(context.Context, string, string) bool { return fetched },
		fetch: func(context.Context, string) error {
			fetches++
			fetched = true

			return nil
		},
		contains: func(context.Context, string, string) ([]string, error) {
			if !fetched {
				return nil, errNoCommit
			}

			return []string{"v1"}, nil
		},
	}
	c := &tagCache{src: src, verdict: map[[3]string]bool{}, fetched: map[string]error{}, tags: map[[2]string][]string{}}

	if v, err := c.contains(t.Context(), "r", "abc", "v1"); !v || err != nil || fetches != 1 {
		t.Errorf("verdict %v, err %v, fetches %d", v, err, fetches)
	}
}

func TestTagCacheCommitMissingAfterFetch(t *testing.T) {
	t.Parallel()

	var fetches int

	src := repoTags{
		has:    func(context.Context, string, string) bool { return true },
		commit: func(context.Context, string, string) bool { return false },
		fetch: func(context.Context, string) error {
			fetches++

			return nil
		},
		contains: func(context.Context, string, string) ([]string, error) { return nil, errNoCommit },
	}
	c := &tagCache{src: src, verdict: map[[3]string]bool{}, fetched: map[string]error{}, tags: map[[2]string][]string{}}

	for _, tag := range []string{"v1", "v2"} {
		if _, err := c.contains(t.Context(), "r", "abc", tag); !errors.Is(err, errNoCommit) {
			t.Errorf("%s: err %v, want the contains error", tag, err)
		}
	}

	if fetches != 1 {
		t.Errorf("fetches = %d, want one per pass", fetches)
	}
}

var (
	errOffline  = errors.New("offline")
	errNoCommit = errors.New("no such commit")
)

func TestTaskRunsRepoError(t *testing.T) {
	t.Parallel()

	p := testReleaser(t)
	src := repoTags{has: func(context.Context, string, string) bool { return false },
		fetch: func(context.Context, string) error { return errOffline }}
	cards := []card.Card{
		{Key: "A-1", Done: []card.Row{{Repo: "g/pictures", State: card.Merged, MergeSHA: "abc"}}},
		{Key: "A-2", Rows: []card.Row{{Repo: "g/ui"}}},
	}
	out := map[string]map[string][]Runs{"pictures": {"stage": {{Version: "v1", Tag: "v1"}}}, "ui": {"prod": {{Version: "v2"}}}}

	got, errs := p.taskRuns(t.Context(), cards, out, nil, nil, src)
	if len(errs) == 0 || len(got["A-1"]) != 1 || len(got["A-2"]) != 1 {
		t.Errorf("rows %+v, errors %v", got, errs)
	}
}
