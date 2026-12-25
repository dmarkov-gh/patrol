package release

import (
	"cmp"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"patrol/internal/card"
	"patrol/internal/forge"
	"patrol/internal/gitlab"
	"patrol/internal/kube"
	"patrol/internal/kube/kubetest"
	"patrol/internal/mrwatch"
	"patrol/internal/paths"
	"patrol/internal/rollouts"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/tasktracker"
)

type fakeGitLab func(path string) (int, string)

func (f fakeGitLab) RoundTrip(r *http.Request) (*http.Response, error) {
	code, body := f(r.URL.Path)

	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
}

func TestMRFlows(t *testing.T) {
	t.Parallel()

	rt := fakeGitLab(mrFlowsGitLab)

	p := &Releaser{
		gitlab: gitlab.NewWithHTTP(&gitlab.Config{Host: "gitlab.test", TokenCommand: []string{"echo", "t"}, Timeout: time.Minute, Parallel: 4}, &http.Client{Transport: rt}),
		flows:  map[int]flow{}, stages: map[int64]bool{}, cfg: &Config{DeployJobs: DeployJobs{Stage: "ship-stage", Prod: "ship-prod"}},
	}

	done := "success"
	mrs := []mrwatch.MROut{
		{URL: "a", ProjectID: 1, PipelineID: 10, Pipeline: &done},
		{URL: "b", ProjectID: 2, PipelineID: 11, Pipeline: &done},
		{URL: "c", ProjectID: 3, PipelineID: 12, Pipeline: &done},
		{URL: "d", ProjectID: 1},
	}

	err := p.MRFlows(t.Context(), mrs)
	if err == nil || !strings.Contains(err.Error(), "c:") || strings.Contains(err.Error(), "a:") {
		t.Fatalf("err = %v, want only MR c failed", err)
	}

	for i, want := range []struct{ tags, stage bool }{{true, true}, {false, false}, {false, false}, {true, false}} {
		if mrs[i].Tags != want.tags || mrs[i].Stage != want.stage {
			t.Errorf("mr %s: Tags=%v Stage=%v, want %v", mrs[i].URL, mrs[i].Tags, mrs[i].Stage, want)
		}
	}

	if len(p.stages) != 2 || !p.stages[10] || p.stages[11] {
		t.Errorf("stages = %v, want {10:true 11:false}", p.stages)
	}

	checkNextTags(t, mrs)
}

func checkNextTags(t *testing.T, mrs []mrwatch.MROut) {
	t.Helper()

	for i, want := range [][2]string{{"v1.0.1", "v1.1.0"}, {}, {}, {"v1.0.1", "v1.1.0"}} {
		if got := [2]string{mrs[i].NextTag, mrs[i].NextMinor}; got != want {
			t.Errorf("mr %s: next tags %v, want %v", mrs[i].URL, got, want)
		}
	}
}

func TestMRFlowsStageWait(t *testing.T) {
	t.Parallel()

	p := &Releaser{
		gitlab: gitlab.NewWithHTTP(&gitlab.Config{Host: "gitlab.test", TokenCommand: []string{"echo", "t"}, Timeout: time.Minute, Parallel: 4}, &http.Client{Transport: fakeGitLab(mrFlowsGitLab)}),
		flows:  map[int]flow{}, stages: map[int64]bool{}, cfg: &Config{DeployJobs: DeployJobs{Stage: "ship-stage", Prod: "ship-prod"}},
	}

	done, running := "success", "running"
	mrs := []mrwatch.MROut{
		{URL: "stale", ProjectID: 1, PipelineID: 10, Pipeline: &done, SHA: "bbb", PipelineSHA: "aaa"},
		{URL: "busy", ProjectID: 1, PipelineID: 10, Pipeline: &running, SHA: "aaa", PipelineSHA: "aaa"},
		{URL: "ready", ProjectID: 1, PipelineID: 10, Pipeline: &done, SHA: "aaa", PipelineSHA: "aaa"},
		{URL: "nojob", ProjectID: 2, PipelineID: 11, Pipeline: &done, SHA: "bbb", PipelineSHA: "aaa"},
	}

	if err := p.MRFlows(t.Context(), mrs); err != nil {
		t.Fatal(err)
	}

	for i, want := range []struct{ stage, wait bool }{{false, true}, {false, true}, {true, false}, {false, false}} {
		if mrs[i].Stage != want.stage || mrs[i].StageWait != want.wait {
			t.Errorf("mr %s: Stage=%v StageWait=%v, want %v", mrs[i].URL, mrs[i].Stage, mrs[i].StageWait, want)
		}
	}
}

func TestEmptyDeployJobsMatchNothing(t *testing.T) {
	t.Parallel()

	p := &Releaser{
		gitlab: gitlab.NewWithHTTP(&gitlab.Config{Host: "gitlab.test", TokenCommand: []string{"echo", "t"}, Timeout: time.Minute, Parallel: 4}, &http.Client{Transport: fakeGitLab(mrFlowsGitLab)}),
		flows:  map[int]flow{}, stages: map[int64]bool{}, cfg: &Config{},
	}

	done := "success"
	mrs := []mrwatch.MROut{{URL: "a", ProjectID: 1, PipelineID: 10, Pipeline: &done}}

	if err := p.MRFlows(t.Context(), mrs); err != nil {
		t.Fatal(err)
	}

	if mrs[0].Stage || p.stages[10] {
		t.Errorf("Stage=%v stages=%v, want no stage deploy", mrs[0].Stage, p.stages)
	}

	_, jobs, err := p.tagJobs(t.Context(), 1, "v1.0.0")
	if err != nil || len(jobs) != 0 {
		t.Errorf("tag deploys %v, %v; want none", jobs, err)
	}

	for key, err := range map[string]error{
		"rollouts.release.deploy_jobs.stage": p.DeployStage(t.Context(), "a"),
		"rollouts.release.deploy_jobs.prod":  p.DeployProd(t.Context(), "a", "v1.0.0"),
	} {
		if !errors.Is(err, errRelease) || !strings.Contains(err.Error(), key) {
			t.Errorf("err = %v, want a refusal naming %s", err, key)
		}
	}
}

