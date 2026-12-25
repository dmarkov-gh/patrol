package cli

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/jira"
	"patrol/internal/lang"
	"patrol/internal/sock"
	"patrol/internal/tasktracker"
	"patrol/internal/tasktracker/trackertest"
)

// patrolJira is the warm client of a running patrol, over a fake Jira: DEMO-1 is mine, DEMO-2 another's.
func patrolJira() *jira.Client {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/rest/api/3")

		switch path {
		case "/myself":
			_, _ = io.WriteString(w, `{"accountId":"me1","displayName":"Me","emailAddress":"me@x"}`)
		case "/search/jql":
			_, _ = io.WriteString(w, `{"issues":[{"key":"DEMO-1","fields":{"summary":"Do\tit","status":{"name":"To Do"},
 "assignee":{"accountId":"me1","displayName":"Me"}}}]}`)
		case "/issue/DEMO-1/transitions":
			_, _ = io.WriteString(w, `{"transitions":[{"id":"11","name":"Start","to":{"name":"In Progress"}}]}`)
		case "/issue/DEMO-1":
			_, _ = io.WriteString(w, `{"key":"DEMO-1","fields":{"summary":"Do it","status":{"name":"To Do"},"project":{"key":"DEMO"},
 "issuetype":{"name":"Task","hierarchyLevel":0},"assignee":{"accountId":"me1","displayName":"Me"}}}`)
		case "/issue/DEMO-2":
			_, _ = io.WriteString(w, `{"key":"DEMO-2","fields":{"project":{"key":"DEMO"},"issuetype":{"hierarchyLevel":0},
 "assignee":{"accountId":"other"}}}`)
		default:
			http.NotFound(w, r)
		}
	})

	return jira.NewWithHTTP(&jira.Config{Site: "https://jira.test", Project: "DEMO", EmailCmd: []string{"echo", "e"}, TokenCmd: []string{"echo", "t"}},
		&http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)

			return w.Result(), nil
		})})
}

