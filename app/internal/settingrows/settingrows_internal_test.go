package settingrows

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"patrol/internal/confine"
	"patrol/internal/proc"
	"patrol/internal/testkit"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

var errRefused = errors.New("refused")

// fakeHost has the steps the test edits and the tree it is given.
type fakeHost struct {
	mu    sync.Mutex
	steps map[int64][]tracker.Step
	last  int64
	tree  func(ctx context.Context, issue int64) (string, string, error)
}

func (h *fakeHost) Steps(_ context.Context, issue int64) ([]tracker.Step, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	return slices.Clone(h.steps[issue]), nil
}

func (h *fakeHost) IssueTree(ctx context.Context, issue int64) (dir, state string, err error) {
	return h.tree(ctx, issue)
}

func (*fakeHost) Go(_ context.Context, _ string, fn func())      { go fn() }
func (*fakeHost) PushProposals()                                 {}
func (*fakeHost) ReadBox() (*confine.Box, error)                 { return &confine.Box{}, nil }
func (*fakeHost) Errorf(context.Context, string, string, ...any) {}
func (*fakeHost) Root() string                                   { return "" }

func (h *fakeHost) start(issue int64) int64 {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.steps == nil {
		h.steps = map[int64][]tracker.Step{}
	}

	h.last++
	h.steps[issue] = append(h.steps[issue], tracker.Step{ID: h.last, Step: tracker.StepCode})

	return h.last
}

func (h *fakeHost) end(issue, step int64) {
	h.mu.Lock()
	defer h.mu.Unlock()

	for i := range h.steps[issue] {
		if h.steps[issue][i].ID == step {
			h.steps[issue][i].Ended, h.steps[issue][i].Result = 1, tracker.ResDone
		}
	}
}

func testReader(reads SettingReads, h *fakeHost) *Reader {
	r := &Reader{}
	r.Wire(reads, h, Limits{Build: time.Minute, Judge: time.Minute})

	return r
}

// A key only the issue's code knows is read by the build of the ended code step, without the secrets of the file.
func TestIssueBuildReadsSettings(t *testing.T) {
	t.Parallel()

	const issue = 1

	ctx := t.Context()
	h := &fakeHost{tree: func(context.Context, int64) (string, string, error) { return "/lane", "tree", nil }}
	r := testReader(buildReads(map[string]string{"token": ""}), h)
	old, data := []byte("issues:\n  token: hush\n"), []byte("issues:\n  token: hush\n  budget: 3\n")
	build := buildReads(map[string]string{"token": "", "budget": "1"})

	var (
		builds  int
		failure error
	)

	r.By = Hooks{
		Build: func(_ context.Context, appDir, _ string) error {
			builds++

			if appDir != "/lane/app" {
				t.Errorf("built %s", appDir)
			}

			return failure
		},
		Run: func(_ context.Context, _ string, doc []byte) ([]byte, error) {
			if strings.Contains(string(doc), "hush") {
				t.Errorf("the build got the secret: %s", doc)
			}

			v, verr := build.View(doc)
			if verr != nil {
				return nil, verr
			}

			return json.Marshal(v)
		},
	}

	ask := func() *web.ProposalChanges { return r.Changes(ctx, issue, old, data) }
	// settle waits for the read ask started.
	settle := func() {
		t.Helper()
		testkit.Eventually(t, "the read ends", func() bool {
			r.mu.Lock()
			defer r.mu.Unlock()

			return r.reading == nil
		})
	}

	if got := ask(); got.Waits != waitCode {
		t.Fatalf("before a code step %+v", got)
	}

	step := h.start(issue)

	if got := ask(); got.Waits != waitCode {
		t.Fatalf("while the code step runs %+v", got)
	}

	h.end(issue, step)

	if got := ask(); got.Waits != waitRead {
		t.Fatalf("the first answer %+v; want the read announced", got)
	}

	settle()

	if got := ask(); !slices.Equal(changedRows(got), []string{"budget >3 new"}) || got.Rows[0].Doc != "budget doc" || got.Other || builds != 1 {
		t.Fatalf("read %+v after %d builds", got, builds)
	}

	failure = errRefused

	h.end(issue, h.start(issue))
	ask()
	settle()

	if got := ask(); got.Error != failIssue || len(got.Rows) != 0 || builds != 2 {
		t.Fatalf("a broken build %+v after %d builds", got, builds)
	}

	failure = proc.ErrStopped

	h.end(issue, h.start(issue))
	ask()
	settle()

	if got := r.issues[issueDocs{docsOf(old, data), issue}]; got == nil || got.res.Error == "" {
		t.Errorf("a stopped build was kept: %+v", got)
	}

	// The reload's staged build tells what it writes when the running one refuses the file.
	if text, rerr := r.Record(old, data); rerr == nil {
		t.Errorf("recorded %s of a file no build read", text)
	}

	if text, rerr := r.RecordBy("staged")(ctx, old, data); rerr != nil || !strings.Contains(text, `"key":"budget"`) {
		t.Errorf("recorded %s, %v", text, rerr)
	}
}

