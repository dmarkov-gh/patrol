package gitlab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"patrol/internal/forge"
	"patrol/internal/proc"
	"patrol/internal/secret"
)

const (
	fieldTitle   = "title"
	fieldBody    = "body"
	fieldSHA     = "sha"
	responseMax  = 4 << 20
	errorBodyMax = 300
)

const (
	StatusCanceled = forge.StatusCanceled
	StatusCreated  = forge.StatusCreated
	StatusFailed   = forge.StatusFailed
	StatusManual   = forge.StatusManual
	StatusPending  = forge.StatusPending
	StatusRunning  = forge.StatusRunning
	StatusSkipped  = forge.StatusSkipped
	StatusSuccess  = forge.StatusSuccess
)

type (
	MergeRequest = forge.MergeRequest
	DiffRefs     = forge.DiffRefs
	Approvals    = forge.Approvals
	User         = forge.User
	Discussion   = forge.Discussion
	Note         = forge.Note
	Reviewer     = forge.Reviewer
	Diff         = forge.Diff
	Version      = forge.Version
	Job          = forge.Job
	Pipeline     = forge.Pipeline
)

var _ forge.Forge = (*Client)(nil)

type (
	Config struct {
		Host         string        `yaml:"host"          doc:"the GitLab host"`
		TokenCommand []string      `yaml:"token_command" doc:"argv printing the API token; empty runs glab config get token for the host"`
		Timeout      time.Duration `yaml:"timeout"       doc:"how long one GitLab request may take"`
		Parallel     int           `yaml:"parallel"      doc:"GitLab requests in flight at once"`
		Team         Team          `yaml:"-"`
	}

	// Team is the team section.
	Team struct {
		Developers []string `yaml:"developers" doc:"usernames of the whole team; the inspector rules' Authors list"`
		Reviewers  []string `yaml:"reviewers"  doc:"usernames the user picks a reviewer from at Ship; empty takes developers"`
	}

	Client struct {
		cfg  *Config
		http *http.Client
		// token caches a successful token command only; a 401 drops it so a rotated token is read again.
		tokenMu      sync.Mutex
		token        string
		tokenTimeout time.Duration
	}

	// StatusError is a non-2xx reply; it is an ErrStatus.
	StatusError struct {
		Code       int
		RetryAfter time.Duration
		Method     string
		Path       string
		Msg        string // the status line, then the start of the body when read
	}

	// retryTransport repeats a bodiless GET or HEAD answered 429, 502 or 503.
	retryTransport struct {
		next     http.RoundTripper
		attempts int
		wait     func(context.Context, time.Duration) error
	}
)

var (
	ErrConfig        = errors.New("gitlab config")
	ErrStatus        = errors.New("gitlab status")
	ErrRebaseTimeout = errors.New("rebase still in progress")
)

const (
	defaultTimeout  = 20 * time.Second
	defaultParallel = 8
	tokenTimeout    = 30 * time.Second
	retryAttempts   = 3
	retryBackoff    = 500 * time.Millisecond
	retryAfterMax   = 30 * time.Second
	// DefaultHost is the host of a config without one.
	DefaultHost = "gitlab.com"
)

func (c *Config) Initialize() error {
	if c.Host == "" {
		c.Host = DefaultHost
	}

	if len(c.TokenCommand) == 0 {
		c.TokenCommand = []string{"glab", "config", "get", "token", "--host", c.Host}
	}

	if c.Timeout == 0 {
		c.Timeout = defaultTimeout
	}

	if c.Parallel == 0 {
		c.Parallel = defaultParallel
	}

	return nil
}

func (c *Config) Validate() error {
	if c.Host == "" || len(c.TokenCommand) == 0 || c.Timeout <= 0 || c.Parallel <= 0 {
		return fmt.Errorf("%w: host, token_command, timeout and parallel are required", ErrConfig)
	}

	return nil
}

func New(cfg *Config) *Client {
	return NewWithHTTP(cfg, &http.Client{Timeout: cfg.Timeout})
}

