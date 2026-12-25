// Package jira reads the user's own issues of one Jira Cloud project and moves them along their workflow.
package jira

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"patrol/internal/proc"
	secretcmd "patrol/internal/secret"
	"patrol/internal/tasktracker"
)

var _ tasktracker.Tracker = (*Client)(nil)

type (
	// Config is the jira section; the credential commands are argv lists run without a shell.
	Config struct {
		Site     string               `yaml:"site"      doc:"the Jira site URL; site, project and both commands are needed for Jira"`
		CloudID  string               `yaml:"cloud_id"  doc:"the Atlassian cloud id, when the site needs one"`
		Project  string               `yaml:"project"   doc:"the project key tasks are read from"`
		EmailCmd []string             `yaml:"email_cmd" doc:"argv printing the account email, run without a shell"`
		TokenCmd []string             `yaml:"token_cmd" doc:"argv printing the API token, run without a shell"`
		Statuses tasktracker.Statuses `yaml:"statuses"  doc:"the workflow statuses patrol moves a task between"`
		OpenJQL  string               `yaml:"open_jql"  doc:"JQL selecting the issues the task list shows"`
		Timeout  time.Duration        `yaml:"timeout"   doc:"how long one Jira request may take"`
	}

	Client struct {
		cfg  Config
		http *http.Client
		// auth is the Basic header value, read lazily; a 401 drops it so a rotated token is read again.
		mu   sync.Mutex
		auth string
		me   *person
		// secretTimeout bounds one credential command; zero: timeout.
		secretTimeout time.Duration
	}

	//nolint:tagliatelle // Jira wire format
	person struct {
		AccountID   string `json:"accountId"`
		DisplayName string `json:"displayName"`
		Email       string `json:"emailAddress"`
	}

	named struct {
		Name string `json:"name"`
	}

	priorityRef struct {
		Name string `json:"name"`
		ID   string `json:"id"`
	}

	//nolint:tagliatelle // Jira wire format
	issueType struct {
		Name           string `json:"name"`
		HierarchyLevel int    `json:"hierarchyLevel"`
	}

	fields struct {
		Summary   string `json:"summary"`
		Status    named  `json:"status"`
		Assignee  *person
		Reporter  *person
		Priority  *priorityRef
		Created   string `json:"created"`
		Updated   string `json:"updated"`
		Labels    []string
		Project   struct{ Key string }
		IssueType issueType `json:"issuetype"`
		Parent    *struct {
			Key    string
			Fields struct {
				Summary   string
				IssueType issueType `json:"issuetype"`
			}
		}
		Subtasks   []linked
		IssueLinks []link `json:"issuelinks"`
		Comment    struct {
			Total    int
			Comments []struct {
				Author  person
				Created string
				Body    adf
			}
		}
		Description adf
	}

	linked struct {
		Key    string
		Fields struct {
			Summary string
			Status  named
		}
	}

	//nolint:tagliatelle // Jira wire format
	link struct {
		Type         struct{ Name, Inward, Outward string }
		OutwardIssue *linked `json:"outwardIssue"`
		InwardIssue  *linked `json:"inwardIssue"`
	}

	raw struct {
		Key    string
		Fields fields
	}

	adf struct {
		Type  string `json:"type"`
		Text  string `json:"text"`
		Attrs struct {
			Text string `json:"text"`
		} `json:"attrs"`
		Content []adf `json:"content"`
	}
)

const (
	timeout      = 30 * time.Second
	maxBody      = 16 << 20
	maxErrMsg    = 300
	lastComments = 5
	createdLen   = 16
	pathParts    = 2
	gateway      = "https://api.atlassian.com/ex/jira/"
	epicChildren = 100
	blocks       = "Blocks"
)

func taskFields(more ...string) []string {
	return append([]string{"summary", "status", "assignee"}, more...)
}