// A change first asked while another issue's stale read is looked at again is read right after it, whatever that says.
func TestIssueBuildReadsWhatWaited(t *testing.T) {
	t.Parallel()

	for name, failure := range map[string]error{"unchanged": nil, "busy": ErrTreeBusy} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			const first, second = 1, 2

			ctx := t.Context()
			old, data := []byte("issues: {}\n"), []byte("issues:\n  budget: 3\n")
			release := make(chan struct{})
			build := buildReads(map[string]string{"budget": "1"})

			h := &fakeHost{tree: func(_ context.Context, issue int64) (string, string, error) {
				if issue == first {
					<-release

					return "/lane", "tree", failure
				}

				return "/lane", "tree", nil
			}}

			for _, id := range []int64{first, second} {
				h.end(id, h.start(id))
			}

			r := testReader(buildReads(map[string]string{}), h)
			r.By = Hooks{
				Build: func(context.Context, string, string) error { return nil },
				Run: func(_ context.Context, _ string, doc []byte) ([]byte, error) {
					v, err := build.View(doc)
					if err != nil {
						return nil, err
					}

					return json.Marshal(v)
				},
			}

			step, err := r.codeDone(ctx, first)
			if err != nil {
				t.Fatal(err)
			}

			had := &issueRead{step: step, state: "tree", at: time.Now().Add(-2 * settingsRecheck), res: noRows("", failIssue)}
			r.issues = map[issueDocs]*issueRead{{docsOf(old, data), first}: had}

			if got := r.issueChanges(ctx, first, old, data); got != had.res {
				t.Errorf("the stale read %+v", got)
			}

			if got := r.issueChanges(ctx, second, old, data); got.Waits != waitRead {
				t.Errorf("the second issue %+v; want it to wait", got)
			}

			close(release)
			testkit.Eventually(t, "the second issue is read", func() bool {
				r.mu.Lock()
				defer r.mu.Unlock()

				got := r.issues[issueDocs{docsOf(old, data), second}]

				return r.reading == nil && got != nil && slices.Equal(changedRows(got.res), []string{"budget >3 new"})
			})
		})
	}
}

// A land or a new step that takes the worktree during the build leaves nothing kept.
func TestIssueBuildDropsAMovedTree(t *testing.T) {
	t.Parallel()

	trees := 0
	h := &fakeHost{tree: func(context.Context, int64) (string, string, error) {
		trees++

		return "/lane", strconv.Itoa(trees), nil
	}}
	r := testReader(buildReads(map[string]string{"budget": ""}), h)
	r.By = Hooks{
		Build: func(context.Context, string, string) error { return nil },
		Run:   func(context.Context, string, []byte) ([]byte, error) { return []byte(`{}`), nil },
	}

	if got, err := r.issueBuildRead(t.Context(), &settingAsk{issue: 1}); !errors.Is(err, ErrTreeBusy) {
		t.Errorf("read %+v, %v; want errTreeBusy", got, err)
	}
}