func NewWithHTTP(cfg *Config, h *http.Client) *Client {
	retrying := *h

	next := h.Transport
	if next == nil {
		next = http.DefaultTransport
	}

	retrying.Transport = &retryTransport{next: next, attempts: retryAttempts, wait: pause}

	return &Client{cfg: cfg, http: &retrying, tokenTimeout: tokenTimeout}
}

func (e StatusError) Error() string {
	return fmt.Sprintf("%s: %s %s: %s", ErrStatus, e.Method, e.Path, e.Msg)
}

func (e StatusError) Unwrap() error { return ErrStatus }

// RoundTrip returns the last reply when the attempts run out or the pause would outlast the request's deadline.
func (t *retryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// http.Client adds the legacy channel for a wrapped transport, which hides the context's deadline error.
	ctx := req.Context()
	req = req.WithContext(ctx)
	req.Cancel = nil //nolint:staticcheck // the context carries the same deadline

	for attempt := 1; ; attempt++ {
		resp, err := t.next.RoundTrip(req)
		if err != nil {
			return nil, err //nolint:wrapcheck // url.Error.Timeout asserts the transport's own error
		}

		if attempt >= t.attempts || !retryable(req, resp.StatusCode) {
			return resp, nil
		}

		d, ok := retryAfter(resp.Header)
		if !ok {
			d = time.Duration(attempt) * retryBackoff
		}

		d = min(d, retryAfterMax)

		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= d {
			return resp, nil
		}

		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, responseMax))
		_ = resp.Body.Close()

		err = t.wait(ctx, d)
		if err != nil {
			return nil, fmt.Errorf("wait to retry: %w", err)
		}
	}
}

func retryable(req *http.Request, code int) bool {
	if req.Method != http.MethodGet && req.Method != http.MethodHead || req.Body != nil && req.Body != http.NoBody {
		return false
	}

	return code == http.StatusTooManyRequests || code == http.StatusBadGateway || code == http.StatusServiceUnavailable
}

// retryAfter reads a Retry-After header given in seconds.
func retryAfter(h http.Header) (time.Duration, bool) {
	s, err := strconv.Atoi(h.Get("Retry-After"))
	if err != nil || s < 0 {
		return 0, false
	}

	return time.Duration(s) * time.Second, true
}

func pause(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return fmt.Errorf("%w", ctx.Err())
	case <-time.After(d):
		return nil
	}
}

func statusError(resp *http.Response, method, api, msg string) StatusError {
	after, _ := retryAfter(resp.Header)

	return StatusError{Code: resp.StatusCode, RetryAfter: after, Method: method, Path: pathOf(api), Msg: msg}
}

func (c *Client) Parallel() int {
	return c.cfg.Parallel
}

func (c *Client) CurrentUser(ctx context.Context) (string, error) {
	var u User

	err := c.get(ctx, "user", &u)

	return u.Username, err
}

func (c *Client) MyOpenMRs(ctx context.Context) ([]MergeRequest, error) {
	return list[MergeRequest](ctx, c, "merge_requests?scope=created_by_me&state=opened")
}

// MyMRsFor lists my MRs in every state whose source branch is key or starts with key+"-".
// GitLab's search matches title and description only, so an MR that never names the key is missed.
func (c *Client) MyMRsFor(ctx context.Context, key string) ([]MergeRequest, error) {
	all, err := list[MergeRequest](ctx, c, "merge_requests?scope=created_by_me&state=all&search="+url.QueryEscape(key))
	if err != nil {
		return nil, err
	}

	return slices.DeleteFunc(all, func(m MergeRequest) bool {
		return m.SourceBranch != key && !strings.HasPrefix(m.SourceBranch, key+"-")
	}), nil
}

func (c *Client) MRsToReview(ctx context.Context) ([]MergeRequest, error) {
	return list[MergeRequest](ctx, c, "merge_requests?scope=reviews_for_me&state=opened")
}

