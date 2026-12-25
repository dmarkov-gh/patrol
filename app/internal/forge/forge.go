// Package forge is the role of the code host the app works against; a provider package implements Forge.
package forge

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Forge reads and changes MRs, their reviews and discussions on the code host.
type Forge interface {
	// CurrentUser is the username the forge acts as.
	CurrentUser(ctx context.Context) (string, error)
	MyOpenMRs(ctx context.Context) ([]MergeRequest, error)
	// MyMRsFor lists my MRs in every state whose source branch is key or starts with key+"-".
	MyMRsFor(ctx context.Context, key string) ([]MergeRequest, error)
	MRsToReview(ctx context.Context) ([]MergeRequest, error)
	MR(ctx context.Context, mrURL string) (*MergeRequest, error)
	Approvals(ctx context.Context, mrURL string) (*Approvals, error)
	// Approve approves the MR only while its head is sha.
	Approve(ctx context.Context, mrURL, sha string) error
	Discussions(ctx context.Context, mrURL string) ([]Discussion, error)
	// CreateDiscussion comments on line of path — an added line, or a removed one when old — or on the MR itself when refs is nil.
	CreateDiscussion(ctx context.Context, mrURL, note string, refs *DiffRefs, path string, line int, old bool) error
	// DraftNotes counts my pending review comments on the MR.
	DraftNotes(ctx context.Context, mrURL string) (int, error)
	// PublishDrafts publishes my pending comments; reviewerState is "", "reviewed" or "requested_changes".
	PublishDrafts(ctx context.Context, mrURL, reviewerState string) error
	Reviewers(ctx context.Context, mrURL string) ([]Reviewer, error)
	// Versions lists the MR's pushes, newest first.
	Versions(ctx context.Context, mrURL string) ([]Version, error)
	// DiffAt is the MR's diff when head was its head commit; a diff cut short or a binary one is ErrIncompleteDiff.
	DiffAt(ctx context.Context, mrURL, head string) ([]Diff, error)
	// Ready takes the MR out of draft and adds the reviewers; it never removes one.
	Ready(ctx context.Context, mrURL string, reviewerIDs []int) error
	// SetDraft marks the MR a draft or ready.
	SetDraft(ctx context.Context, mrURL string, draft bool) error
	// SetReviewers replaces the MR's reviewers; none removes them all.
	SetReviewers(ctx context.Context, mrURL string, reviewerIDs []int) error
	Retitle(ctx context.Context, mrURL, title string) error
	// Describe replaces the MR description; "" empties it.
	Describe(ctx context.Context, mrURL, text string) error
	Reply(ctx context.Context, mrURL, discussion, body string) error
	Resolve(ctx context.Context, mrURL, discussion string) error
	// FailedJobs lists the failed jobs of a pipeline.
	FailedJobs(ctx context.Context, projectID int, pipeline int64) ([]Job, error)
	Jobs(ctx context.Context, projectID int, pipeline int64) ([]Job, error)
	Trace(ctx context.Context, projectID int, job int64) ([]byte, error)
	RetryJob(ctx context.Context, projectID int, job int64) error
	PlayJob(ctx context.Context, projectID int, job int64) error
	LatestPipeline(ctx context.Context, projectID int, ref string) (*Pipeline, error)
	PipelinesForSHA(ctx context.Context, projectID int, sha, ref string) ([]Pipeline, error)
	// Merge merges the MR only while its head is sha.
	Merge(ctx context.Context, mrURL, sha string) (*MergeRequest, error)
	Rebase(ctx context.Context, mrURL string) error
	// RebaseWait polls a rebase every `every` up to limit times and returns what failed it, if anything.
	RebaseWait(ctx context.Context, mrURL, before, staleErr string, every time.Duration, limit int) (string, error)
	VersionTags(ctx context.Context, projectID int, prefix string) ([]string, error)
	TagsContaining(ctx context.Context, projectID int, sha string) ([]string, error)
	CommitTitles(ctx context.Context, projectID int, from, to string) ([]string, error)
	CreateTag(ctx context.Context, projectID int, tag, sha string) error
	// UserID is the id of a username; 0 when the forge knows none.
	UserID(ctx context.Context, username string) (int, error)
	// Developers are the team's usernames; never nil.
	Developers() []string
	// ShipReviewers are the usernames offered as the reviewer at Ship.
	ShipReviewers() []string
	Host() string
	// CIConfigPath is the CI config path set on the origin URL's project; "" when unset or remote is no project here.
	CIConfigPath(ctx context.Context, remote string) (string, error)
	// Parallel is how many requests may be in flight at once.
	Parallel() int
	// Get reads an API path of the forge into out.
	Get(ctx context.Context, api string, out any) error
}

// Pipeline and job statuses.
const (
	StatusCanceled = "canceled"
	StatusCreated  = "created"
	StatusFailed   = "failed"
	StatusManual   = "manual"
	StatusPending  = "pending"
	StatusRunning  = "running"
	StatusSkipped  = "skipped"
	StatusSuccess  = "success"
)