// Defaults fills the unset statuses and JQL with Jira's stock workflow names.
func (c *Config) Defaults() {
	c.Statuses.Defaults()

	c.OpenJQL = cmp.Or(c.OpenJQL, "statusCategory != Done")
	c.Timeout = cmp.Or(c.Timeout, timeout)
}

func (c *Config) Initialize() error {
	c.Defaults()

	return nil
}

// Settings is what the core reads of the section.
func (c *Config) Settings() tasktracker.Settings {
	return tasktracker.Settings{Site: c.Site, OpenQuery: c.OpenJQL, Statuses: c.Statuses, Timeout: c.Timeout}
}

var (
	ErrConfig  = tasktracker.ErrConfig
	ErrKey     = tasktracker.ErrKey
	ErrNotMine = tasktracker.ErrNotMine
	ErrNoMove  = tasktracker.ErrNoMove
	ErrAPI     = errors.New("jira api")

	errNoAnswer = errors.New("no answer")

	order = regexp.MustCompile(`(?is)^(.*)(order\s+by.*)$`)
)

func New(cfg *Config) *Client {
	return NewWithHTTP(cfg, &http.Client{Timeout: cmp.Or(cfg.Timeout, timeout)})
}

// NewWithHTTP is New over a given HTTP client.
func NewWithHTTP(cfg *Config, h *http.Client) *Client {
	return &Client{cfg: *cfg, http: h}
}

// Auth is the cached Basic header value, "" before the first read.
func (c *Client) Auth() string {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.auth
}

// SetAuth seeds the cached Basic header value, so the credential commands do not run.
func (c *Client) SetAuth(auth string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.auth = auth
}

// HandoverEnv names the fd of a pipe holding the auth a reloading patrol hands to the process it execs.
const HandoverEnv = "PATROL_JIRA_AUTH_FD"

const handoverCap = 4 << 10

// TakeHandover reads and closes the handover fd, unsets HandoverEnv and returns the auth; it must run before any child
// is spawned, which would inherit the fd. A missing, bad or empty fd gives "".
func TakeHandover() string {
	v, ok := os.LookupEnv(HandoverEnv)
	if !ok {
		return ""
	}

	_ = os.Unsetenv(HandoverEnv)

	fd, err := strconv.Atoi(v)
	if err != nil || fd <= int(os.Stderr.Fd()) {
		return ""
	}

	f := os.NewFile(uintptr(fd), "jira-handover")
	if f == nil {
		return ""
	}

	defer f.Close()

	// Only a pipe: a stray number could name a terminal or a file this process opened.
	if fi, serr := f.Stat(); serr != nil || fi.Mode()&os.ModeNamedPipe == 0 {
		return ""
	}

	b, err := io.ReadAll(io.LimitReader(f, handoverCap))
	if err != nil {
		return ""
	}

	return strings.TrimSpace(string(b))
}

// Me is `Name <email> accountId`.
func (c *Client) Me(ctx context.Context) (string, error) {
	p, err := c.myself(ctx)
	if err != nil {
		return "", err
	}

	return fmt.Sprintf("%s <%s> %s", p.DisplayName, orDash(p.Email), p.AccountID), nil
}

// Search is my issues of the project matching jql; a trailing ORDER BY stays outside the added conditions.
func (c *Client) Search(ctx context.Context, jql string, limit int) ([]tasktracker.Task, error) {
	if err := c.check(); err != nil {
		return nil, err
	}

	tail := ""
	if m := order.FindStringSubmatch(jql); m != nil {
		jql, tail = m[1], " "+m[2]
	}

	q := "project = " + c.cfg.Project + " AND assignee = currentUser()"
	if strings.TrimSpace(jql) != "" {
		q += " AND (" + jql + ")"
	}

	me, err := c.myself(ctx)
	if err != nil {
		return nil, err
	}

	found, err := c.search(ctx, q+tail, limit, taskFields(listFields()...))
	if err != nil {
		return nil, err
	}

	var issues []tasktracker.Task

	for i := range found {
		f := &found[i]
		if f.Fields.Assignee == nil || f.Fields.Assignee.AccountID != me.AccountID || !strings.HasPrefix(f.Key, c.cfg.Project+"-") {
			continue
		}

		issues = append(issues, listed(f))
	}

	return issues, nil
}

