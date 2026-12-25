package jira

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"patrol/internal/tasktracker"
)

type fake struct {
	mu     sync.Mutex
	issues map[string]string
	search func(jql string) string
	posts  []string
	auths  map[string]bool
}

const me = `{"accountId":"me1","displayName":"Me","emailAddress":"me@x"}`

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.auths[r.Header.Get("Authorization")] = true

	path := strings.TrimPrefix(r.URL.Path, "/rest/api/3")

	switch {
	case path == "/myself":
		_, _ = io.WriteString(w, me)
	case path == "/search/jql":
		var in struct {
			JQL string `json:"jql"`
		}

		_ = json.NewDecoder(r.Body).Decode(&in)
		f.posts = append(f.posts, in.JQL)
		_, _ = io.WriteString(w, f.search(in.JQL))
	case strings.HasSuffix(path, "/transitions") && r.Method == http.MethodPost:
		b, _ := io.ReadAll(r.Body)
		f.posts = append(f.posts, path+" "+string(b))

		w.WriteHeader(http.StatusNoContent)
	case strings.HasSuffix(path, "/transitions"):
		_, _ = io.WriteString(w, `{"transitions":[{"id":"11","name":"Start","to":{"name":"In Progress"}},{"id":"31","name":"Finish","to":{"name":"Finished"}}]}`)
	case strings.HasPrefix(path, "/issue/"):
		body, ok := f.issues[strings.TrimPrefix(path, "/issue/")]
		if !ok {
			http.Error(w, `{"errorMessages":["no"]}`, http.StatusNotFound)

			return
		}

		_, _ = io.WriteString(w, body)
	default:
		http.NotFound(w, r)
	}
}

// handlerTransport serves requests in process: the sandbox forbids listening sockets.
type handlerTransport struct{ h http.Handler }

func (t handlerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	t.h.ServeHTTP(w, r)

	return w.Result(), nil
}

func setup(t *testing.T, issues map[string]string, search func(string) string) (*Client, *fake) {
	t.Helper()

	f := &fake{issues: issues, search: search, auths: map[string]bool{}}
	c := NewWithHTTP(&Config{Site: "https://jira.test", Project: "DEMO", EmailCmd: []string{"echo", "me@x"}, TokenCmd: []string{"echo", "tok"}},
		&http.Client{Transport: handlerTransport{f}})

	return c, f
}

const mineIssue = `{"key":"DEMO-1","fields":{"summary":"Do it","status":{"name":"To Do"},"project":{"key":"DEMO"},
 "issuetype":{"name":"Task","hierarchyLevel":0},"assignee":{"accountId":"me1","displayName":"Me"},
 "reporter":{"accountId":"other","displayName":"Boss"},"priority":{"name":"High"},"labels":["a","b"],
 "parent":{"key":"DEMO-9","fields":{"summary":"Epic one","issuetype":{"name":"Epic"}}},
 "subtasks":[{"key":"DEMO-2","fields":{"summary":"Sub","status":{"name":"Done"}}}],
 "issuelinks":[{"type":{"inward":"is blocked by","outward":"blocks"},"outwardIssue":{"key":"DEMO-3","fields":{"summary":"Other"}}},
  {"type":{"inward":"is blocked by","outward":"blocks"},"inwardIssue":{"key":"DEMO-4","fields":{"summary":"Back"}}}],
 "description":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Hello"},{"type":"hardBreak"},
   {"type":"mention","attrs":{"text":"@Bob"}}]},{"type":"bulletList","content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"one"}]}]}]}]},
 "comment":{"total":7,"comments":[{"author":{"displayName":"A"},"created":"2026-10-01T10:20:30.000+0000","body":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"c1"}]}]}}]}}}`

func TestMe(t *testing.T) {
	t.Parallel()
	c, f := setup(t, nil, nil)

	got, err := c.Me(t.Context())
	if err != nil || got != "Me <me@x> me1" {
		t.Fatalf("Me = %q, %v", got, err)
	}

	if _, err := c.Me(t.Context()); err != nil {
		t.Fatal(err)
	}

	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("me@x:tok"))
	if len(f.auths) != 1 || !f.auths[want] {
		t.Fatalf("auth headers = %v, want only %q", f.auths, want)
	}
}

