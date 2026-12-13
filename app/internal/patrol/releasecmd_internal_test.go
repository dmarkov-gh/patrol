package patrol

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/gitlab"
	"patrol/internal/paths"
	"patrol/internal/roles/rolestest"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/tasks"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestMRReviewersCommand(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	var puts []string

	cfg := &gitlab.Config{Host: "gl.test", TokenCommand: []string{"echo", "t"}}
	p := &Patrol{
		tasks: tasks.New(pp, db, session.New(pp, db).WithRoles(rolestest.Must()), nil, nil),
		gitlab: gitlab.NewWithHTTP(cfg, &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()

			switch {
			case r.Method == http.MethodPut:
				b, _ := io.ReadAll(r.Body)
				puts = append(puts, string(b))
				_, _ = rec.WriteString(`{}`)
			case r.URL.Query().Get("username") == "ann":
				_, _ = rec.WriteString(`[{"id":5}]`)
			default:
				_, _ = rec.WriteString(`[]`)
			}

			return rec.Result(), nil
		})}),
	}

	link := "https://gl.test/g/x/-/merge_requests/1"

	if err = p.setMRReviewers(t.Context(), link, namesArg([]string{link, "ann,nobody"})); err == nil || len(puts) != 0 {
		t.Fatalf("unknown reviewer: %v, PUTs %v", err, puts)
	}

	if err = p.setMRReviewers(t.Context(), link, namesArg([]string{link})); err != nil ||
		len(puts) != 1 || strings.TrimSpace(puts[0]) != `{"reviewer_ids":[]}` {
		t.Fatalf("no reviewer: %v, PUTs %v", err, puts)
	}
}

func TestReleaseArity(t *testing.T) {
	t.Parallel()

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}}
	head := strings.Repeat("a", 40)

	for _, tc := range []struct {
		cmd  string
		args []string
		want bool
	}{
		{"merge", []string{"u", head}, true},
		{"merge", []string{"u", head, "v1.2.3"}, true},
		{"merge", []string{"u", head, "minor"}, false},
		{"merge", []string{"u", head, "next"}, false},
		{"merge", []string{"u", "nothead", "v1.2.3"}, false},
		{"tag", []string{"u"}, true},
		{"tag", []string{"u", "minor"}, true},
		{"tag", []string{"u", "v1.2.3"}, true},
		{"tag", []string{"u", "1.2"}, false},
		{"mr-draft", []string{"u"}, true},
		{"mr-draft", []string{"u", "draft"}, true},
		{"mr-draft", []string{"u", "ready"}, false},
		{"mr-reviewers", []string{"u"}, true},
		{"mr-reviewers", []string{"u", "ann,bob"}, true},
		{"mr-reviewers", []string{"u", "ann", "bob"}, false},
	} {
		if got := p.releaseArity(tc.cmd, tc.args); got != tc.want {
			t.Errorf("releaseArity(%s %q) = %v, want %v", tc.cmd, tc.args, got, tc.want)
		}
	}
}
