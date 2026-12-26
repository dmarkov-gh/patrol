package db

// The ways to a target.
const (
	wayPod    = "pod"
	waySSH    = "ssh"
	wayDirect = "direct"
)

type (
	// QueriesView is the targets, the access kept open, the running queries and the last ended ones; it holds no SQL, host
	// or credential, as the board reaches phones.
	QueriesView struct {
		Targets []TargetView `json:"targets"`
		Open    []OpenView   `json:"open"`
		Running []QueryView  `json:"running"`
		Last    []QueryView  `json:"last"`
	}

	// TargetView is one configured target; Status and At are its newest query's, empty for none.
	TargetView struct {
		Name    string `json:"name"`
		Way     string `json:"way"`
		Running int    `json:"running"`
		Status  string `json:"status,omitempty"`
		At      int64  `json:"at,omitempty"`
	}

	// OpenView is a target's access kept for one session, "" for the user, until Until in unix seconds.
	OpenView struct {
		ID      int64  `json:"id"`
		Target  string `json:"target"`
		Session string `json:"session,omitempty"`
		Who     string `json:"who"`
		Until   int64  `json:"until"`
	}

	// QueryView is one query; At is in unix seconds, Wait and Run in milliseconds.
	QueryView struct {
		ID      int64  `json:"id"`
		Call    int64  `json:"call,omitempty"`
		At      int64  `json:"at"`
		Target  string `json:"target"`
		Who     string `json:"who"`
		Session string `json:"session,omitempty"`
		Task    string `json:"task,omitempty"`
		Status  string `json:"status"`
		Wait    int64  `json:"wait"`
		Run     int64  `json:"run"`
		Rows    int    `json:"rows"`
	}
)