func TestSearch(t *testing.T) {
	t.Parallel()

	result := `{"issues":[
 {"key":"DEMO-1","fields":{"summary":"mine","status":{"name":"To Do"},"assignee":{"accountId":"me1","displayName":"Me"},
  "priority":{"name":"High","id":"2"},"created":"2026-12-01T10:00:00.000+0300","updated":"2026-12-02T10:00:00.000+0000"}},
 {"key":"DEMO-2","fields":{"summary":"theirs","status":{"name":"To Do"},"assignee":{"accountId":"x","displayName":"X"}}},
 {"key":"OT-3","fields":{"summary":"foreign","status":{"name":"To Do"},"assignee":{"accountId":"me1","displayName":"Me"}}},
 {"key":"DEMO-4","fields":{"summary":"none","status":{"name":"To Do"}}},
 {"key":"DEMO-5","fields":{"summary":"in an epic","status":{"name":"To Do"},"assignee":{"accountId":"me1","displayName":"Me"},
  "priority":{"name":"Custom","id":"x"},"created":"yesterday","updated":"",
  "parent":{"key":"DEMO-9","fields":{"summary":"Epic one","issuetype":{"name":"Epic","hierarchyLevel":1}}}}},
 {"key":"DEMO-6","fields":{"summary":"a subtask","status":{"name":"To Do"},"assignee":{"accountId":"me1","displayName":"Me"},
  "parent":{"key":"DEMO-8","fields":{"summary":"Task","issuetype":{"name":"Task","hierarchyLevel":0}}}}}]}`
	c, f := setup(t, nil, func(string) string { return result })

	got, err := c.Search(t.Context(), "status = Done order  BY created DESC", 5)
	mine := func(key, summary, epic, title string) tasktracker.Task {
		return tasktracker.Task{Key: key, Status: "To Do", Summary: summary, Assignee: "Me", EpicKey: epic, EpicSummary: title}
	}

	first := mine("DEMO-1", "mine", "", "")
	first.Priority, first.PriorityID = "High", 2
	first.Created = time.Date(2026, 12, 1, 7, 0, 0, 0, time.UTC).Unix()
	first.Updated = time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC).Unix()

	broken := mine("DEMO-5", "in an epic", "DEMO-9", "Epic one")
	broken.Priority = "Custom"

	if err != nil || !slices.Equal(got, []tasktracker.Task{first, broken, mine("DEMO-6", "a subtask", "", "")}) {
		t.Fatalf("Search = %+v, %v", got, err)
	}

	if _, serr := c.Search(t.Context(), "  ", 5); serr != nil {
		t.Fatal(serr)
	}

	want := []string{
		"project = DEMO AND assignee = currentUser() AND (status = Done ) order  BY created DESC",
		"project = DEMO AND assignee = currentUser()",
	}
	if len(f.posts) != 2 || f.posts[0] != want[0] || f.posts[1] != want[1] {
		t.Fatalf("jql = %q, want %q", f.posts, want)
	}

	result = `{"issues":[
	 {"key":"DEMO-1","fields":{"assignee":{"accountId":"me1"}}},
	 {"key":"DEMO-2","fields":{"assignee":{"accountId":"x"},"reporter":{"accountId":"me1"}}},
	 {"key":"DEMO-3","fields":{"assignee":{"accountId":"x"},"reporter":{"accountId":"y"}}}]}`
	got, err = c.Lookup(t.Context(), []string{"DEMO-1", "DEMO-2", "DEMO-3", "OT-4"})

	foreign := map[string]bool{}
	for _, i := range got {
		foreign[i.Key] = i.Foreign
	}

	if err != nil || !maps.Equal(foreign, map[string]bool{"DEMO-1": false, "DEMO-2": false, "DEMO-3": true}) {
		t.Fatalf("Lookup = %+v, %v", got, err)
	}

	if q := f.posts[len(f.posts)-1]; q != "project = DEMO AND key in (DEMO-1,DEMO-2,DEMO-3)" {
		t.Fatalf("lookup jql = %q", q)
	}
}