// mrFlowsGitLab: project 1 has tags and a stage job in pipeline 10, project 2 neither, project 3 fails.
func mrFlowsGitLab(path string) (code int, body string) {
	switch {
	case strings.HasPrefix(path, "/api/v4/projects/3/"):
		return http.StatusInternalServerError, ""
	case strings.HasSuffix(path, "/pipelines"):
		return http.StatusOK, `[{"id":1}]`
	case strings.HasSuffix(path, "/tags") && strings.Contains(path, "/projects/1/"):
		return http.StatusOK, `[{"name":"v1.0.0"}]`
	case strings.HasSuffix(path, "/tags"):
		return http.StatusOK, `[]`
	case strings.Contains(path, "/pipelines/10/jobs"):
		return http.StatusOK, `[{"name":"ship-stage"}]`
	case strings.Contains(path, "/jobs"):
		return http.StatusOK, `[{"name":"build"}]`
	}

	return http.StatusNotFound, ""
}

type queryGitLab func(r *http.Request) (int, string)

func (f queryGitLab) RoundTrip(r *http.Request) (*http.Response, error) {
	code, body := f(r)

	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
}

// noPipelineGitLab serves an MR without a head pipeline; a merge or a new tag lands in writes.
type noPipelineGitLab struct {
	pipelines, tags, approved, created string
	pipelinesCode                      int
	writes                             []string
	merged                             bool   // the MR is already merged
	tagsAfterMerge                     string // the tags the project has once the merge is done
	unsettled                          string // the merge status of the open MR's first unsettledReads reads
	unsettledReads                     int
}

func (g *noPipelineGitLab) serve(r *http.Request) (code int, body string) {
	path := r.URL.Path
	if r.Method != http.MethodGet {
		return g.write(r)
	}

	switch {
	case strings.HasSuffix(path, "/approvals"):
		return http.StatusOK, `{"approved_by":` + g.approved + `}`
	case strings.HasSuffix(path, "/merge_requests/7"):
		return g.mr()
	case strings.HasSuffix(path, "/pipelines") && r.URL.Query().Get("ref") == "":
		return g.pipelinesCode, g.pipelines
	case strings.HasSuffix(path, "/pipelines"):
		return http.StatusOK, `[]`
	case strings.HasSuffix(path, "/repository/tags"):
		return http.StatusOK, g.tags
	case strings.HasSuffix(path, "/refs"):
		return http.StatusOK, g.created
	}

	return http.StatusNotFound, ""
}

// mr is the MR as GitLab shows it, merged or open.
func (g *noPipelineGitLab) mr() (code int, body string) {
	if g.merged {
		return http.StatusOK, `{"project_id":5,"state":"merged","merge_commit_sha":"abc","target_branch":"main"}`
	}

	status := "mergeable"

	if g.unsettledReads > 0 {
		g.unsettledReads--
		status = g.unsettled
	}

	return http.StatusOK, `{"project_id":5,"state":"opened","sha":"a","detailed_merge_status":"` + status + `","target_branch":"main"}`
}

func (g *noPipelineGitLab) write(r *http.Request) (code int, body string) {
	switch {
	case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/merge"):
		g.writes = append(g.writes, "merge")
		g.tags = cmp.Or(g.tagsAfterMerge, g.tags)

		return http.StatusOK, `{"project_id":5,"state":"merged","merge_commit_sha":"abc"}`
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/repository/tags"):
		sent, _ := io.ReadAll(r.Body)
		g.writes = append(g.writes, "tag "+string(sent))
		g.created = `[{"name":"v1.0.1"}]`

		return http.StatusCreated, `{}`
	}

	return http.StatusNotFound, ""
}

// noPipelineReleaser has the card DEMO-1 hold the MR deployNotesURL on g.
func noPipelineReleaser(t *testing.T, g *noPipelineGitLab) *Releaser {
	t.Helper()

	p := rebaseTestPatrol(t, &rebaseGitLab{})
	p.cfg, p.flows = testConfig(), map[int]flow{}
	p.gitlab = gitlab.NewWithHTTP(&gitlab.Config{Host: "gitlab.test", TokenCommand: []string{"echo", "t"}, Timeout: time.Minute, Parallel: 4}, &http.Client{Transport: queryGitLab(g.serve)})

	return p
}

// checkReleased: the merged MR's release ends at the new tag with no pipeline to wait on.
func checkReleased(t *testing.T, p *Releaser) {
	t.Helper()

	row := card.Row{URL: deployNotesURL, State: card.Merged, MergeSHA: "abc"}

	rel, done, err := p.release(t.Context(), "DEMO-1", &row, nil)
	if err != nil || !done || rel.Tag != "v1.0.1" || rel.Pipeline != "" {
		t.Errorf("release = %+v, done = %v, err = %v, want v1.0.1 done", rel, done, err)
	}
}