// Developers are the team's usernames; never nil.
func (c *Client) Developers() []string {
	if c == nil || c.cfg == nil {
		return []string{}
	}

	return append([]string{}, c.cfg.Team.Developers...)
}

// ShipReviewers are the usernames offered as the reviewer at Ship: team.reviewers, else team.developers.
func (c *Client) ShipReviewers() []string {
	if c == nil || c.cfg == nil {
		return nil
	}

	if len(c.cfg.Team.Reviewers) > 0 {
		return c.cfg.Team.Reviewers
	}

	return c.cfg.Team.Developers
}

// UserID is the id of a username; 0 when GitLab knows none.
func (c *Client) UserID(ctx context.Context, username string) (int, error) {
	var users []struct {
		ID int `json:"id"`
	}

	err := c.get(ctx, "users?username="+url.QueryEscape(username), &users)
	if err != nil || len(users) == 0 {
		return 0, err
	}

	return users[0].ID, nil
}

// Ready takes the MR out of draft and adds the reviewers; it never removes one.
func (c *Client) Ready(ctx context.Context, mrURL string, reviewerIDs []int) error {
	api, err := mrAPI(mrURL)
	if err != nil {
		return err
	}

	mr, err := c.MR(ctx, mrURL)
	if err != nil {
		return err
	}

	body := map[string]any{fieldTitle: readyTitle(mr.Title)}

	ids := make([]int, 0, len(mr.Reviewers)+len(reviewerIDs))
	for _, r := range mr.Reviewers {
		ids = append(ids, r.ID)
	}

	for _, id := range reviewerIDs {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}

	if len(ids) > len(mr.Reviewers) {
		body["reviewer_ids"] = ids
	}

	return c.do(ctx, http.MethodPut, api, body, nil)
}

// readyTitle is title without its draft prefix.
func readyTitle(title string) string {
	for _, p := range forge.DraftPrefixes() {
		title = strings.TrimPrefix(title, p)
	}

	return title
}

// SetDraft marks the MR a draft or ready by its title prefix.
func (c *Client) SetDraft(ctx context.Context, mrURL string, draft bool) error {
	mr, err := c.MR(ctx, mrURL)
	if err != nil {
		return err
	}

	title := readyTitle(mr.Title)
	if draft {
		title = forge.DraftPrefixes()[0] + title
	}

	return c.Retitle(ctx, mrURL, title)
}

// SetReviewers replaces the MR's reviewers; none removes them all.
func (c *Client) SetReviewers(ctx context.Context, mrURL string, reviewerIDs []int) error {
	api, err := mrAPI(mrURL)
	if err != nil {
		return err
	}

	return c.do(ctx, http.MethodPut, api, map[string]any{"reviewer_ids": append([]int{}, reviewerIDs...)}, nil)
}

// Retitle sets the MR title.
func (c *Client) Retitle(ctx context.Context, mrURL, title string) error {
	api, err := mrAPI(mrURL)
	if err != nil {
		return err
	}

	return c.do(ctx, http.MethodPut, api, map[string]any{fieldTitle: title}, nil)
}

// Describe replaces the MR description; "" empties it.
func (c *Client) Describe(ctx context.Context, mrURL, text string) error {
	api, err := mrAPI(mrURL)
	if err != nil {
		return err
	}

	return c.do(ctx, http.MethodPut, api, map[string]any{"description": text}, nil)
}

// Reply adds a note to an MR discussion.
func (c *Client) Reply(ctx context.Context, mrURL, discussion, body string) error {
	api, err := mrAPI(mrURL)
	if err != nil {
		return err
	}

	return c.do(ctx, http.MethodPost, api+"/discussions/"+url.PathEscape(discussion)+"/notes", map[string]any{fieldBody: body}, nil)
}

func (c *Client) Resolve(ctx context.Context, mrURL, discussion string) error {
	api, err := mrAPI(mrURL)
	if err != nil {
		return err
	}

	return c.do(ctx, http.MethodPut, api+"/discussions/"+url.PathEscape(discussion), map[string]any{"resolved": true}, nil)
}