// Lookup is the project's issues among the keys, whoever they are assigned to; other keys are skipped.
func (c *Client) Lookup(ctx context.Context, keys []string) ([]tasktracker.Task, error) {
	if err := c.check(); err != nil {
		return nil, err
	}

	keys = slices.DeleteFunc(slices.Clone(keys), func(k string) bool { return c.requireKey(k) != nil })
	if len(keys) == 0 {
		return nil, nil
	}

	me, err := c.myself(ctx)
	if err != nil {
		return nil, err
	}

	found, err := c.search(ctx, "project = "+c.cfg.Project+" AND key in ("+strings.Join(keys, ",")+")", len(keys),
		taskFields(append(listFields(), "reporter")...))
	if err != nil {
		return nil, err
	}

	var issues []tasktracker.Task

	for i := range found {
		f := &found[i]
		if !strings.HasPrefix(f.Key, c.cfg.Project+"-") {
			continue
		}

		issue := listed(f)
		issue.Foreign = !owns(f, me.AccountID)
		issues = append(issues, issue)
	}

	return issues, nil
}

func listFields() []string { return []string{"parent", "priority", "created", "updated"} }

func listed(f *raw) tasktracker.Task {
	issue := tasktracker.Task{
		Key: f.Key, Status: f.Fields.Status.Name, Summary: f.Fields.Summary, Assignee: name(f.Fields.Assignee),
		Created: parseJiraTime(f.Fields.Created), Updated: parseJiraTime(f.Fields.Updated),
	}
	if p := f.Fields.Priority; p != nil {
		issue.Priority = p.Name
		issue.PriorityID, _ = strconv.Atoi(p.ID)
	}

	if p := f.Fields.Parent; p != nil && p.Fields.IssueType.HierarchyLevel >= 1 {
		issue.EpicKey, issue.EpicSummary = p.Key, p.Fields.Summary
	}

	return issue
}

// owns: the account is the assignee or the reporter.
func owns(r *raw, account string) bool {
	return slices.ContainsFunc([]*person{r.Fields.Assignee, r.Fields.Reporter},
		func(p *person) bool { return p != nil && p.AccountID == account })
}

// parseJiraTime is a Jira timestamp in unix seconds; an empty or malformed one is 0.
func parseJiraTime(s string) int64 {
	t, err := time.Parse("2006-01-02T15:04:05.000-0700", s)
	if err != nil {
		return 0
	}

	return t.Unix()
}

// Type is the issue type name of an issue of mine, and whether it sits above the standard level, as an epic does.
func (c *Client) Type(ctx context.Context, key string) (name string, epic bool, err error) {
	if cerr := c.check(); cerr != nil {
		return "", false, cerr
	}

	if rerr := c.readable(ctx, key); rerr != nil {
		return "", false, rerr
	}

	r, err := c.issue(ctx, key, "issuetype")
	if err != nil {
		return "", false, err
	}

	return r.Fields.IssueType.Name, r.Fields.IssueType.HierarchyLevel >= 1, nil
}

func (c *Client) Get(ctx context.Context, key string) (*tasktracker.Detail, error) {
	r, err := c.full(ctx, key)
	if err != nil {
		return nil, err
	}

	f := &r.Fields
	d := &tasktracker.Detail{Type: f.IssueType.Name}
	d.Key, d.Status, d.Summary = r.Key, f.Status.Name, f.Summary

	if f.Assignee != nil {
		d.Assignee = f.Assignee.DisplayName
	}

	if p := f.Parent; p != nil {
		d.Parent, d.ParentType, d.ParentSummary = p.Key, p.Fields.IssueType.Name, p.Fields.Summary
		d.ParentEpic = p.Fields.IssueType.HierarchyLevel >= 1
	}

	return d, nil
}