func TestGet(t *testing.T) {
	t.Parallel()
	c, _ := setup(t, map[string]string{"DEMO-1": mineIssue}, nil)

	got, err := c.Text(t.Context(), "DEMO-1")
	if err != nil {
		t.Fatal(err)
	}

	want := `DEMO-1 [Task] To Do — Do it
` + c.cfg.Site + `/browse/DEMO-1
assignee: Me  reporter: Boss  priority: High
parent: DEMO-9 [Epic] Epic one
labels: a, b

## Description
Hello
@Bob
- one

## Subtasks
- DEMO-2 Done — Sub
## Links
- blocks DEMO-3 — Other
- is blocked by DEMO-4 — Back
## Comments (last 5 of 7)
### A 2026-10-01T10:20
c1

`
	if got != want {
		t.Fatalf("Text:\n%s\nwant:\n%s", got, want)
	}

	d, err := c.Get(t.Context(), "DEMO-1")
	if err != nil || d.Type != "Task" || d.Status != "To Do" || d.Parent != "DEMO-9" || d.ParentType != "Epic" || d.ParentSummary != "Epic one" {
		t.Fatalf("Get = %+v, %v", d, err)
	}
}

func TestGetGuards(t *testing.T) {
	t.Parallel()

	issues := map[string]string{
		"DEMO-5": `{"key":"DEMO-5","fields":{"project":{"key":"DEMO"},"assignee":{"accountId":"x"},"issuetype":{"hierarchyLevel":0}}}`,
		"DEMO-6": `{"key":"DEMO-6","fields":{"project":{"key":"DEMO"},"assignee":{"accountId":"x"},"issuetype":{"hierarchyLevel":1}}}`,
		"DEMO-7": `{"key":"DEMO-7","fields":{"project":{"key":"OT"},"assignee":{"accountId":"me1"},"issuetype":{"hierarchyLevel":0}}}`,
	}
	c, _ := setup(t, issues, func(jql string) string {
		if strings.Contains(jql, "DEMO-6") {
			return `{"issues":[{"key":"DEMO-60"}]}`
		}

		return `{"issues":[]}`
	})

	if _, err := c.Get(t.Context(), "OT-1"); !errors.Is(err, ErrKey) {
		t.Fatalf("foreign key: %v", err)
	}

	if _, err := c.Get(t.Context(), "DEMO-1x"); !errors.Is(err, ErrKey) {
		t.Fatalf("bad key: %v", err)
	}

	for _, k := range []string{"DEMO-5", "DEMO-7"} {
		if _, err := c.Get(t.Context(), k); !errors.Is(err, ErrNotMine) {
			t.Fatalf("%s: %v, want ErrNotMine", k, err)
		}
	}

	// An epic with a child of mine is readable; the guard passes and the full fetch is what fails here.
	if _, err := c.Get(t.Context(), "DEMO-6"); errors.Is(err, ErrNotMine) {
		t.Fatalf("epic with my child refused: %v", err)
	}
}

func TestStatus(t *testing.T) {
	t.Parallel()

	issues := map[string]string{
		"DEMO-5": `{"key":"DEMO-5","fields":{"status":{"name":"Finished"},"project":{"key":"DEMO"},"assignee":{"accountId":"x"}}}`,
		"DEMO-7": `{"key":"DEMO-7","fields":{"status":{"name":"Finished"},"project":{"key":"OT"}}}`,
	}
	c, _ := setup(t, issues, nil)

	if got, err := c.Status(t.Context(), "DEMO-5"); err != nil || got != "Finished" {
		t.Fatalf("foreign assignee: %q, %v", got, err)
	}

	for key, want := range map[string]error{"OT-1": ErrKey, "DEMO-1x": ErrKey, "DEMO-7": ErrNotMine} {
		if _, err := c.Status(t.Context(), key); !errors.Is(err, want) {
			t.Fatalf("%s: %v, want %v", key, err, want)
		}
	}
}