const perPage = 100

// list reads every page of a collection.
func list[T any](ctx context.Context, c *Client, api string) ([]T, error) {
	var out []T

	for page := 1; ; page++ {
		var items []T

		err := c.get(ctx, fmt.Sprintf("%s&per_page=%d&page=%d", api, perPage, page), &items)
		if err != nil {
			return nil, err
		}

		out = append(out, items...)

		if len(items) < perPage {
			return out, nil
		}
	}
}

func (c *Client) Reviewers(ctx context.Context, mrURL string) ([]Reviewer, error) {
	api, err := mrAPI(mrURL)
	if err != nil {
		return nil, err
	}

	var r []Reviewer

	err = c.get(ctx, api+"/reviewers", &r)

	return r, err
}

func (c *Client) Host() string {
	return c.cfg.Host
}

func (c *Client) Versions(ctx context.Context, mrURL string) ([]Version, error) {
	api, err := mrAPI(mrURL)
	if err != nil {
		return nil, err
	}

	return list[Version](ctx, c, api+"/versions?")
}

// DiffAt is the MR's diff when head was its head commit, one version per push; a diff GitLab cut short or a binary one is an error.
func (c *Client) DiffAt(ctx context.Context, mrURL, head string) ([]Diff, error) {
	api, err := mrAPI(mrURL)
	if err != nil {
		return nil, err
	}

	versions, err := c.Versions(ctx, mrURL)
	if err != nil {
		return nil, err
	}

	for _, v := range versions {
		if v.HeadSHA == head {
			return c.versionDiffs(ctx, api, v.ID)
		}
	}

	return nil, fmt.Errorf("%w: %s", forge.ErrNoVersion, head)
}

func (c *Client) MR(ctx context.Context, mrURL string) (*MergeRequest, error) {
	api, err := mrAPI(mrURL)
	if err != nil {
		return nil, err
	}

	var mr MergeRequest

	err = c.get(ctx, api+"?include_diverged_commits_count=true&include_rebase_in_progress=true", &mr)

	return &mr, err
}

func (c *Client) Approvals(ctx context.Context, mrURL string) (*Approvals, error) {
	api, err := mrAPI(mrURL)
	if err != nil {
		return nil, err
	}

	var a Approvals

	err = c.get(ctx, api+"/approvals", &a)

	return &a, err
}

func (c *Client) Discussions(ctx context.Context, mrURL string) ([]Discussion, error) {
	api, err := mrAPI(mrURL)
	if err != nil {
		return nil, err
	}

	d, err := list[Discussion](ctx, c, api+"/discussions?sort=asc")

	return d, err
}

// mrAPI turns https://host/group/project/-/merge_requests/N into projects/group%2Fproject/merge_requests/N.
func mrAPI(mrURL string) (string, error) {
	u, err := url.Parse(mrURL)
	if err != nil {
		return "", fmt.Errorf("%w: %s", forge.ErrMRURL, mrURL)
	}

	project, iid, ok := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/-/merge_requests/")
	if !ok || project == "" || iid == "" {
		return "", fmt.Errorf("%w: %s", forge.ErrMRURL, mrURL)
	}

	return "projects/" + url.PathEscape(project) + "/merge_requests/" + iid, nil
}

// DraftNotes counts my pending review comments on the MR.
func (c *Client) DraftNotes(ctx context.Context, mrURL string) (int, error) {
	api, err := mrAPI(mrURL)
	if err != nil {
		return 0, err
	}

	var notes []struct {
		ID int64 `json:"id"`
	}

	err = c.get(ctx, api+"/draft_notes?per_page=100", &notes)

	return len(notes), err
}

