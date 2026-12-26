package errors

// The states of a hunt.
const (
	huntQueued  = "queued"
	huntRunning = "running"
	huntDone    = "done"
	huntFailed  = "failed"
)

type (
	// HuntView is the mechanic's weekly bug hunt: the open one, the newest ended ones, and the packages it read and did not.
	HuntView struct {
		Limit     int           `json:"limit"`
		Next      int64         `json:"next,omitempty"`
		Open      *HuntRun      `json:"open,omitempty"`
		Last      []HuntRun     `json:"last"`
		Checked   []HuntPackage `json:"checked"`
		Unchecked []HuntPackage `json:"unchecked"`
	}

	// HuntRun is one hunt; At is when it was queued, Started when its run began, both in unix seconds.
	HuntRun struct {
		ID       int64    `json:"id"`
		State    string   `json:"state"`
		Packages []string `json:"packages"`
		Lines    int      `json:"lines"`
		Head     string   `json:"head"`
		At       int64    `json:"at"`
		Started  int64    `json:"started,omitempty"`
		Ended    int64    `json:"ended,omitempty"`
		Run      int64    `json:"run,omitempty"`
		Result   string   `json:"result,omitempty"`
		Tokens   int64    `json:"tokens,omitempty"`
		Issues   []int64  `json:"issues,omitempty"`
	}

	// HuntPackage is one package: Read of its Files are checked, and Hunt is the last hunt that checked any of them.
	HuntPackage struct {
		Name  string   `json:"name"`
		Files int      `json:"files"`
		Lines int      `json:"lines"`
		Read  int      `json:"read"`
		Hunt  *HuntRun `json:"hunt,omitempty"`
	}
)