func TestEpic(t *testing.T) {
	t.Parallel()

	issues := map[string]string{
		"DEMO-1": `{"key":"DEMO-1","fields":{"summary":"Task","status":{"name":"To Do"},"project":{"key":"DEMO"},"issuetype":{"name":"Task","hierarchyLevel":0}}}`,
		"DEMO-9": `{"key":"DEMO-9","fields":{"summary":"Move core","status":{"name":"In Progress"},"project":{"key":"DEMO"},
 "issuetype":{"name":"Epic","hierarchyLevel":1},"assignee":{"accountId":"me1","displayName":"Me"}}}`,
	}
	children := `{"issues":[
 {"key":"DEMO-11","fields":{"summary":"mine","status":{"name":"In Progress"},"assignee":{"accountId":"me1","displayName":"Me"}}},
 {"key":"DEMO-12","fields":{"summary":"theirs","status":{"name":"To Do"},"assignee":{"accountId":"x","displayName":"Ann"},
  "issuelinks":[{"type":{"name":"Relates","inward":"relates to"},"inwardIssue":{"key":"DEMO-30","fields":{"status":{"name":"To Do"}}}},
   {"type":{"name":"Blocks","inward":"is blocked by"},"outwardIssue":{"key":"DEMO-13","fields":{"status":{"name":"To Do"}}}}]}},
 {"key":"DEMO-13","fields":{"summary":"nobody's","status":{"name":"To Do"},
  "issuelinks":[{"type":{"name":"Blocks","inward":"is blocked by"},"inwardIssue":{"key":"DEMO-12","fields":{"summary":"theirs","status":{"name":"To Do"}}}}]}}]}`
	c, f := setup(t, issues, func(string) string { return children })

	if _, err := c.Epic(t.Context(), "DEMO-1"); !errors.Is(err, tasktracker.ErrNotEpic) || len(f.posts) != 0 {
		t.Fatalf("task: %v, searches %q", err, f.posts)
	}

	e, err := c.Epic(t.Context(), "DEMO-9")
	if err != nil {
		t.Fatal(err)
	}

	if len(f.posts) != 1 || strings.Contains(f.posts[0], "assignee") || !strings.Contains(f.posts[0], "parent = DEMO-9") {
		t.Fatalf("jql = %q", f.posts)
	}

	want := []tasktracker.Child{
		{Key: "DEMO-11", Status: "In Progress", Summary: "mine", Assignee: "Me", Mine: true},
		{Key: "DEMO-12", Status: "To Do", Summary: "theirs", Assignee: "Ann"},
		{
			Key: "DEMO-13", Status: "To Do", Summary: "nobody's",
			Blockers: []tasktracker.Task{{Key: "DEMO-12", Status: "To Do", Summary: "theirs"}},
		},
	}
	if e.Key != "DEMO-9" || e.Type != "Epic" || e.Status != "In Progress" || e.Foreign || !reflect.DeepEqual(e.Children, want) {
		t.Fatalf("Epic = %+v", e)
	}

	for people, foreign := range map[string]bool{
		`"assignee":{"accountId":"x"},"reporter":{"accountId":"me1"}`: false,
		`"assignee":{"accountId":"x"},"reporter":{"accountId":"y"}`:   true,
	} {
		f.issues["DEMO-9"] = `{"key":"DEMO-9","fields":{"project":{"key":"DEMO"},"issuetype":{"name":"Epic","hierarchyLevel":1},` + people + `}}`

		if e, err := c.Epic(t.Context(), "DEMO-9"); err != nil || e.Foreign != foreign {
			t.Errorf("%s: %+v, %v", people, e, err)
		}
	}
}

func TestTransition(t *testing.T) {
	t.Parallel()

	issues := map[string]string{
		"DEMO-1": `{"key":"DEMO-1","fields":{"project":{"key":"DEMO"},"assignee":{"accountId":"x"},"reporter":{"accountId":"me1"}}}`,
		"DEMO-2": `{"key":"DEMO-2","fields":{"project":{"key":"DEMO"},"assignee":{"accountId":"x"},"reporter":{"accountId":"y"}}}`,
		"DEMO-3": `{"key":"DEMO-3","fields":{"project":{"key":"OT"},"assignee":{"accountId":"me1"}}}`,
	}
	c, f := setup(t, issues, nil)

	if err := c.Transition(t.Context(), "DEMO-1", "in progress"); err != nil {
		t.Fatal(err)
	}

	if err := c.Transition(t.Context(), "DEMO-1", "FINISH"); err != nil {
		t.Fatal(err)
	}

	if len(f.posts) != 2 || !strings.HasPrefix(f.posts[0], "/issue/DEMO-1/transitions ") || !strings.Contains(f.posts[0], `"11"`) || !strings.Contains(f.posts[1], `"31"`) {
		t.Fatalf("posts = %q", f.posts)
	}

	for _, tc := range []struct {
		key, to string
		want    error
	}{
		{"DEMO-1", "Nope", ErrNoMove},
		{"DEMO-2", "Start", ErrNotMine},
		{"DEMO-3", "Start", ErrNotMine},
		{"OT-1", "Start", ErrKey},
	} {
		if err := c.Transition(t.Context(), tc.key, tc.to); !errors.Is(err, tc.want) {
			t.Fatalf("%s %s: %v, want %v", tc.key, tc.to, err, tc.want)
		}
	}
}