// CreateDiscussion comments on line of path — an added line, or a removed one when old — or on the MR itself when refs is nil.
func (c *Client) CreateDiscussion(ctx context.Context, mrURL, note string, refs *DiffRefs, path string, line int, old bool) error {
	api, err := mrAPI(mrURL)
	if err != nil {
		return err
	}

	body := map[string]any{fieldBody: note}

	if refs != nil {
		side := "new_line"
		if old {
			side = "old_line"
		}

		body["position"] = map[string]any{
			"position_type": "text", "base_sha": refs.BaseSHA, "start_sha": refs.StartSHA, "head_sha": refs.HeadSHA,
			"old_path": path, "new_path": path, side: line,
		}
	}

	return c.do(ctx, http.MethodPost, api+"/discussions", body, nil)
}

// PublishDrafts publishes my pending comments; reviewerState is "", "reviewed" or "requested_changes".
func (c *Client) PublishDrafts(ctx context.Context, mrURL, reviewerState string) error {
	api, err := mrAPI(mrURL)
	if err != nil {
		return err
	}

	body := map[string]any{}
	if reviewerState != "" {
		body["reviewer_state"] = reviewerState
	}

	return c.do(ctx, http.MethodPost, api+"/draft_notes/bulk_publish", body, nil)
}

// Approve approves the MR only while its head is sha.
func (c *Client) Approve(ctx context.Context, mrURL, sha string) error {
	api, err := mrAPI(mrURL)
	if err != nil {
		return err
	}

	return c.do(ctx, http.MethodPost, api+"/approve", map[string]any{fieldSHA: sha}, nil)
}

// FailedJobs lists the failed jobs of a pipeline, retried ones excluded.
func (c *Client) FailedJobs(ctx context.Context, projectID int, pipeline int64) ([]Job, error) {
	var jobs []Job

	err := c.get(ctx, fmt.Sprintf("projects/%d/pipelines/%d/jobs?scope[]=failed&per_page=100", projectID, pipeline), &jobs)

	return jobs, err
}

// Trace is a job's raw log.
func (c *Client) Trace(ctx context.Context, projectID int, job int64) ([]byte, error) {
	return c.raw(ctx, fmt.Sprintf("projects/%d/jobs/%d/trace", projectID, job))
}

func (c *Client) RetryJob(ctx context.Context, projectID int, job int64) error {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("projects/%d/jobs/%d/retry", projectID, job), map[string]any{}, nil)
}

func (c *Client) PlayJob(ctx context.Context, projectID int, job int64) error {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("projects/%d/jobs/%d/play", projectID, job), map[string]any{}, nil)
}

// Jobs lists a pipeline's jobs, retried ones excluded.
func (c *Client) Jobs(ctx context.Context, projectID int, pipeline int64) ([]Job, error) {
	var jobs []Job

	err := c.get(ctx, fmt.Sprintf("projects/%d/pipelines/%d/jobs?per_page=100", projectID, pipeline), &jobs)

	return jobs, err
}

// LatestPipeline is the newest pipeline of ref, or of the project for an empty ref; nil without one.
func (c *Client) LatestPipeline(ctx context.Context, projectID int, ref string) (*Pipeline, error) {
	var p []Pipeline

	api := fmt.Sprintf("projects/%d/pipelines?per_page=1", projectID)
	if ref != "" {
		api += "&ref=" + url.QueryEscape(ref)
	}

	err := c.get(ctx, api, &p)
	if err != nil || len(p) == 0 {
		return nil, err
	}

	return &p[0], nil
}

// PipelinesForSHA lists the pipelines of ref that ran on the commit, newest first.
func (c *Client) PipelinesForSHA(ctx context.Context, projectID int, sha, ref string) ([]Pipeline, error) {
	var p []Pipeline

	err := c.get(ctx,
		fmt.Sprintf("projects/%d/pipelines?sha=%s&ref=%s&per_page=20", projectID, url.QueryEscape(sha), url.QueryEscape(ref)), &p)

	return p, err
}