func TestMergeAndTagWithoutPipeline(t *testing.T) {
	t.Parallel()

	const approved, tagged = `[{"user":{"username":"u"}}]`, `[{"name":"v1.0.0"}]`

	tests := []struct {
		name          string
		gitlab        noPipelineGitLab
		tag           string
		wantErr       string
		writes        []string
		releaseIsDone bool
	}{
		{"no CI, tags", noPipelineGitLab{pipelines: `[]`, tags: tagged, approved: approved}, "v1.0.1", "",
			[]string{"merge", `tag {"ref":"abc","tag_name":"v1.0.1"}`}, true},
		{"chosen minor tag", noPipelineGitLab{pipelines: `[]`, tags: tagged, approved: approved}, "v1.1.0", "",
			[]string{"merge", `tag {"ref":"abc","tag_name":"v1.1.0"}`}, false},
		{"no CI, no tags", noPipelineGitLab{pipelines: `[]`, tags: `[]`, approved: approved}, "", "", []string{"merge"}, false},
		{"stale tag", noPipelineGitLab{pipelines: `[]`, tags: tagged, approved: approved}, "v1.0.0", "not above the highest tag v1.0.0", nil, false},
		{"lower tag", noPipelineGitLab{pipelines: `[]`, tags: tagged, approved: approved}, "v0.9.0", "not above the highest tag v1.0.0", nil, false},
		{"malformed tag", noPipelineGitLab{pipelines: `[]`, tags: tagged, approved: approved}, "release-2", "not a release version", nil, false},
		{"empty tag in a tagging project", noPipelineGitLab{pipelines: `[]`, tags: tagged, approved: approved}, "", "not a release version", nil, false},
		{"tag appears after the merge", noPipelineGitLab{pipelines: `[]`, tags: tagged, approved: approved, tagsAfterMerge: `[{"name":"v1.0.5"}]`},
			"v1.0.1", "merged but not tagged: " + "release: v1.0.1 is not above the highest tag v1.0.5", []string{"merge"}, false},
		{"CI project", noPipelineGitLab{pipelines: `[{"id":1}]`, tags: tagged, approved: approved}, "v1.0.1", "it has no pipeline", nil, false},
		{"query fails", noPipelineGitLab{pipelinesCode: http.StatusForbidden, tags: tagged, approved: approved}, "v1.0.1", "GET projects/5/pipelines", nil, false},
		{"not approved", noPipelineGitLab{pipelines: `[]`, tags: tagged, approved: `[]`}, "v1.0.1", "nobody approved it", nil, false},
		{"not approved, no_review repo", noPipelineGitLab{pipelines: `[]`, tags: tagged, approved: `[]`}, "v1.0.1", "",
			[]string{"merge", `tag {"ref":"abc","tag_name":"v1.0.1"}`}, false},
		{"unchecked then mergeable", noPipelineGitLab{pipelines: `[]`, tags: tagged, approved: approved, unsettled: "unchecked", unsettledReads: 2},
			"v1.0.1", "", []string{"merge", `tag {"ref":"abc","tag_name":"v1.0.1"}`}, false},
		{"checking past the limit", noPipelineGitLab{pipelines: `[]`, tags: tagged, approved: approved, unsettled: "checking", unsettledReads: rebaseTries + 1},
			"v1.0.1", "GitLab says checking", nil, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			g := tt.gitlab
			g.pipelinesCode, g.created = cmp.Or(g.pipelinesCode, http.StatusOK), `[]`

			p := noPipelineReleaser(t, &g)
			p.SetNoReview(func(repo string) bool { return repo == "gitlab/x/pictures" && strings.Contains(tt.name, "no_review") })

			err := p.MergeAndTag(t.Context(), deployNotesURL, "a", tt.tag)
			if (err == nil) != (tt.wantErr == "") || err != nil && !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}

			if !slices.Equal(g.writes, tt.writes) {
				t.Errorf("writes = %q, want %q", g.writes, tt.writes)
			}

			if tt.releaseIsDone {
				checkReleased(t, p)
			}
		})
	}
}

func TestMergeBlockersNoReview(t *testing.T) {
	t.Parallel()

	good := func() *forge.MergeRequest {
		mr := &forge.MergeRequest{State: "opened", SHA: "abc", DetailedMergeStatus: "mergeable"}
		mr.HeadPipeline = &struct {
			ID     int64  `json:"id"`
			SHA    string `json:"sha"`
			Status string `json:"status"`
			WebURL string `json:"web_url"`
		}{SHA: "abc", Status: forge.StatusSuccess}

		return mr
	}
	none := &forge.Approvals{}

	if why := mergeBlockers(good(), none, "abc", false, false); !slices.Contains(why, "nobody approved it") {
		t.Errorf("blockers %q, want nobody approved it without the flag", why)
	}

	if why := mergeBlockers(good(), none, "abc", false, true); len(why) > 0 {
		t.Errorf("blockers %q, want none for a no_review repo", why)
	}

	draft := good()
	draft.Draft = true

	red := good()
	red.HeadPipeline.Status = "failed"

	for name, mr := range map[string]*forge.MergeRequest{"draft": draft, "red": red} {
		if why := mergeBlockers(mr, none, "abc", false, true); len(why) == 0 {
			t.Errorf("%s: no blocker for a no_review repo", name)
		}
	}

	if why := mergeBlockers(good(), none, "other", false, true); len(why) == 0 {
		t.Error("another head: no blocker for a no_review repo")
	}
}