func TestConfig(t *testing.T) {
	t.Parallel()

	c := New(&Config{Site: "https://s.test/", Project: "DEMO"})
	if _, err := c.Me(t.Context()); !errors.Is(err, ErrConfig) {
		t.Fatalf("no commands: %v", err)
	}

	if got := (&Client{cfg: Config{Site: "https://s.test/"}}).base(); got != "https://s.test/rest/api/3" {
		t.Fatalf("site base = %q", got)
	}

	if got := (&Client{cfg: Config{Site: "https://s.test", CloudID: "abc"}}).base(); got != "https://api.atlassian.com/ex/jira/abc/rest/api/3" {
		t.Fatalf("cloud base = %q", got)
	}
}

func TestAnswerHoldsNoSecrets(t *testing.T) {
	t.Parallel()

	const email, token = "cmd-mail@secret.test", "tok-s3cret"

	failing := New(&Config{
		Site: "https://jira.test", Project: "DEMO", EmailCmd: []string{"echo", email},
		TokenCmd: []string{"sh", "-c", "echo " + token + "; echo " + token + " >&2; exit 1"},
	})

	status := func(code int) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, `{"errorMessages":["nope"]}`, code)
		})
	}

	cfg := &Config{Site: "https://jira.test", Project: "DEMO", EmailCmd: []string{"echo", email}, TokenCmd: []string{"echo", token}}
	issues := map[string]string{"DEMO-1": mineIssue}
	ok := &fake{issues: issues, search: func(string) string { return `{"issues":[]}` }, auths: map[string]bool{}}

	for name, c := range map[string]*Client{
		"ok":              NewWithHTTP(cfg, &http.Client{Transport: handlerTransport{ok}}),
		"401":             NewWithHTTP(cfg, &http.Client{Transport: handlerTransport{status(http.StatusUnauthorized)}}),
		"500":             NewWithHTTP(cfg, &http.Client{Transport: handlerTransport{status(http.StatusInternalServerError)}}),
		"token_cmd fails": failing,
	} {
		for _, r := range []tasktracker.Request{
			{Op: tasktracker.OpMe}, {Op: tasktracker.OpGet, Key: "DEMO-1"}, {Op: tasktracker.OpGet, Key: "OT-1"},
			{Op: tasktracker.OpGet, Key: "DEMO-5"}, {Op: tasktracker.OpTransitions, Key: "DEMO-1"},
			{Op: tasktracker.OpSearch, JQL: "status = Done", Max: 5},
		} {
			out, err := tasktracker.Answer(t.Context(), c, r)

			got := out
			if err != nil {
				got += err.Error()
			}

			for _, secret := range []string{token, email, "Basic ", "Authorization"} {
				if strings.Contains(got, secret) {
					t.Errorf("%s %+v: answer %q holds %q", name, r, got, secret)
				}
			}
		}
	}
}