// Status is the status name of a project issue; unlike Get it does not require the issue to be mine.
func (c *Client) Status(ctx context.Context, key string) (string, error) {
	if err := c.check(); err != nil {
		return "", err
	}

	if err := c.requireKey(key); err != nil {
		return "", err
	}

	r, err := c.issue(ctx, key, "status,project")
	if err != nil {
		return "", err
	}

	if err := c.requireProject(r, key); err != nil {
		return "", err
	}

	return r.Fields.Status.Name, nil
}

// Epic reads an epic of the project and every child, whoever it is assigned to; it writes nothing.
func (c *Client) Epic(ctx context.Context, key string) (*tasktracker.Epic, error) {
	if err := c.check(); err != nil {
		return nil, err
	}

	if err := c.requireKey(key); err != nil {
		return nil, err
	}

	r, err := c.issue(ctx, key, "summary,status,issuetype,assignee,reporter,project")
	if err != nil {
		return nil, err
	}

	if perr := c.requireProject(r, key); perr != nil {
		return nil, perr
	}

	if r.Fields.IssueType.HierarchyLevel < 1 {
		return nil, fmt.Errorf("%w: %s is a %s", tasktracker.ErrNotEpic, key, r.Fields.IssueType.Name)
	}

	me, err := c.myself(ctx)
	if err != nil {
		return nil, err
	}

	found, err := c.search(ctx, "project = "+c.cfg.Project+" AND parent = "+key+" ORDER BY rank", epicChildren,
		taskFields("issuelinks"))
	if err != nil {
		return nil, err
	}

	e := &tasktracker.Epic{Type: r.Fields.IssueType.Name}
	e.Key, e.Status, e.Summary, e.Assignee = r.Key, r.Fields.Status.Name, r.Fields.Summary, assignee(r.Fields.Assignee)
	e.Foreign = !owns(r, me.AccountID)

	for i := range found {
		e.Children = append(e.Children, child(&found[i], me.AccountID))
	}

	return e, nil
}

func child(f *raw, me string) tasktracker.Child {
	ch := tasktracker.Child{Mine: f.Fields.Assignee != nil && f.Fields.Assignee.AccountID == me}
	ch.Key, ch.Status, ch.Summary, ch.Assignee = f.Key, f.Fields.Status.Name, f.Fields.Summary, assignee(f.Fields.Assignee)

	for _, l := range f.Fields.IssueLinks {
		if l.Type.Name == blocks && l.InwardIssue != nil {
			ch.Blockers = append(ch.Blockers, tasktracker.Task{
				Key: l.InwardIssue.Key, Status: l.InwardIssue.Fields.Status.Name, Summary: l.InwardIssue.Fields.Summary,
			})
		}
	}

	return ch
}

func assignee(p *person) string {
	if p == nil {
		return ""
	}

	return p.DisplayName
}

// Text is the issue as lines: head, link, people, parent, labels, description, subtasks, links, last five comments.
func (c *Client) Text(ctx context.Context, key string) (string, error) {
	r, err := c.full(ctx, key)
	if err != nil {
		return "", err
	}

	f := &r.Fields

	var b strings.Builder

	line := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }

	line("%s [%s] %s — %s", r.Key, f.IssueType.Name, f.Status.Name, f.Summary)
	line("%s/browse/%s", strings.TrimRight(c.cfg.Site, "/"), r.Key)
	line("assignee: %s  reporter: %s  priority: %s", name(f.Assignee), name(f.Reporter), priority(f.Priority))

	if p := f.Parent; p != nil {
		line("parent: %s [%s] %s", p.Key, p.Fields.IssueType.Name, p.Fields.Summary)
	}

	if len(f.Labels) > 0 {
		line("labels: %s", strings.Join(f.Labels, ", "))
	}

	line("")
	line("## Description")
	line("%s", f.Description.text())

	if len(f.Subtasks) > 0 {
		line("## Subtasks")

		for _, s := range f.Subtasks {
			line("- %s %s — %s", s.Key, s.Fields.Status.Name, s.Fields.Summary)
		}
	}

	if len(f.IssueLinks) > 0 {
		line("## Links")
		writeLinks(line, f.IssueLinks)
	}

	if f.Comment.Total > 0 {
		line("## Comments (last %d of %d)", lastComments, f.Comment.Total)

		cs := f.Comment.Comments
		if len(cs) > lastComments {
			cs = cs[len(cs)-lastComments:]
		}

		for i := range cs {
			cm := &cs[i]

			line("### %s %s", cm.Author.DisplayName, cm.Created[:min(createdLen, len(cm.Created))])
			line("%s", cm.Body.text())
		}
	}

	return b.String(), nil
}

