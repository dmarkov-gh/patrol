package remote

// The states of the tailnet and the LAN entry; only the LAN one is closed, on another network.
const (
	StateOff     = "off"
	StateRunning = "running"
	StateFailed  = "failed"
	StateClosed  = "closed"
)

// OffStopped is why the tailnet entry is off once patrol finds Tailscale stopped.
const OffStopped = "tailscale-stopped"

// RemoteView is the remote block: the listener, serve's verdict on it and the commands that switch serve on and off.
type RemoteView struct { //nolint:revive // the page's type name
	State string `json:"state"`
	// Enabled is the user's switch of the tailnet entry.
	Enabled bool `json:"enabled"`
	// OffReason is OffStopped or empty.
	OffReason   string `json:"off_reason,omitempty"`
	Host        string `json:"host"`
	Addr        string `json:"addr"`
	Serve       string `json:"serve,omitempty"`
	ServeTarget string `json:"serve_target,omitempty"`
	Error       string `json:"error,omitempty"`
	On          string `json:"on"`
	Off         string `json:"off"`
	// Devices are the live paired phones and desktop browsers; a revoked one is gone.
	Devices []DeviceView `json:"devices"`
	Pairing PairingView  `json:"pairing"`
	LAN     LANView      `json:"lan"`
}

// LANView is the LAN certificate, its phone check and the LAN entry; never the leaf's key or the check's.
type LANView struct {
	Made     bool   `json:"made"`
	Name     string `json:"name,omitempty"`
	Ends     int64  `json:"ends,omitempty"`
	Expiring bool   `json:"expiring,omitempty"`
	// NameNow is the Mac's Bonjour name while no certificate is for it.
	NameNow string `json:"name_now,omitempty"`
	// CA is the CA certificate as base64 DER, Reveal the command that shows its file in Finder.
	CA     string        `json:"ca,omitempty"`
	Reveal string        `json:"reveal,omitempty"`
	Error  string        `json:"error,omitempty"`
	Check  *LANCheckView `json:"check,omitempty"`
	// Steps are those of the latest check, open or closed.
	Steps []LANStepView `json:"steps"`
	Entry LANEntryView  `json:"entry"`
}

// LANEntryView is the LAN entry: On is the user's switch, State off, running, closed or failed, Why the reason of the last
// two; Address is the page a phone opens, Listen the address and port it is served on.
type LANEntryView struct {
	On        bool   `json:"on"`
	State     string `json:"state"`
	Address   string `json:"address,omitempty"`
	Listen    string `json:"listen,omitempty"`
	Interface string `json:"interface,omitempty"`
	Why       string `json:"why,omitempty"`
}

// LANCheckView is the open phone check: the origin of its page and the sha256 of the key only the tab that opened it holds.
type LANCheckView struct {
	Origin string `json:"origin"`
	Until  int64  `json:"until"`
	SHA256 string `json:"sha256"`
}

// LANStepView is one step of a phone check: tls, page, register or assert, with the outcome ok or failed.
type LANStepView struct {
	Step    string `json:"step"`
	Outcome string `json:"outcome"`
	Error   string `json:"error,omitempty"`
	At      int64  `json:"at"`
}

// DeviceView is one paired phone or admitted desktop browser, by kind; times are unix seconds, Transport is a phone's,
// serve or lan, Until is when its token stops working unused, Passkey says whether it registered one and Push whether it
// turned notifications on.
type DeviceView struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"`
	Transport string `json:"transport,omitempty"`
	Name      string `json:"name"`
	Login     string `json:"login"`
	Node      string `json:"node"`
	Created   int64  `json:"created"`
	LastSeen  int64  `json:"last_seen"`
	Until     int64  `json:"until"`
	Passkey   bool   `json:"passkey"`
	Push      bool   `json:"push,omitempty"`
	PushError string `json:"push_error,omitempty"`
}

// PairingView is the open pairing: its transport, its end and the phone that claimed it; never its key or code.
type PairingView struct {
	Open      bool       `json:"open"`
	Transport string     `json:"transport,omitempty"`
	Expires   int64      `json:"expires,omitempty"`
	Claim     *ClaimView `json:"claim,omitempty"`
}

// ClaimView is the phone that claimed the pairing: the address it came from and its Tailscale login, empty on the LAN,
// where Name, the browser's, tells it.
type ClaimView struct {
	ID    string `json:"id"`
	Login string `json:"login"`
	Node  string `json:"node"`
	Name  string `json:"name"`
	At    int64  `json:"at"`
}