func TestTagMergedShownTag(t *testing.T) {
	t.Parallel()

	const approved, tagged = `[{"user":{"username":"u"}}]`, `[{"name":"v1.0.0"}]`

	for _, tt := range []struct {
		name, tag string
		minor     bool
		prefixes  map[string]string
		tags      string
		wantErr   string
		writes    []string
	}{
		{"shown tag", "v1.0.3", false, nil, tagged, "", []string{`tag {"ref":"abc","tag_name":"v1.0.3"}`}},
		{"outdated tag", "v1.0.0", false, nil, tagged, "not above the highest tag v1.0.0", nil},
		{"next patch", "", false, nil, tagged, "", []string{`tag {"ref":"abc","tag_name":"v1.0.1"}`}},
		{"next minor", "", true, nil, tagged, "", []string{`tag {"ref":"abc","tag_name":"v1.1.0"}`}},
		{"next patch of the project's prefix", "", false, map[string]string{"g/x": "external/go/v"},
			`[{"name":"v2.0.0"},{"name":"external/go/v1.0.0"}]`, "", []string{`tag {"ref":"abc","tag_name":"external/go/v1.0.1"}`}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			g := noPipelineGitLab{pipelines: `[]`, tags: tt.tags, approved: approved, merged: true, created: `[]`, pipelinesCode: http.StatusOK}
			p := noPipelineReleaser(t, &g)
			p.cfg.Release.TagPrefixes = tt.prefixes
			noErr(t, p.cfg.Release.Compile())

			err := p.TagMerged(t.Context(), deployNotesURL, tt.tag, tt.minor)
			if (err == nil) != (tt.wantErr == "") || err != nil && !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}

			if !slices.Equal(g.writes, tt.writes) {
				t.Errorf("writes = %q, want %q", g.writes, tt.writes)
			}
		})
	}
}

// mainGitLab serves an MR merged at mergedAt whose merge commit has pipelines on pipelineRef only.
type mainGitLab struct {
	pipelines, pipelineRef, mergedAt string
	pipelineURLs                     []string
}

func (g *mainGitLab) serve(r *http.Request) (code int, body string) {
	path := r.URL.Path

	switch {
	case strings.HasSuffix(path, "/merge_requests/7"):
		return http.StatusOK, `{"project_id":5,"title":"t","target_branch":"main","merged_at":"` + g.mergedAt + `"}`
	case strings.Contains(path, "/pipelines/9/jobs"):
		return http.StatusOK, `[{"name":"trivy"},{"name":"lint"}]`
	case strings.Contains(path, "/pipelines/8/jobs"):
		return http.StatusOK, `[]`
	case strings.HasSuffix(path, "/pipelines"):
		g.pipelineURLs = append(g.pipelineURLs, r.URL.String())

		if r.URL.Query().Get("ref") != g.pipelineRef {
			return http.StatusOK, `[]`
		}

		return http.StatusOK, g.pipelines
	case strings.HasSuffix(path, "/tags"), strings.HasSuffix(path, "/refs"):
		return http.StatusOK, `[]`
	}

	return http.StatusNotFound, ""
}

type mainPipelineCase struct {
	name, pipelines, ref string
	ci                   bool
	age                  time.Duration
	done                 bool
	label, note          string
	info                 bool
}

//nolint:tparallel // subtests share the fake GitLab state
func TestMainPipeline(t *testing.T) {
	t.Parallel()

	g := &mainGitLab{}

	dir := t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	gl := gitlab.NewWithHTTP(&gitlab.Config{Host: "gitlab.test", TokenCommand: []string{"echo", "t"}, Timeout: time.Minute, Parallel: 4}, &http.Client{Transport: queryGitLab(g.serve)})
	p := &Releaser{gitlab: gl, host: &testHost{db: db}, watcher: mrwatch.New(nil, nil, gl, nil, db), flows: map[int]flow{},
		cfg: &Config{DeployJobs: DeployJobs{Stage: "ship-stage", Prod: "ship-prod"}}}

	tests := []mainPipelineCase{
		{"no CI", `[]`, "main", false, time.Minute, true, "", "", false},
		{"fresh merge", `[]`, "main", true, time.Minute, false, "main pipeline pending", "", false},
		{"old merge", `[]`, "main", true, time.Hour, true, "", "", false},
		{"other ref", `[{"id":9,"status":"running","web_url":"u"}]`, "feature", true, time.Minute, false, "main pipeline pending", "", false},
		{"running", `[{"id":9,"status":"running","web_url":"u"}]`, "main", true, time.Minute, false, "running", "", false},
		{"clean pass", `[{"id":8,"status":"success","web_url":"u"}]`, "main", true, time.Minute, true, "success", "!7 x main pipeline passed: u", true},
		{"passed", `[{"id":9,"status":"success","web_url":"u"}]`, "main", true, time.Minute, true, "success", "!7 x main pipeline passed (allowed to fail: trivy, lint): u", false},
		{"failed", `[{"id":9,"status":"failed","web_url":"u"}]`, "main", true, time.Minute, true, "failed", "!7 x main pipeline failed (trivy, lint): u", false},
		{"canceled", `[{"id":9,"status":"canceled","web_url":"u"}]`, "main", true, time.Minute, true, "canceled", "!7 x main pipeline canceled (trivy, lint): u", false},
	}

	for _, tt := range tests { //nolint:paralleltest // subtests share the fake GitLab state
		t.Run(tt.name, func(t *testing.T) { checkMainPipeline(t, p, g, &tt) })
	}
}

func checkMainPipeline(t *testing.T, p *Releaser, g *mainGitLab, tt *mainPipelineCase) {
	t.Helper()

	ctx := t.Context()
	row := card.Row{URL: "https://gitlab.test/g/x/-/merge_requests/7", MergeSHA: "abc"}

	g.pipelines, g.pipelineRef, g.pipelineURLs = tt.pipelines, tt.ref, nil
	g.mergedAt = time.Now().Add(-tt.age).UTC().Format(time.RFC3339)
	p.flows[5] = flow{CI: tt.ci, at: time.Now()}

	_, err := p.db().ExecContext(ctx, `DELETE FROM mark; DELETE FROM mr_event`)
	if err != nil {
		t.Fatal(err)
	}

	rel, done, err := p.release(ctx, "A-1", &row, nil)
	if err != nil || done != tt.done || rel.Pipeline != tt.label {
		t.Fatalf("done = %v, label %q, err = %v, want done %v, label %q", done, rel.Pipeline, err, tt.done, tt.label)
	}

	if len(g.pipelineURLs) == 0 || !strings.Contains(g.pipelineURLs[0], "ref=main") {
		t.Errorf("pipeline requests %v lack ref=main", g.pipelineURLs)
	}

	checkMainNote(t, p, rel, tt.note, tt.info)
}