func writeLinks(line func(format string, a ...any), links []link) {
	for _, l := range links {
		if l.OutwardIssue != nil {
			line("- %s %s — %s", l.Type.Outward, l.OutwardIssue.Key, l.OutwardIssue.Fields.Summary)
		} else if l.InwardIssue != nil {
			line("- %s %s — %s", l.Type.Inward, l.InwardIssue.Key, l.InwardIssue.Fields.Summary)
		}
	}
}

type move struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	To   named  `json:"to"`
}

// Transitions is one `id\tname → target` line per transition available to a readable issue.
func (c *Client) Transitions(ctx context.Context, key string) (string, error) {
	if err := c.check(); err != nil {
		return "", err
	}

	if err := c.readable(ctx, key); err != nil {
		return "", err
	}

	ms, err := c.moves(ctx, key)
	if err != nil {
		return "", err
	}

	var b strings.Builder

	for _, m := range ms {
		fmt.Fprintf(&b, "%s\t%s → %s\n", m.ID, m.Name, m.To.Name)
	}

	return b.String(), nil
}

// Transition moves one of my issues by the transition or target status called name, case-insensitively.
func (c *Client) Transition(ctx context.Context, key, name string) error {
	if err := c.check(); err != nil {
		return err
	}

	if err := c.mine(ctx, key); err != nil {
		return err
	}

	ms, err := c.moves(ctx, key)
	if err != nil {
		return err
	}

	for _, m := range ms {
		if strings.EqualFold(m.Name, name) || strings.EqualFold(m.To.Name, name) {
			return c.api(ctx, http.MethodPost, "/issue/"+key+"/transitions", map[string]any{"transition": map[string]string{"id": m.ID}}, nil)
		}
	}

	return fmt.Errorf("%w: %q for %s", ErrNoMove, name, key)
}

func (c *Client) check() error {
	if c.cfg.Site == "" || c.cfg.Project == "" || len(c.cfg.EmailCmd) == 0 || len(c.cfg.TokenCmd) == 0 {
		return fmt.Errorf("%w: the jira section needs site, project, email_cmd and token_cmd", ErrConfig)
	}

	return nil
}

func (c *Client) base() string {
	if c.cfg.CloudID != "" {
		return gateway + c.cfg.CloudID + "/rest/api/3"
	}

	return strings.TrimRight(c.cfg.Site, "/") + "/rest/api/3"
}

func (c *Client) credentials(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.auth != "" {
		return c.auth, nil
	}

	email, err := c.secret(ctx, "email_cmd", c.cfg.EmailCmd)
	if err != nil {
		return "", err
	}

	token, err := c.secret(ctx, "token_cmd", c.cfg.TokenCmd)
	if err != nil {
		return "", err
	}

	c.auth = "Basic " + base64.StdEncoding.EncodeToString([]byte(email+":"+token))

	return c.auth, nil
}

