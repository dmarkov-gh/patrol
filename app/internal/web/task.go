package web

import "patrol/internal/tracker"

type (
	// Sharer is who handed a shared file over: the user or the planner.
	Sharer string

	// Scope is the part of a branch a diff shows.
	Scope string

	TaskDetail struct {
		Key     string         `json:"key"`
		Card    string         `json:"card"`
		Files   []CardFile     `json:"files"`
		Journal []JournalEvent `json:"journal"`
		// News is the MR news of the last 30 days, seen ones included.
		News  []JournalEvent `json:"news,omitempty"`
		Trees []Tree         `json:"trees"`
		// Shared are the files the user and the planner handed each other; Proposals the task's files only the user applies.
		Shared    []SharedFile       `json:"shared,omitempty"`
		Proposals []Proposal         `json:"proposals,omitempty"`
		Stage     string             `json:"stage,omitempty"`
		Parts     []tracker.ItemView `json:"parts,omitempty"`
		// Design is the planner's split waiting for the user's Approve design.
		Design *PendingDesign `json:"design,omitempty"`
		// Planner is what the planner's conversations took, Steps being their count; Experts the expert calls made on the
		// task outside its parts, by agent.
		Planner tracker.Usage            `json:"planner,omitzero"`
		Experts map[string]tracker.Usage `json:"experts,omitempty"`
		// Waiting counts the user's messages the planner has not got yet; Call is "ready" when the next note starts it,
		// "running" during its run, "waiting" while that run waits for an answer, "locked" while the research chat is open.
		Waiting int    `json:"waiting,omitempty"`
		Call    string `json:"call,omitempty"`
		// Asks are the planner's questions, oldest first; the last one may be open.
		Asks []PlannerAsk `json:"asks,omitempty"`
		// Items are the task's Next checklist; CanEditItems is false while the planner runs or the research chat is open.
		Items        []TaskItem `json:"items,omitempty"`
		CanEditItems bool       `json:"can_edit_items,omitempty"`
	}

	// TaskItem is a Next item; Kind is "plain" or "rollout" (patrol checks it), State "open", "done" or "dropped".
	TaskItem struct {
		ID       int64  `json:"id"`
		Kind     string `json:"kind"`
		Env      string `json:"env,omitempty"`
		Service  string `json:"service,omitempty"`
		Part     string `json:"part,omitempty"`
		Text     string `json:"text"`
		State    string `json:"state"`
		ClosedBy string `json:"closed_by,omitempty"`
		ClosedAt int64  `json:"closed_at,omitempty"`
		// WaitsParts and WaitsItems are the part ids and Next item ids an open item waits on; it cannot be ticked meanwhile.
		WaitsParts []int64 `json:"waits_parts,omitempty"`
		WaitsItems []int64 `json:"waits_items,omitempty"`
	}

	// PendingDesign is a design and what approving it does: File names the parts it files, Amend and Close the ids.
	PendingDesign struct {
		Parts []tracker.PartSpec `json:"parts"`
		File  []string           `json:"file,omitempty"`
		Amend []int64            `json:"amend,omitempty"`
		Close []int64            `json:"close,omitempty"`
		// Tasks are an epic design's child tasks, which it holds instead of parts.
		Tasks []DesignTask `json:"tasks,omitempty"`
		// Hash names this split; an approval that carries it passes only while the split is the same.
		Hash string `json:"hash,omitempty"`
	}

	SharedFile struct {
		Name  string `json:"name"`
		Who   Sharer `json:"who"`
		At    int64  `json:"at"`
		Size  int64  `json:"size"`
		Image bool   `json:"image,omitempty"`
	}

	// Proposal is a file a session may not write, as proposed against the file now: Current is the hash of the file
	// the patch starts from ("" for none), which Apply sends back; Stale says the file changed since the proposal.
	Proposal struct {
		ID     int64  `json:"id"`
		Owner  string `json:"owner"`
		Author string `json:"author"`
		Target string `json:"target"`
		Repo   string `json:"repo,omitempty"`
		Branch string `json:"branch,omitempty"`
		Path   string `json:"path"`
		File   string `json:"file,omitempty"`
		Why    string `json:"why"`
		State  string `json:"state"`
		Note   string `json:"note,omitempty"`
		// Card is a config.yml only the user writes after the land, Agreed one of the user's Apply that waits for a reload,
		// Conflict a card that no longer fits the file: Error says why, Patch is its own change.
		Card     bool `json:"card,omitempty"`
		Agreed   bool `json:"agreed,omitempty"`
		Conflict bool `json:"conflict,omitempty"`
		// Failed is why the land did not write an open proposal, or a reload one the user agreed to.
		Failed  string `json:"failed,omitempty"`
		At      int64  `json:"at"`
		Current string `json:"current"`
		Stale   bool   `json:"stale,omitempty"`
		Held    bool   `json:"held,omitempty"`
		Delete  bool   `json:"delete,omitempty"`
		Patch   string `json:"patch,omitempty"`
		// Cut says the patch is too long for the page, so Apply is the terminal's.
		Cut   bool   `json:"cut,omitempty"`
		Error string `json:"error,omitempty"`
		// Setting is set on an agent's recommendation of a config.yml value.
		Setting *ProposalSetting `json:"setting,omitempty"`
		// Changes is set on a proposal of the site's config.yml patrol reads as settings.
		Changes *ProposalChanges `json:"changes,omitempty"`
	}

	// ProposalChanges are the settings a config.yml proposal changes. Other says the file also differs in something no row
	// shows, Waits why the rows are not read yet, Error why they cannot be.
	ProposalChanges struct {
		Rows  []SettingChange `json:"rows"`
		Other bool            `json:"other,omitempty"`
		Waits string          `json:"waits,omitempty"`
		Error string          `json:"error,omitempty"`
	}

	// SettingChange is one key of config.yml with its value after the change; Was is the value in effect before, "" for
	// none. New is a key the running build does not know, Gone one the new file no longer has.
	SettingChange struct {
		ConfigRow `tstype:",extends"`

		Feature string `json:"feature"`
		Was     string `json:"was"`
		New     bool   `json:"new,omitempty"`
		Gone    bool   `json:"gone,omitempty"`
	}

	// ProposalSetting is a recommendation as the page shows it: Now the value in effect as the row is built, Doc what the
	// key means, the other texts the agent's own. Command and Args are the page command that sets a switch, "" for a key of
	// config.yml.
	ProposalSetting struct {
		Agent     string `json:"agent"`
		Key       string `json:"key"`
		Doc       string `json:"doc,omitempty"`
		Now       string `json:"now"`
		Value     string `json:"value"`
		Why       string `json:"why"`
		Reading   string `json:"reading"`
		Expect    string `json:"expect"`
		Risk      string `json:"risk"`
		ReadAfter string `json:"read_after"`

		Command string            `json:"command,omitempty"`
		Args    map[string]string `json:"args,omitempty"`
	}

	// Tree counts the lines a worktree adds and deletes against its fork; Dir and Branch name it as WorktreeRow does.
	Tree struct {
		Dir    string `json:"dir"`
		Branch string `json:"branch"`
		Adds   int    `json:"adds"`
		Dels   int    `json:"dels"`
	}

	CardFile struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
		At   int64  `json:"at"`
	}

	// JournalEvent is one line of a task's journal; Message is the delivery a note or an answer rode on, Files its uploads.
	JournalEvent struct {
		At      int64          `json:"at"`
		Kind    string         `json:"kind"`
		Text    string         `json:"text"`
		Who     string         `json:"who,omitempty"`
		Message int64          `json:"message,omitempty"`
		Files   []DeliveryFile `json:"files,omitempty"`
	}

	// DeliveryFile is an upload of a delivery, served at /patrol/api/delivery/{id}/file/{n} by its place in the list.
	DeliveryFile struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
	}

	Diff struct {
		Repo      string   `json:"repo"`
		Branch    string   `json:"branch"`
		Base      string   `json:"base"`
		Scope     Scope    `json:"scope"`
		Pushed    string   `json:"pushed,omitempty"`
		Commits   []Commit `json:"commits"`
		Dirty     bool     `json:"dirty"`
		Untracked []string `json:"untracked"`
		Patch     string   `json:"patch"`
		Truncated bool     `json:"truncated,omitempty"`
		// Proposed are an issue's proposed files, whose patches are in Patch.
		Proposed []Proposal `json:"proposed,omitempty"`
	}

	Commit struct {
		SHA     string `json:"sha"`
		Author  string `json:"author"`
		At      int64  `json:"at"`
		Subject string `json:"subject"`
	}

	// EpicView is a led epic's progress and its children in rank order; Design says its design of tasks waits.
	EpicView struct {
		Design   bool           `json:"design,omitempty"`
		Done     int            `json:"done"`
		Total    int            `json:"total"`
		Children []EpicChildRow `json:"children"`
	}

	// EpicChildRow is a child of a led epic; Card says it has a task card, Working that its status is the start status,
	// BlockedBy are its open blockers.
	EpicChildRow struct {
		Key       string   `json:"key"`
		URL       string   `json:"url,omitempty"`
		Summary   string   `json:"summary"`
		Status    string   `json:"status"`
		Assignee  string   `json:"assignee"`
		Mine      bool     `json:"mine,omitempty"`
		Working   bool     `json:"working,omitempty"`
		Done      bool     `json:"done,omitempty"`
		Card      bool     `json:"card,omitempty"`
		BlockedBy []string `json:"blocked_by"`
	}

	// DesignTask is a child task an epic design asks for.
	DesignTask struct {
		Name        string   `json:"name"`
		Summary     string   `json:"summary"`
		Description string   `json:"description"`
		After       []string `json:"after,omitempty"`
	}
)

const (
	SharerYou     Sharer = "you"
	SharerPlanner Sharer = "planner"
)

const (
	ScopeRound  Scope = "round"
	ScopeBranch Scope = "branch"
)