// checkMainNote: the note goes once, and only for a settled pipeline.
func checkMainNote(t *testing.T, p *Releaser, rel *Release, note string, info bool) {
	t.Helper()

	ctx := t.Context()

	n, err := p.mainNote(ctx, rel)
	if err != nil {
		t.Fatal(err)
	}

	again, _ := p.mainNote(ctx, rel)

	var (
		text   string
		action bool
	)

	_ = p.db().QueryRowContext(ctx, `SELECT text, action FROM mr_event`).Scan(&text, &action)

	if text != note || action != (note != "" && !info) || n != btoi(note != "") || again != 0 {
		t.Errorf("note %q, action %v (%d, then %d), want %q, info %v", text, action, n, again, note, info)
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}

	return 0
}

// rebaseGitLab accepts a rebase; the MR needs one on the first poll, then shows mergeErr or its new head.
type rebaseGitLab struct {
	polls    int
	mergeErr string
}

func (g *rebaseGitLab) serve(r *http.Request) (code int, body string) {
	switch {
	case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/rebase"):
		return http.StatusAccepted, `{}`
	case strings.HasSuffix(r.URL.Path, "/merge_requests/7"):
		g.polls++

		if g.polls == 1 {
			return http.StatusOK, `{"state":"opened","sha":"a","detailed_merge_status":"need_rebase"}`
		}

		if g.mergeErr != "" {
			return http.StatusOK, `{"state":"opened","sha":"a","merge_error":"` + g.mergeErr + `"}`
		}

		return http.StatusOK, `{"state":"opened","sha":"b"}`
	}

	return http.StatusNotFound, ""
}

func TestRebaseWaits(t *testing.T) {
	t.Parallel()

	const url = "https://gitlab.test/g/x/-/merge_requests/7"

	g := &rebaseGitLab{}
	p := rebaseTestPatrol(t, g)
	ctx := t.Context()

	if err := p.Rebase(ctx, url); err != nil {
		t.Fatalf("rebased: err = %v", err)
	}

	if ev, _ := p.sessions.Pending(ctx, "DEMO-1"); len(ev) != 0 {
		t.Fatalf("rebased: planner got %v", ev)
	}

	if !p.watcher.Owns(url, "b") {
		t.Fatal("rebased: head b is not recorded as own")
	}

	g.polls, g.mergeErr = 0, "conflicts"

	err := p.Rebase(ctx, url)
	if err == nil || !strings.Contains(err.Error(), "conflicts") || !errors.Is(err, errRelease) || errors.Is(err, ErrRebaseTaken) {
		t.Fatalf("rejected: err = %v, want errRelease naming the conflict without ErrRebaseTaken", err)
	}

	if !strings.Contains(err.Error(), "planner") {
		t.Fatalf("rejected: err = %v, want it naming the planner", err)
	}

	if p.watcher.Owns(url, "a") {
		t.Fatal("rejected: the refused rebase's head is recorded as own")
	}

	ev, _ := p.sessions.Pending(ctx, "DEMO-1")
	if len(ev) != 1 || !strings.Contains(ev[0].Text, "GitLab could not rebase") {
		t.Fatalf("rejected: planner got %v", ev)
	}
}

func TestReleaseRebaseFailedPart(t *testing.T) {
	t.Parallel()

	const url = deployNotesURL

	g := &rebaseGitLab{mergeErr: "conflicts"}
	p := rebaseTestPatrol(t, g)
	h := p.testHost()
	ctx := t.Context()

	h.partHolds = true

	err := p.Rebase(ctx, url)
	if !errors.Is(err, ErrRebaseTaken) || !errors.Is(err, errRelease) || !strings.Contains(err.Error(), "back to code") {
		t.Fatalf("part holds the MR: err = %v", err)
	}

	if ev, _ := p.sessions.Pending(ctx, "DEMO-1"); len(ev) != 0 {
		t.Fatalf("part holds the MR: planner got %v", ev)
	}

	if !slices.Equal(h.rebases, []string{url}) {
		t.Fatalf("host asked for %v, want [%s]", h.rebases, url)
	}

	g.polls, h.partErr = 0, ErrRebaseForeman

	err = p.Rebase(ctx, url)
	if !errors.Is(err, ErrRebaseForeman) || errors.Is(err, ErrRebaseTaken) || strings.Contains(err.Error(), "back to code") {
		t.Fatalf("part did not take it: err = %v", err)
	}
}

// rebaseTestPatrol has the card DEMO-1 hold the MR deployNotesURL on g.
func rebaseTestPatrol(t *testing.T, g *rebaseGitLab) *Releaser {
	t.Helper()

	url := deployNotesURL

	dir := t.TempDir()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	cards := card.New(&card.Config{Tracker: tasktracker.Settings{Site: "https://x"}}, pp, db)

	err = cards.Create(t.Context(), &card.Card{Key: "DEMO-1", Title: "t", Worktrees: []card.Row{{Repo: "gitlab/x/pictures", Branch: "DEMO-1", URL: url, State: card.Open}}}, "goal\n")
	if err != nil {
		t.Fatal(err)
	}

	return &Releaser{
		gitlab: gitlab.NewWithHTTP(&gitlab.Config{Host: "gitlab.test", TokenCommand: []string{"echo", "t"}, Timeout: time.Minute, Parallel: 4}, &http.Client{Transport: queryGitLab(g.serve)}),
		host:   &testHost{db: db}, cards: cards, sessions: session.New(pp, db), rebasePoll: time.Millisecond, rebasePolls: rebaseTries,
		watcher: mrwatch.New(nil, cards, nil, nil, db),
	}
}