// runningPatrol serves c as a running patrol would, where k looks for it, until the test ends.
func runningPatrol(t *testing.T, k *Ctx, c *jira.Client) {
	t.Helper()

	n := trackertest.New()
	k.wire = sock.Wire{Listen: n.Listen, Dial: n.Dial}
	path := filepath.Join(t.TempDir(), "jira.sock")
	k.jiraSocket = socketAt(path)

	wire, done := k.wire, make(chan error, 1)

	go func() { done <- tasktracker.Serve(t.Context(), wire, path, c, 0) }()

	t.Cleanup(func() {
		if err := <-done; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
}

func TestJiraSearchMaxBounds(t *testing.T) {
	t.Parallel()

	for _, n := range []int{0, tasktracker.MaxSearch + 1} {
		var ec exitError

		if err := (&JiraSearch{Max: n}).Run(&Ctx{Context: t.Context()}); !errors.As(err, &ec) || ec.code != exitUsage {
			t.Errorf("search max %d: %v, want exit %d", n, err, exitUsage)
		}
	}
}

func noCredentialRuns(t *testing.T, k *Ctx, markers []string) {
	t.Helper()

	if k.app != nil {
		t.Error("the CLI built its own client")
	}

	for _, m := range markers {
		if _, err := os.Stat(m); err == nil {
			t.Errorf("a credential command ran: %s", m)
		}
	}
}

func TestJiraCmdUsesRunningPatrol(t *testing.T) { //nolint:paralleltest // captureStdout swaps os.Stdout
	k, markers := jiraConfigCtx(t, "https://jira.invalid")
	served := patrolJira()
	runningPatrol(t, k, served)

	t.Cleanup(func() { noCredentialRuns(t, k, markers) })

	for _, c := range []struct {
		cmd interface{ Run(k *Ctx) error }
		r   tasktracker.Request
	}{
		{&JiraMe{}, tasktracker.Request{Op: tasktracker.OpMe}},
		{&JiraGet{Key: "DEMO-1"}, tasktracker.Request{Op: tasktracker.OpGet, Key: "DEMO-1"}},
		{&JiraSearch{JQL: "status = Done", Max: 20}, tasktracker.Request{Op: tasktracker.OpSearch, JQL: "status = Done", Max: 20}},
		{&JiraTransitions{Key: "DEMO-1"}, tasktracker.Request{Op: tasktracker.OpTransitions, Key: "DEMO-1"}},
	} {
		want, err := tasktracker.Answer(t.Context(), served, c.r)
		if err != nil || want == "" {
			t.Fatalf("Answer %+v = %q, %v", c.r, want, err)
		}

		var runErr error

		got := captureStdout(t, func() { runErr = c.cmd.Run(k) })
		if runErr != nil || got != want {
			t.Errorf("%s: %q, %v; want %q", c.r.Op, got, runErr, want)
		}
	}

	for key, want := range map[string]int{"OT-1": exitUsage, "DEMO-2": exitNotMine} {
		var ec exitError

		if err := (&JiraGet{Key: key}).Run(k); !errors.As(err, &ec) || ec.code != want {
			t.Errorf("get %s: %v, want exit %d", key, err, want)
		}
	}
}

func TestJiraText(t *testing.T) {
	t.Parallel()

	for _, c := range []struct{ in, want string }{
		{`{"tool_name":"mcp__x__jira_add_comment","tool_input":{"issueKey":"B-1","body":"hi"}}`, "commented on B-1"},
		{`{"tool_name":"mcp__x__jira_transition_to_status","tool_input":{"issueKey":"B-1","status":"To Do"}}`, "moved B-1 to To Do"},
		{`{"tool_name":"mcp__x__jira_update_issue","tool_input":{"issueKey":"B-1","descriptionMarkdown":"d"}}`,
			"rewrote the description of B-1"},
		{`{"tool_name":"mcp__x__jira_assign_issue","tool_input":{"issueKey":"B-1","accountId":""}}`, "unassigned B-1"},
		{`{"tool_name":"mcp__x__jira_create_issue","tool_input":{"project":"B","fields":{"summary":"Fix it"}}}`,
			"created an issue in B: Fix it"},
		{`{"tool_name":"mcp__x__jira_get_issue","tool_input":{"issueKey":"B-1"}}`, ""},
		{`{"tool_name":"Bash"}`, ""},
	} {
		var in jiraHookInput
		if err := json.Unmarshal([]byte(c.in), &in); err != nil {
			t.Fatal(err)
		}

		if got := jiraText(&in); got != c.want {
			t.Errorf("%s: %q, want %q", c.in, got, c.want)
		}
	}

	bad := `{"hook_event_name":"PreToolUse","tool_name":"mcp__x__jira_update_issue","tool_input":{"issueKey":"B-1","descriptionMarkdown":"Зачем:\nтекст"}}`
	for in, refused := range map[string]bool{
		bad: true,
		strings.Replace(bad, `\nтекст`, `\nтекст\nЗатронет:\n- [r](https://git.test/r)`, 1): false,
		strings.Replace(bad, "descriptionMarkdown", "comment", 1):                           false,
	} {
		var hi jiraHookInput
		if err := json.Unmarshal([]byte(in), &hi); err != nil {
			t.Fatal(err)
		}

		var ec exitError

		if err := jiraRefusal(&hi, (&lang.Config{Team: "Russian"}).JiraBlocks()); errors.As(err, &ec) != refused || (refused && ec.code != exitUsage) {
			t.Errorf("%s: refusal %v, want %v", in, err, refused)
		}
	}
}

func TestJiraDescFault(t *testing.T) {
	t.Parallel()

	const (
		link = "Затронет:\n- [repo](https://git.test/repo)\n"
		ru   = "Russian"
	)

	for _, c := range []struct{ name, team, desc, want string }{
		{"valid", ru, "Зачем:\nАлерт шумит.\n```\nerr 499\n```\nЧто сделать:\n- Поднять порог\n  - в проде\nСверх задачи:\n- Убрал дубль\n" + link, ""},
		{"markup", ru, "**Зачем:**\nАлерт шумит.\n\n**Затронет:**\n- https://git.test/repo\n", ""},
		{"no why", ru, "Что сделать:\n- a\n" + link, "required"},
		{"no touch", ru, "Зачем:\nтекст\n", "required"},
		{"unknown block", ru, "Зачем:\nтекст\nИстория:\n- было\n" + link, "not allowed"},
		{"heading", ru, "Зачем:\nтекст\n## Критерии\n- ok\n" + link, "not allowed"},
		{"order", ru, "Зачем:\nтекст\nСверх задачи:\n- a\nЧто сделать:\n- b\n" + link, "out of order"},
		{"text first", ru, "текст\n" + link, "starts with"},
		{"code outside why", ru, "Зачем:\nтекст\nЧто сделать:\n```\nx\n```\n" + link, "code block"},
		{"item not a link", ru, "Зачем:\nтекст\nЗатронет:\n- repo\n", "one repo link"},
		{"two links", ru, "Зачем:\nтекст\nЗатронет:\n- [a](https://x.test/a) [b](https://x.test/b)\n", "one repo link"},
		{"paragraph", ru, "Зачем:\nтекст\nЧто сделать:\n- Поднять порог\n  Причина в механизме, который описан тут.\n" + link, "paragraph"},
		{"retold why", ru, "Зачем:\nАлерт шумит.\nЧто сделать:\n- Алерт шумит\n" + link, "retells"},
		{"english", "", "Why:\nThe alert is noisy.\nTo do:\n- Raise the threshold\nBeyond the task:\n- Dropped a duplicate\nAffects:\n- https://git.test/repo\n", ""},
		{"russian headings, english team", "", "Зачем:\nтекст\n" + link, "the blocks are Why, To do, Beyond the task, Affects"},
	} {
		got := jiraDescFault(c.desc, (&lang.Config{Team: c.team}).JiraBlocks())
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