// Merge squashes the MR into its target and removes the source branch, only while its head is sha.
func (c *Client) Merge(ctx context.Context, mrURL, sha string) (*MergeRequest, error) {
	api, err := mrAPI(mrURL)
	if err != nil {
		return nil, err
	}

	var mr MergeRequest

	err = c.do(ctx, http.MethodPut, api+"/merge", map[string]any{fieldSHA: sha, "squash": true, "should_remove_source_branch": true}, &mr)

	return &mr, err
}

// RebaseWait polls the MR until its head moves off before and returns "", or until GitLab reports a failed rebase and
// returns its merge error; a merge error equal to staleErr (the one before the rebase) with a moved head is ignored.
func (c *Client) RebaseWait(ctx context.Context, mrURL, before, staleErr string, every time.Duration, limit int) (string, error) {
	started := false
	last := ""

	for range limit {
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("wait for rebase: %w", ctx.Err())
		case <-time.After(every):
		}

		mr, err := c.MR(ctx, mrURL)
		if err != nil {
			return "", err
		}

		last = mr.MergeError

		if why, done := rebaseState(mr, before, staleErr, &started); done {
			return why, nil
		}
	}

	if last != "" {
		return last, nil
	}

	return "", fmt.Errorf("%w: %s", ErrRebaseTimeout, mrURL)
}

// rebaseState reads one poll: done with the merge error, "" for a moved head, or not done yet.
func rebaseState(mr *MergeRequest, before, staleErr string, started *bool) (string, bool) {
	switch {
	case mr.RebaseInProgress:
		*started = true
	case mr.SHA != before:
		return "", true
	case *started:
		if mr.MergeError == "" {
			return "GitLab did not rebase", true
		}

		return mr.MergeError, true
	case mr.MergeError != "" && mr.MergeError != staleErr:
		return mr.MergeError, true
	}

	return "", false
}

// Rebase asks GitLab to rebase the MR onto its target; the rebase runs in the background.
func (c *Client) Rebase(ctx context.Context, mrURL string) error {
	api, err := mrAPI(mrURL)
	if err != nil {
		return err
	}

	return c.do(ctx, http.MethodPut, api+"/rebase", nil, nil)
}

// VersionTags lists up to 20 tags starting with prefix, highest version first.
func (c *Client) VersionTags(ctx context.Context, projectID int, prefix string) ([]string, error) {
	return c.tagNames(ctx, fmt.Sprintf("projects/%d/repository/tags?order_by=version&search=%s&per_page=20", projectID,
		url.QueryEscape("^"+prefix)))
}

// TagsContaining lists the tags whose history holds sha.
func (c *Client) TagsContaining(ctx context.Context, projectID int, sha string) ([]string, error) {
	return c.tagNames(ctx, fmt.Sprintf("projects/%d/repository/commits/%s/refs?type=tag&per_page=100", projectID, sha))
}

// CommitTitles lists the titles of the commits in to that from lacks.
func (c *Client) CommitTitles(ctx context.Context, projectID int, from, to string) ([]string, error) {
	var cmp struct {
		Commits []struct {
			Title string `json:"title"`
		} `json:"commits"`
	}

	err := c.get(ctx, fmt.Sprintf("projects/%d/repository/compare?from=%s&to=%s", projectID, url.QueryEscape(from), url.QueryEscape(to)), &cmp)

	titles := make([]string, 0, len(cmp.Commits))
	for _, cm := range cmp.Commits {
		titles = append(titles, cm.Title)
	}

	return titles, err
}

func (c *Client) CreateTag(ctx context.Context, projectID int, tag, sha string) error {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("projects/%d/repository/tags", projectID), map[string]any{"tag_name": tag, "ref": sha}, nil)
}

// Get reads an API path relative to /api/v4 into out.
func (c *Client) Get(ctx context.Context, api string, out any) error {
	return c.do(ctx, http.MethodGet, api, nil, out)
}