// secret runs argv without a shell; its output and stderr stay out of every error.
func (c *Client) secret(parent context.Context, name string, argv []string) (string, error) {
	wait := cmp.Or(c.secretTimeout, timeout)

	v, err := secretcmd.Command(parent, argv, wait)
	if err != nil {
		failing := proc.Failing(parent, "jira-"+name)

		if errors.Is(err, secretcmd.ErrTimeout) {
			return "", proc.Report(failing, fmt.Errorf("jira %s: %w in %s (password manager locked?)", name, errNoAnswer, wait))
		}

		return "", proc.Report(failing, fmt.Errorf("jira %s: %w", name, err))
	}

	if v == "" {
		return "", fmt.Errorf("%w: %s printed nothing", ErrConfig, name)
	}

	return v, nil
}

// api sends one request; out, when set, receives the JSON answer.
func (c *Client) api(ctx context.Context, method, path string, in, out any) error {
	if err := c.check(); err != nil {
		return err
	}

	auth, err := c.credentials(ctx)
	if err != nil {
		return err
	}

	var body io.Reader

	b, err := jsonBody(in)
	if err != nil {
		return err
	}

	if b != nil {
		body = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.base()+path, body)
	if err != nil {
		return fmt.Errorf("jira request: %w", err)
	}

	req.Header.Set("Authorization", auth)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		if ue, ok := errors.AsType[*url.Error](err); ok {
			err = ue.Err
		}

		return fmt.Errorf("jira %s %s: %w", method, strings.SplitN(path, "?", pathParts)[0], err)
	}

	defer func() { _ = resp.Body.Close() }()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return fmt.Errorf("jira %s %s: %w", method, path, err)
	}

	return c.answer(method, path, resp, data, out)
}

func jsonBody(in any) ([]byte, error) {
	if in == nil {
		return nil, nil
	}

	b, err := json.Marshal(in)
	if err != nil {
		return nil, fmt.Errorf("jira request: %w", err)
	}

	return b, nil
}

// answer reads the response: an error status is an error, and out, when set, receives the JSON body.
func (c *Client) answer(method, path string, resp *http.Response, data []byte, out any) error {
	if resp.StatusCode == http.StatusUnauthorized {
		c.mu.Lock()
		c.auth, c.me = "", nil
		c.mu.Unlock()
	}

	if resp.StatusCode >= http.StatusBadRequest {
		msg := strings.TrimSpace(string(data))
		if len(msg) > maxErrMsg {
			msg = strings.ToValidUTF8(msg[:maxErrMsg], "")
		}

		return fmt.Errorf("%w: %s %s: %s %s", ErrAPI, method, strings.SplitN(path, "?", pathParts)[0], resp.Status, msg)
	}

	if out == nil || len(bytes.TrimSpace(data)) == 0 {
		return nil
	}

	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("jira %s %s: %w", method, path, err)
	}

	return nil
}

func (c *Client) myself(ctx context.Context) (*person, error) {
	c.mu.Lock()
	me := c.me
	c.mu.Unlock()

	if me != nil {
		return me, nil
	}

	var p person
	if err := c.api(ctx, http.MethodGet, "/myself", nil, &p); err != nil {
		return nil, err
	}

	c.mu.Lock()
	c.me = &p
	c.mu.Unlock()

	return &p, nil
}

func (c *Client) requireKey(key string) error {
	if !regexp.MustCompile(`^` + regexp.QuoteMeta(c.cfg.Project) + `-[0-9]+$`).MatchString(key) {
		return fmt.Errorf("%w: %s is not a %s issue", ErrKey, key, c.cfg.Project)
	}

	return nil
}

// A moved issue still answers to its old key, so the fetched project is checked too.
func (c *Client) requireProject(r *raw, key string) error {
	if r.Fields.Project.Key != c.cfg.Project {
		return fmt.Errorf("%s: not in %s: %w", key, c.cfg.Project, ErrNotMine)
	}

	return nil
}

func (c *Client) search(ctx context.Context, jql string, limit int, fields []string) ([]raw, error) {
	var out struct{ Issues []raw }

	err := c.api(ctx, http.MethodPost, "/search/jql", map[string]any{
		"jql": jql, "maxResults": limit, "fields": fields,
	}, &out)

	return out.Issues, err
}