func TestMRFlowsCachedStages(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex

	listed := map[string]int{}
	rt := queryGitLab(func(r *http.Request) (int, string) {
		if strings.HasSuffix(r.URL.Path, "/jobs") {
			mu.Lock()
			listed[r.URL.Path]++
			mu.Unlock()
		}

		return mrFlowsGitLab(r.URL.Path)
	})

	p := &Releaser{
		gitlab: gitlab.NewWithHTTP(&gitlab.Config{Host: "gitlab.test", TokenCommand: []string{"echo", "t"}, Timeout: time.Minute, Parallel: 4}, &http.Client{Transport: rt}),
		flows:  map[int]flow{}, stages: map[int64]bool{10: true, 11: false}, cfg: testConfig(),
	}

	done := "success"
	mrs := []mrwatch.MROut{
		{URL: "a", ProjectID: 1, PipelineID: 10, Pipeline: &done},
		{URL: "b", ProjectID: 2, PipelineID: 11, Pipeline: &done},
	}

	for range 2 {
		if err := p.MRFlows(t.Context(), mrs); err != nil {
			t.Fatal(err)
		}
	}

	if n10, n11 := listed["/api/v4/projects/1/pipelines/10/jobs"], listed["/api/v4/projects/2/pipelines/11/jobs"]; n10 != 2 || n11 != 0 {
		t.Errorf("job lists = %v, want pipeline 10 twice and 11 never", listed)
	}

	if !mrs[0].Stage || mrs[1].Stage {
		t.Errorf("Stage = %v %v, want true false", mrs[0].Stage, mrs[1].Stage)
	}
}

func TestDeployStageNotOnHead(t *testing.T) {
	t.Parallel()

	var posted []string

	rt := queryGitLab(func(r *http.Request) (int, string) {
		if r.Method != http.MethodGet {
			posted = append(posted, r.URL.Path)
		}

		return http.StatusOK, `{"sha":"bbb","head_pipeline":{"id":5,"status":"success","sha":"aaa"}}`
	})
	p := &Releaser{
		gitlab: gitlab.NewWithHTTP(&gitlab.Config{Host: "gitlab.test", TokenCommand: []string{"echo", "t"}, Timeout: time.Minute, Parallel: 4}, &http.Client{Transport: rt}),
		cfg:    testConfig(),
	}

	err := p.DeployStage(t.Context(), "https://gitlab.test/g/x/-/merge_requests/7")
	if !errors.Is(err, errRelease) || !strings.Contains(err.Error(), "not on the head") {
		t.Errorf("err = %v, want errRelease about the head", err)
	}

	if len(posted) != 0 {
		t.Errorf("requests = %v, want none that change a job", posted)
	}
}

func TestRunStageJobPolls(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, status, failPath, wantPath string
		wantPoll                         bool
	}{
		{"play", "manual", "", "/play", true},
		{"retry", "success", "", "/retry", true},
		{"failed play", "manual", "/play", "/play", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var posted string

			rt := queryGitLab(func(r *http.Request) (int, string) {
				posted = r.URL.Path

				if tt.failPath != "" && strings.HasSuffix(r.URL.Path, tt.failPath) {
					return http.StatusInternalServerError, ""
				}

				return http.StatusOK, `{}`
			})
			h := &testHost{}
			p := &Releaser{
				gitlab: gitlab.NewWithHTTP(&gitlab.Config{Host: "gitlab.test", TokenCommand: []string{"echo", "t"}, Timeout: time.Minute, Parallel: 4}, &http.Client{Transport: rt}),
				host:   h,
			}

			_ = p.runStageJob(t.Context(), &gitlab.MergeRequest{ProjectID: 5}, &gitlab.Job{ID: 3, Name: "ship-stage", Status: tt.status})

			if !strings.HasSuffix(posted, tt.wantPath) {
				t.Errorf("request path = %q, want suffix %q", posted, tt.wantPath)
			}

			if got := h.polled; got != tt.wantPoll {
				t.Errorf("polled = %v, want %v", got, tt.wantPoll)
			}
		})
	}
}

func TestStageDeploys(t *testing.T) {
	t.Parallel()

	const url = "https://gitlab.test/g/x/-/merge_requests/7"

	p := rebaseTestPatrol(t, &rebaseGitLab{})
	p.rollouts = rollouts.NewRepository(p.db())
	p.cfg = testConfig()
	p.kube = kubetest.Default(map[string]kube.Cluster{"s": {Env: "stage", Namespaces: []string{"n"}}})
	p.watcher = mrwatch.New(nil, p.cards, nil, nil, p.db())

	ctx := t.Context()
	m := &mrwatch.MROut{URL: url, Name: "x!7", Key: "DEMO-1", Branch: "v1.0.0", PipelineSHA: "abc"}
	old := time.Now().Add(-time.Hour)

	steps := []struct {
		name           string
		id             int64
		status         string
		finished       *time.Time
		events, opened int
		stalled        bool
	}{
		{"running", 1, "running", nil, 1, 1, false},
		{"running again", 1, "running", nil, 1, 1, false},
		{"failed", 1, "failed", nil, 2, 1, true},
		{"retry", 2, "running", nil, 3, 1, false},
		{"old success", 3, "success", &old, 3, 1, false},
	}

	for _, s := range steps {
		jobs := []gitlab.Job{{ID: s.id, Name: "ship-stage", Status: s.status, WebURL: "job", FinishedAt: s.finished}}
		if err := p.stageDeploys(ctx, m, jobs); err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}

		var events int

		err := p.db().QueryRowContext(ctx, `SELECT count(*) FROM mr_event WHERE task_key = 'DEMO-1'`).Scan(&events)
		if err != nil {
			t.Fatal(err)
		}

		list, _ := p.rollouts.List(ctx)
		if events != s.events || len(list) != s.opened || s.stalled && list[0].Status == rollouts.Deploying {
			t.Fatalf("%s: events=%d rollouts=%v, want %d events and %d rollouts", s.name, events, list, s.events, s.opened)
		}
	}

	if mark, _ := p.host.Mark(ctx, "deploy:"+url+":stage:3"); mark != deployDone {
		t.Errorf("old job mark = %q, want done", mark)
	}
}