func (c *Client) versionDiffs(ctx context.Context, api string, id int) ([]Diff, error) {
	var full Version

	err := c.get(ctx, fmt.Sprintf("%s/versions/%d", api, id), &full)
	if err != nil {
		return nil, err
	}

	if full.State != "collected" {
		return nil, fmt.Errorf("%w: version %d is %s", forge.ErrIncompleteDiff, id, full.State)
	}

	for _, d := range full.Diffs {
		if d.TooLarge || d.Collapsed || d.Diff == "" {
			return nil, fmt.Errorf("%w: %s", forge.ErrIncompleteDiff, d.NewPath)
		}
	}

	return full.Diffs, nil
}

// auth sets the token header, reading the token lazily so commands that never call GitLab skip the token command.
func (c *Client) auth(req *http.Request) error {
	c.tokenMu.Lock()
	defer c.tokenMu.Unlock()

	if c.token == "" {
		token, err := secret.Command(req.Context(), c.cfg.TokenCommand, c.tokenTimeout)
		if err != nil {
			return proc.Report(proc.Failing(req.Context(), "gitlab-token"), fmt.Errorf("token command: %w", err))
		}

		c.token = token
	}

	req.Header.Set("Private-Token", c.token)

	return nil
}

// send does the request, forgetting the token on 401 so the next call reads it again.
func (c *Client) send(req *http.Request) (*http.Response, error) {
	err := c.auth(req)
	if err != nil {
		return nil, err
	}

	resp, err := c.http.Do(req)
	if err == nil && resp.StatusCode == http.StatusUnauthorized {
		c.tokenMu.Lock()
		c.token = ""
		c.tokenMu.Unlock()
	}

	if err != nil {
		ue, ok := errors.AsType[*url.Error](err)
		if ok {
			return resp, sendError{err: ue}
		}

		return resp, fmt.Errorf("send request: %w", err)
	}

	return resp, nil
}

// sendError is a failed request without the URL a *url.Error repeats; Unwrap keeps the net.Error chain.
type sendError struct{ err *url.Error }

func (e sendError) Error() string { return "send request: " + e.err.Err.Error() }

func (e sendError) Unwrap() error { return e.err }

// pathOf is api without its query string.
func pathOf(api string) string {
	path, _, _ := strings.Cut(api, "?")

	return path
}

func (c *Client) tagNames(ctx context.Context, api string) ([]string, error) {
	var tags []struct {
		Name string `json:"name"`
	}

	err := c.get(ctx, api, &tags)

	names := make([]string, 0, len(tags))
	for _, t := range tags {
		names = append(names, t.Name)
	}

	return names, err
}

func (c *Client) raw(ctx context.Context, api string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+c.cfg.Host+"/api/v4/"+api, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("request %s: %w", pathOf(api), err)
	}

	resp, err := c.send(req)
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", pathOf(api), err)
	}
	defer func() { _ = resp.Body.Close() }()

	data, err := io.ReadAll(io.LimitReader(resp.Body, responseMax))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, statusError(resp, http.MethodGet, api, resp.Status)
	}

	if err != nil {
		return nil, fmt.Errorf("%w: GET %s: %s", ErrStatus, pathOf(api), resp.Status)
	}

	return data, nil
}

func (c *Client) get(ctx context.Context, api string, out any) error {
	return c.do(ctx, http.MethodGet, api, nil, out)
}

// do sends body as JSON when not nil and decodes a 2xx response into out when not nil.
func (c *Client) do(ctx context.Context, method, api string, body, out any) error {
	var payload io.Reader

	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode %s: %w", pathOf(api), err)
		}

		payload = bytes.NewReader(data)
	}

	req, err := http.NewRequestWithContext(ctx, method, "https://"+c.cfg.Host+"/api/v4/"+api, payload)
	if err != nil {
		return fmt.Errorf("request %s: %w", pathOf(api), err)
	}

	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.send(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, pathOf(api), err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, errorBodyMax))

		return statusError(resp, method, api, resp.Status+" "+string(msg))
	}

	if out == nil {
		return nil
	}

	err = json.NewDecoder(resp.Body).Decode(out)
	if err != nil {
		return fmt.Errorf("decode %s: %w", pathOf(api), err)
	}

	return nil
}