func TestSecretTimeout(t *testing.T) {
	t.Parallel()

	c := New(&Config{})
	c.secretTimeout = 100 * time.Millisecond

	_, err := c.secret(t.Context(), "email_cmd", []string{"sleep", "5"})
	if err == nil || !strings.Contains(err.Error(), "jira email_cmd: no answer in 100ms") {
		t.Fatalf("err = %v", err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()

	_, err = c.secret(ctx, "email_cmd", []string{"sleep", "5"})
	if err == nil || strings.Contains(err.Error(), "no answer") {
		t.Fatalf("caller deadline: err = %v", err)
	}
}

func TestSecretNotInErrors(t *testing.T) {
	t.Parallel()

	c := New(&Config{Site: "https://s.test", Project: "DEMO", EmailCmd: []string{"echo", "e"}, TokenCmd: []string{"sh", "-c", "echo SECRET-TOKEN >&2; exit 1"}})

	_, err := c.Me(t.Context())
	if err == nil || strings.Contains(err.Error(), "SECRET-TOKEN") {
		t.Fatalf("err = %v", err)
	}
}

// handoverPipe is the read end of a pipe holding content, its write end closed; TakeHandover owns it.
func handoverPipe(t *testing.T, content string) int {
	t.Helper()

	p := make([]int, 2)
	if err := unix.Pipe(p); err != nil {
		t.Fatal(err)
	}

	if content != "" {
		if _, err := unix.Write(p[1], []byte(content)); err != nil {
			t.Fatal(err)
		}
	}

	_ = unix.Close(p[1])

	return p[0]
}

// markerClient is setup with credential commands that leave a marker file in dir.
func markerClient(t *testing.T, dir string) (*Client, *fake) {
	t.Helper()

	c, f := setup(t, nil, nil)
	c.cfg.EmailCmd = []string{"sh", "-c", "touch '" + filepath.Join(dir, "email-ran") + "'; echo me@x"}
	c.cfg.TokenCmd = []string{"sh", "-c", "touch '" + filepath.Join(dir, "token-ran") + "'; echo tok"}

	return c, f
}

func ranCmds(dir string) bool {
	for _, m := range []string{"email-ran", "token-ran"} {
		if _, err := os.Stat(filepath.Join(dir, m)); err == nil {
			return true
		}
	}

	return false
}

func fdClosed(t *testing.T, fd int) {
	t.Helper()

	if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); !errors.Is(err, unix.EBADF) {
		t.Fatalf("fd %d after TakeHandover: F_GETFD err = %v, want EBADF", fd, err)
	}
}

func TestTakeHandoverSeedsClient(t *testing.T) {
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte("me@x:handed"))
	fd := handoverPipe(t, auth)
	t.Setenv(HandoverEnv, strconv.Itoa(fd))

	handed := TakeHandover()

	fdClosed(t, fd)

	if v, ok := os.LookupEnv(HandoverEnv); ok {
		t.Fatalf("%s still set: %q", HandoverEnv, v)
	}

	dir := t.TempDir()
	c, f := markerClient(t, dir)
	c.SetAuth(handed)

	if _, err := c.Me(t.Context()); err != nil {
		t.Fatal(err)
	}

	if ranCmds(dir) {
		t.Fatal("email_cmd or token_cmd ran after the handover")
	}

	if len(f.auths) != 1 || !f.auths[auth] || c.Auth() != auth {
		t.Fatalf("auth headers = %v, want only %q", f.auths, auth)
	}
}

func TestTakeHandoverChildEnvClean(t *testing.T) {
	const token = "SECRET-HANDOVER-TOKEN"

	fd := handoverPipe(t, "Basic "+token)
	t.Setenv(HandoverEnv, strconv.Itoa(fd))

	handed := TakeHandover()

	fdClosed(t, fd)

	work := t.TempDir()

	cmd := exec.CommandContext(t.Context(), "sh", "-c", "env > child.env")
	cmd.Dir = work

	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("child: %v\n%s", err, out)
	}

	env, err := os.ReadFile(filepath.Join(work, "child.env"))
	if err != nil {
		t.Fatal(err)
	}

	if strings.Contains(string(env), token) || strings.Contains(string(env), HandoverEnv) {
		t.Fatalf("child env holds the handover:\n%s", env)
	}

	noFileHolds(t, work, token)

	if handed != "Basic "+token {
		t.Fatalf("TakeHandover = %q", handed)
	}
}

func noFileHolds(t *testing.T, dir, secret string) {
	t.Helper()

	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}

		b, err := os.ReadFile(path) //nolint:gosec // under the test's own temp dir
		if err == nil && strings.Contains(string(b), secret) {
			t.Errorf("%s holds the secret", path)
		}

		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestTakeHandoverBadFd(t *testing.T) {
	empty := handoverPipe(t, "")
	closed := handoverPipe(t, "Basic x")
	_ = unix.Close(closed)

	cases := map[string]string{
		"word":   "x",
		"stdin":  "0",
		"closed": strconv.Itoa(closed),
		"empty":  strconv.Itoa(empty),
	}

	for name, v := range cases {
		t.Run(name, func(t *testing.T) {
			t.Setenv(HandoverEnv, v)

			if a := TakeHandover(); a != "" {
				t.Fatalf("TakeHandover = %q", a)
			}

			if _, ok := os.LookupEnv(HandoverEnv); ok {
				t.Fatalf("%s still set", HandoverEnv)
			}

			dir := t.TempDir()
			c, _ := markerClient(t, dir)

			if _, err := c.Me(t.Context()); err != nil {
				t.Fatal(err)
			}

			if !ranCmds(dir) {
				t.Fatal("the client did not fall back to email_cmd and token_cmd")
			}
		})
	}
}