type (
	MergeRequest struct {
		WebURL               string `json:"web_url"`
		Title                string `json:"title"`
		State                string `json:"state"`
		Draft                bool   `json:"draft"`
		SourceBranch         string `json:"source_branch"`
		TargetBranch         string `json:"target_branch"`
		Description          string `json:"description"`
		IID                  int    `json:"iid"`
		ProjectID            int    `json:"project_id"`
		Author               User   `json:"author"`
		Reviewers            []User `json:"reviewers"`
		SHA                  string `json:"sha"`
		MergeCommitSHA       string `json:"merge_commit_sha"`
		SquashCommitSHA      string `json:"squash_commit_sha"`
		DetailedMergeStatus  string `json:"detailed_merge_status"`
		DivergedCommitsCount int    `json:"diverged_commits_count"`
		RebaseInProgress     bool   `json:"rebase_in_progress"`
		MergeError           string `json:"merge_error"`
		HeadPipeline         *struct {
			ID     int64  `json:"id"`
			SHA    string `json:"sha"`
			Status string `json:"status"`
			WebURL string `json:"web_url"`
		} `json:"head_pipeline"`
		ChangesCount string    `json:"changes_count"`
		DiffRefs     *DiffRefs `json:"diff_refs"`
		MergedAt     time.Time `json:"merged_at"`
	}

	DiffRefs struct {
		BaseSHA  string `json:"base_sha"`
		StartSHA string `json:"start_sha"`
		HeadSHA  string `json:"head_sha"`
	}

	Approvals struct {
		ApprovedBy []struct {
			User User `json:"user"`
		} `json:"approved_by"`
	}

	User struct {
		ID       int    `json:"id"`
		Username string `json:"username"`
	}

	Discussion struct {
		ID             string `json:"id"`
		IndividualNote bool   `json:"individual_note"`
		Notes          []Note `json:"notes"`
	}

	Note struct {
		ID         int64  `json:"id"`
		Author     User   `json:"author"`
		Body       string `json:"body"`
		CreatedAt  string `json:"created_at"`
		System     bool   `json:"system"`
		Resolvable bool   `json:"resolvable"`
		Resolved   bool   `json:"resolved"`
		Position   *struct {
			NewPath string `json:"new_path"`
			NewLine int    `json:"new_line"`
		} `json:"position"`
	}

	Reviewer struct {
		User  User   `json:"user"`
		State string `json:"state"`
	}

	// Diff is one file of an MR version's diff; TooLarge and Collapsed mean the forge left its text out.
	Diff struct {
		OldPath     string `json:"old_path"`
		NewPath     string `json:"new_path"`
		AMode       string `json:"a_mode"`
		BMode       string `json:"b_mode"`
		NewFile     bool   `json:"new_file"`
		RenamedFile bool   `json:"renamed_file"`
		DeletedFile bool   `json:"deleted_file"`
		Diff        string `json:"diff"`
		TooLarge    bool   `json:"too_large"`
		Collapsed   bool   `json:"collapsed"`
	}

	// Version is one push of an MR, newest first as the forge lists them.
	Version struct {
		ID        int    `json:"id"`
		HeadSHA   string `json:"head_commit_sha"`
		State     string `json:"state"`
		CreatedAt string `json:"created_at"`
		Diffs     []Diff `json:"diffs"`
	}

	Job struct {
		ID            int64      `json:"id"`
		Name          string     `json:"name"`
		Stage         string     `json:"stage"`
		Status        string     `json:"status"`
		FailureReason string     `json:"failure_reason"`
		WebURL        string     `json:"web_url"`
		Retried       bool       `json:"retried"`
		FinishedAt    *time.Time `json:"finished_at"`
	}

	Pipeline struct {
		ID     int64  `json:"id"`
		Status string `json:"status"`
		WebURL string `json:"web_url"`
	}
)

var (
	ErrMRURL          = errors.New("not an MR url")
	ErrNoVersion      = errors.New("no MR version with that head")
	ErrIncompleteDiff = errors.New("incomplete diff")
)

// PipelineFinished says a pipeline status is final: any other status, the empty one included, is not. A failed one is
// final, yet a review's gate (WaitsOnMR) still holds it.
func PipelineFinished(status string) bool {
	switch status {
	case StatusSuccess, StatusFailed, StatusCanceled, StatusSkipped, StatusManual:
		return true
	}

	return false
}

// DraftPrefixes are the title prefixes that mark an MR as a draft.
func DraftPrefixes() []string {
	return []string{"Draft: ", "Draft:", "WIP: ", "[Draft] "}
}

// Title is subject under current's draft prefix, if it has one.
func Title(current, subject string) string {
	for _, p := range DraftPrefixes() {
		if strings.HasPrefix(current, p) {
			return p + subject
		}
	}

	return subject
}

// RebaseWhy is why an MR cannot be rebased on GitLab, empty when it can.
func (m *MergeRequest) RebaseWhy() string {
	if m.State != "opened" || m.DetailedMergeStatus != "need_rebase" && m.DivergedCommitsCount == 0 {
		return fmt.Sprintf("it is %s, GitLab says %s", m.State, m.DetailedMergeStatus)
	}

	return ""
}