const deployNotesURL = "https://gitlab.test/g/x/-/merge_requests/7"

func deployNotesPatrol(t *testing.T) *Releaser {
	t.Helper()

	p := rebaseTestPatrol(t, &rebaseGitLab{})
	p.rollouts = rollouts.NewRepository(p.db())
	p.cfg = testConfig()
	p.kube = kubetest.Default(map[string]kube.Cluster{
		"s": {Env: "stage", Namespaces: []string{"n"}}, "p": {Env: "prod", Namespaces: []string{"n"}},
	})
	p.watcher = mrwatch.New(nil, p.cards, nil, nil, p.db())

	return p
}

func deployNotesCounts(t *testing.T, p *Releaser) (events, opened int) {
	t.Helper()

	err := p.db().QueryRowContext(t.Context(), `SELECT count(*) FROM mr_event WHERE task_key = 'DEMO-1'`).Scan(&events)
	if err != nil {
		t.Fatal(err)
	}

	list, err := p.rollouts.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	return events, len(list)
}

func prodRelease(status string, finished *time.Time) *Release {
	jobs := []gitlab.Job{{ID: 1, Name: "ship-prod", Status: status, FinishedAt: finished}}

	return &Release{URL: deployNotesURL, Name: "x!7", Key: "DEMO-1", Tag: "v1.0.0", Prod: status, prodJobs: jobs}
}

func TestDeployNotesSettledLongAgo(t *testing.T) {
	t.Parallel()

	p := deployNotesPatrol(t)
	old := time.Now().Add(-90 * 24 * time.Hour)

	noted, err := p.deployNotes(t.Context(), prodRelease(gitlab.StatusSuccess, &old))
	if err != nil || noted != 0 {
		t.Fatalf("noted = %d, err = %v, want 0", noted, err)
	}

	if events, opened := deployNotesCounts(t, p); events != 0 || opened != 0 {
		t.Errorf("events = %d, rollouts = %d, want none", events, opened)
	}

	if mark, _ := p.host.Mark(t.Context(), "deploy:"+deployNotesURL+":prod:v1.0.0"); mark != deployDone {
		t.Errorf("mark = %q, want done", mark)
	}
}

func TestDeployNotesFresh(t *testing.T) {
	t.Parallel()

	recent := time.Now().Add(-time.Minute)

	for name, rel := range map[string]*Release{
		"running":      prodRelease(gitlab.StatusRunning, nil),
		"just success": prodRelease(gitlab.StatusSuccess, &recent),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			p := deployNotesPatrol(t)

			noted, err := p.deployNotes(t.Context(), rel)
			if err != nil || noted != 1 {
				t.Fatalf("noted = %d, err = %v, want 1", noted, err)
			}

			if events, opened := deployNotesCounts(t, p); events != 1 || opened != 1 {
				t.Errorf("events = %d, rollouts = %d, want 1 and 1", events, opened)
			}
		})
	}
}

func TestDeployNotesFailedLater(t *testing.T) {
	t.Parallel()

	p := deployNotesPatrol(t)
	old := time.Now().Add(-90 * 24 * time.Hour)

	if err := p.host.SetMark(t.Context(), "deploy:"+deployNotesURL+":prod:v1.0.0", deployStarted); err != nil {
		t.Fatal(err)
	}

	noted, err := p.deployNotes(t.Context(), prodRelease(gitlab.StatusFailed, &old))
	if err != nil || noted != 1 {
		t.Fatalf("noted = %d, err = %v, want 1", noted, err)
	}

	if events, _ := deployNotesCounts(t, p); events != 1 {
		t.Errorf("events = %d, want the failure note", events)
	}

	if mark, _ := p.host.Mark(t.Context(), "deploy:"+deployNotesURL+":prod:v1.0.0"); mark != deployFailed {
		t.Errorf("mark = %q, want failed", mark)
	}
}

func TestNotifyJournalsInfo(t *testing.T) {
	t.Parallel()

	p := testReleaser(t)
	p.watcher = mrwatch.New(nil, nil, nil, mrwatch.NewRepository(p.db()), p.db())
	ctx := t.Context()

	if err := p.notify(ctx, "DEMO-1", "deploy: stage v1 started", false); err != nil {
		t.Fatal(err)
	}

	if err := p.notify(ctx, "DEMO-1", "deploy: stage v1 failed", true); err != nil {
		t.Fatal(err)
	}

	events, err := p.tasks.Journal(ctx, "DEMO-1", 10)
	if err != nil || len(events) != 2 || events[0].Kind != "mr.changed" || events[0].Text != "deploy: stage v1 started" ||
		events[1].Text != "deploy: stage v1 failed" {
		t.Fatalf("journal %v, %v; want both notices as mr.changed", events, err)
	}
}