func (c *Client) issue(ctx context.Context, key, fields string) (*raw, error) {
	var r raw
	if err := c.api(ctx, http.MethodGet, "/issue/"+key+"?fields="+fields, nil, &r); err != nil {
		return nil, err
	}

	return &r, nil
}

// readable: the issue is assigned to me, or is an epic with a child assigned to me.
func (c *Client) readable(ctx context.Context, key string) error {
	if err := c.requireKey(key); err != nil {
		return err
	}

	me, err := c.myself(ctx)
	if err != nil {
		return err
	}

	r, err := c.issue(ctx, key, "assignee,issuetype,project")
	if err != nil {
		return err
	}

	if err := c.requireProject(r, key); err != nil {
		return err
	}

	if a := r.Fields.Assignee; a != nil && a.AccountID == me.AccountID {
		return nil
	}

	if r.Fields.IssueType.HierarchyLevel >= 1 {
		mine, err := c.hasMyChild(ctx, key)
		if err != nil || mine {
			return err
		}
	}

	return fmt.Errorf("%s: not assigned to you nor an epic of your task: %w", key, ErrNotMine)
}

func (c *Client) hasMyChild(ctx context.Context, key string) (bool, error) {
	kids, err := c.search(ctx, "parent = "+key+" AND assignee = currentUser()", 1, taskFields())
	if err != nil {
		return false, err
	}

	return len(kids) > 0 && kids[0].Key != "", nil
}

// mine: I am the assignee or the reporter.
func (c *Client) mine(ctx context.Context, key string) error {
	if err := c.requireKey(key); err != nil {
		return err
	}

	me, err := c.myself(ctx)
	if err != nil {
		return err
	}

	r, err := c.issue(ctx, key, "assignee,reporter,project")
	if err != nil {
		return err
	}

	if err := c.requireProject(r, key); err != nil {
		return err
	}

	if owns(r, me.AccountID) {
		return nil
	}

	return fmt.Errorf("%s: neither assigned to nor reported by you: %w", key, ErrNotMine)
}

func (c *Client) full(ctx context.Context, key string) (*raw, error) {
	if err := c.check(); err != nil {
		return nil, err
	}

	if err := c.readable(ctx, key); err != nil {
		return nil, err
	}

	return c.issue(ctx, key, "summary,status,issuetype,assignee,reporter,priority,parent,subtasks,issuelinks,labels,description,comment")
}

func (c *Client) moves(ctx context.Context, key string) ([]move, error) {
	var out struct{ Transitions []move }

	err := c.api(ctx, http.MethodGet, "/issue/"+key+"/transitions", nil, &out)

	return out.Transitions, err
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}

	return s
}

func name(p *person) string {
	if p == nil {
		return "-"
	}

	return orDash(p.DisplayName)
}

func priority(p *priorityRef) string {
	if p == nil {
		return "-"
	}

	return orDash(p.Name)
}

// UnmarshalJSON accepts the null or empty body Jira sends for a missing description.
func (n *adf) UnmarshalJSON(b []byte) error {
	if string(bytes.TrimSpace(b)) == "null" {
		return nil
	}

	type plain adf

	if err := json.Unmarshal(b, (*plain)(n)); err != nil {
		return fmt.Errorf("decode description: %w", err)
	}

	return nil
}

// text flattens Atlassian document format: text, hard breaks, mentions, list items as `- `, blocks ending in a newline.
func (n *adf) text() string {
	switch n.Type {
	case "text":
		return n.Text
	case "hardBreak":
		return "\n"
	case "mention":
		return n.Attrs.Text
	}

	var b strings.Builder

	if n.Type == "listItem" {
		b.WriteString("- ")
	}

	for i := range n.Content {
		b.WriteString(n.Content[i].text())
	}

	switch n.Type {
	case "paragraph", "heading", "codeBlock", "blockquote":
		b.WriteString("\n")
	}

	return b.String()
}
