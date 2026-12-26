package issues

type (
	// PatrolPull is an open pull request; Check is pending, running, passed or failed. Issue is the issue that takes it
	// with its State, SHA on main and newest Step's Result, zero with none; Stuck: it asks what to do, not for the decision.
	PatrolPull struct {
		Number int    `json:"number"`
		Title  string `json:"title"`
		Author string `json:"author"`
		URL    string `json:"url"`
		Check  string `json:"check"`
		Take   bool   `json:"take,omitempty"` // no issue holds it and the user has push right on origin
		Issue  int64  `json:"issue,omitempty"`
		State  string `json:"state,omitempty"`
		Step   string `json:"step,omitempty"`
		Result string `json:"result,omitempty"`
		SHA    string `json:"sha,omitempty"`
		Stuck  bool   `json:"stuck,omitempty"`
	}

	// PatrolRelease is the last release tag, the main commits since it (Subjects newest first), the next tags and the text
	// editor wrote for them.
	PatrolRelease struct {
		Tag      string       `json:"tag,omitempty"`
		Count    int          `json:"count"`
		Subjects []string     `json:"subjects,omitempty"`
		Patch    string       `json:"patch,omitempty"`
		Minor    string       `json:"minor,omitempty"`
		Run      *ReleaseRun  `json:"run,omitempty"`
		Text     *ReleaseText `json:"text,omitempty"`
	}

	// ReleaseText is editor's last try at the next release's text: State is started, written or failed, At is unix seconds.
	// Text is the newest written one, ID its event, Behind the main commits it lacks.
	ReleaseText struct {
		State  string `json:"state"`
		Why    string `json:"why,omitempty"`
		At     int64  `json:"at"`
		ID     int64  `json:"id,omitempty"`
		Text   string `json:"text,omitempty"`
		Behind int    `json:"behind,omitempty"`
	}

	// ReleaseRun is the last release run: State is started, refused, failed or pushed; Check is pending, running,
	// passed or failed once pushed, URL its GitHub link; At is unix seconds. Page is the GitHub Release's link.
	ReleaseRun struct {
		Tag       string `json:"tag"`
		SHA       string `json:"sha,omitempty"`
		State     string `json:"state"`
		Why       string `json:"why,omitempty"`
		Check     string `json:"check,omitempty"`
		URL       string `json:"url,omitempty"`
		Page      string `json:"page,omitempty"`
		PageWhy   string `json:"page_why,omitempty"`
		PageRetry bool   `json:"page_retry,omitempty"`
		Notes     string `json:"-"`
		At        int64  `json:"at"`
	}
)