// tagsGitLab serves the MR of deployNotesURL, merged into v1.0.1…v1.0.5, whose tags have no pipelines.
func tagsGitLab(r *http.Request) (code int, body string) {
	switch path := r.URL.Path; {
	case strings.HasSuffix(path, "/merge_requests/7"):
		return http.StatusOK, `{"project_id":5,"title":"t","target_branch":"main"}`
	case strings.HasSuffix(path, "/refs"):
		return http.StatusOK, `[{"name":"v1.0.3"},{"name":"v1.0.1"},{"name":"v1.0.5"},{"name":"v1.0.2"},{"name":"v1.0.4"}]`
	case strings.HasSuffix(path, "/compare"):
		return http.StatusOK, `{"commits":[]}`
	case strings.HasSuffix(path, "/pipelines"):
		return http.StatusOK, `[]`
	}

	return http.StatusNotFound, ""
}

// scanTagged scans the merged MR of deployNotesURL against what prod runs and returns the releases left on the page.
func scanTagged(t *testing.T, running map[string]map[string][]Runs) (*Releaser, []Release) {
	t.Helper()

	p := deployNotesPatrol(t)
	p.gitlab = gitlab.NewWithHTTP(&gitlab.Config{Host: "gitlab.test", TokenCommand: []string{"echo", "t"}, Timeout: time.Minute, Parallel: 4}, &http.Client{Transport: queryGitLab(tagsGitLab)})
	p.flows = map[int]flow{5: {CI: true, TagCI: true, at: time.Now()}}

	sc := releaseScan{out: []Release{}}
	row := card.Row{URL: deployNotesURL, State: card.Merged, MergeSHA: "abc"}

	if err := p.scanRelease(t.Context(), &sc, "DEMO-1", &row, running); err != nil {
		t.Fatal(err)
	}

	return p, sc.out
}

func TestReleaseEndsWhenProdRunsOlderTag(t *testing.T) {
	t.Parallel()

	p, left := scanTagged(t, map[string]map[string][]Runs{"x": {"prod": {{Version: "v1.0.2"}}}})
	if len(left) != 0 {
		t.Fatalf("releases = %+v, want none", left)
	}

	if mark, _ := p.host.Mark(t.Context(), "released:"+deployNotesURL); mark != "v1.0.2" {
		t.Errorf("released mark = %q, want v1.0.2", mark)
	}

	if events, opened := deployNotesCounts(t, p); events != 0 || opened != 0 {
		t.Errorf("events = %d, rollouts = %d, want none", events, opened)
	}
}

func TestReleaseKeepsWhenProdRunsTagWithoutMerge(t *testing.T) {
	t.Parallel()

	for name, running := range map[string]map[string]map[string][]Runs{
		"tag without the merge": {"x": {"prod": {{Version: "v1.0.9"}}}},
		"rolling out":           {"x": {"prod": {{Version: "v1.0.2", Rolling: true}}}},
		"stage only":            {"x": {"stage": {{Version: "v1.0.2"}}}},
		"other service":         {"y": {"prod": {{Version: "v1.0.2"}}}},
		"empty":                 {},
		"nil":                   nil,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			p, left := scanTagged(t, running)
			if len(left) != 1 || left[0].Tag != "v1.0.1" || left[0].Newer != "v1.0.5" {
				t.Fatalf("releases = %+v, want the one for v1.0.1", left)
			}

			if mark, _ := p.host.Mark(t.Context(), "released:"+deployNotesURL); mark != "" {
				t.Errorf("released mark = %q, want none", mark)
			}
		})
	}
}

func TestSettingsPacesDefaultAndValidate(t *testing.T) {
	t.Parallel()

	s := DefaultSettings()
	if s.MergeWait != 20*time.Second || s.NextTagsTTL != 20*time.Second {
		t.Errorf("defaults merge_wait %s, next_tags_ttl %s, want 20s each", s.MergeWait, s.NextTagsTTL)
	}

	s.MergeWait, s.NextTagsTTL = time.Minute, time.Hour

	if c := s.Config(); c.MergeWait != time.Minute || c.NextTagsTTL != time.Hour {
		t.Errorf("config merge wait %s, next tags ttl %s, want the section's", c.MergeWait, c.NextTagsTTL)
	}

	for _, set := range []func(*Settings){func(s *Settings) { s.MergeWait = 0 }, func(s *Settings) { s.NextTagsTTL = 0 }} {
		bad := DefaultSettings()
		set(bad)

		if err := bad.Validate(); !errors.Is(err, ErrConfig) {
			t.Errorf("Validate = %v, want ErrConfig", err)
		}
	}
}

func TestNextTagsTTLFollowsConfig(t *testing.T) {
	t.Parallel()

	read := map[int]nextTag{1: {tags: [2]string{"v1.0.1", "v1.1.0"}, at: time.Now().Add(-time.Minute)}}

	for ttl, want := range map[time.Duration]bool{time.Hour: true, time.Second: false} {
		p := &Releaser{cfg: &Config{NextTagsTTL: ttl}, nexts: read}
		if _, ok := p.cachedNext(1); ok != want {
			t.Errorf("a read 1m ago with ttl %s: cached %v, want %v", ttl, ok, want)
		}
	}
}

func TestMergeWaitFollowsConfig(t *testing.T) {
	t.Parallel()

	// With no wait left the loop does not ask GitLab again, which this releaser cannot answer.
	p := &Releaser{cfg: &Config{MergeWait: time.Nanosecond}}
	mr := &forge.MergeRequest{}

	got, err := p.waitMergeCommit(t.Context(), "u", mr)
	if err != nil || got != mr {
		t.Errorf("waitMergeCommit = %v, %v; want the MR as it was", got, err)
	}
}
