// Package remote is the remote service a feature serves the page's entry points for a phone with, behind `tailscale serve`
// and on the LAN, and makes the LAN certificate and runs the phone check with.
package remote

import (
	"context"
	"net/netip"
	"time"

	"patrol/internal/bus"
	"patrol/internal/journal"
	"patrol/internal/remote"
	"patrol/internal/store"
)

type (
	// Refuse is the reason a tailnet request is refused.
	Refuse = remote.Refuse
	// TransportName names how a phone reaches the tailnet entry.
	TransportName = remote.TransportName
	// Transport is one way a phone reaches the tailnet entry.
	Transport = remote.Transport
	// ServeVerdict is whether serve forwards the host to the entry.
	ServeVerdict = remote.ServeVerdict
	// Devices admits the paired phones.
	Devices = remote.Devices
	// Device is one paired phone.
	Device = remote.Device
	// DeviceStore keeps the devices.
	DeviceStore = remote.DeviceStore
	// PushStore keeps the VAPID key and the phones' push subscriptions.
	PushStore = remote.PushStore
	// DevicesView is the device list and the pairing.
	DevicesView = remote.DevicesView
	// PairingView is the pairing as the desktop page shows it.
	PairingView = remote.PairingView
	// ClaimView is the claimer as the desktop page shows it.
	ClaimView = remote.ClaimView
	// TxQuerier is a write connection that runs a transaction.
	TxQuerier = remote.TxQuerier
	// LANCert is the certificate of the Mac's Bonjour name.
	LANCert = remote.LANCert
	// LANCheck is the phone check on that certificate.
	LANCheck = remote.LANCheck
	// LANStep is how one step of a phone check ended.
	LANStep = remote.LANStep
	// LANSide is a listener on the LAN, the phone check's or the LAN entry's.
	LANSide = remote.LANSide
	// LANNet is a network interface with its private IPv4 address.
	LANNet = remote.LANNet
	// LANGateway is what one network is told from another by.
	LANGateway = remote.LANGateway
	// LANSwitch is the LAN entry's switch with the network it was turned on in.
	LANSwitch = remote.LANSwitch
	// Runner runs a command and returns its output.
	Runner = remote.Runner
	// Scutil runs scutil with stdin as its commands.
	Scutil = remote.Scutil
)

// Row is a row that waits for the user's answer.
type Row = remote.Row

// Waiting is every row that waits for the user's answer, oldest first.
func Waiting(ctx context.Context, q store.Querier) ([]Row, error) {
	rows, err := bus.Waiting(ctx, q)
	if err != nil {
		return nil, err
	}

	out := make([]Row, len(rows))
	for i := range rows {
		w := &rows[i]
		out[i] = Row{ID: w.ID, Since: w.Since, Item: w.Item, Kind: w.Kind, ItemKind: w.ItemKind, Action: w.Action,
			Sender: w.Sender, Task: w.Task, Offer: w.Offer}
	}

	return out, nil
}

// LANNets are the interfaces with a private IPv4 address.
func LANNets() ([]LANNet, error) { return remote.LANNets() }

// OwnAddrs are the addresses of every interface of this Mac.
func OwnAddrs() ([]netip.Addr, error) { return remote.OwnAddrs() }

// ReadLANGateway is the gateway of iface's network service.
func ReadLANGateway(ctx context.Context, scutil Scutil, iface string) (LANGateway, error) {
	return remote.ReadLANGateway(ctx, scutil, iface)
}

// ReadLANSwitch reads the switch of dir, false while the LAN entry is off.
func ReadLANSwitch(dir string) (s LANSwitch, on bool, err error) { return remote.ReadLANSwitch(dir) }

// SaveLANSwitch turns the switch of dir on.
func SaveLANSwitch(dir string, s LANSwitch) error { return remote.SaveLANSwitch(dir, s) }

// DropLANSwitch turns the switch of dir off.
func DropLANSwitch(dir string) error { return remote.DropLANSwitch(dir) }

// ErrNoLANCert says no LAN certificate is made.
var ErrNoLANCert = remote.ErrNoLANCert

// LANCAFile is the name of the CA certificate's file.
const LANCAFile = remote.LANCAFile

// LANMake makes the LAN certificate for name in dir.
func LANMake(dir, name string, now time.Time) (*LANCert, error) {
	return remote.LANMake(dir, name, now)
}

// LANRead reads the LAN certificate of dir.
func LANRead(dir string) (*LANCert, error) { return remote.LANRead(dir) }

// LANRemove removes the LAN certificate with its dir.
func LANRemove(dir string) error { return remote.LANRemove(dir) }

// The journal kinds of the remote feature.
const (
	KindUp      = remote.KindUp
	KindDown    = remote.KindDown
	KindRefused = remote.KindRefused
	KindPair    = remote.KindPair
	KindClaim   = remote.KindClaim
	KindPaired  = remote.KindPaired
	KindPairEnd = remote.KindPairEnd
	KindForgot  = remote.KindForgot
	KindAct     = remote.KindAct
	KindPasskey = remote.KindPasskey
	KindPush    = remote.KindPush

	KindLANCheck = remote.KindLANCheck
	KindLANUp    = remote.KindLANUp
	KindLANDown  = remote.KindLANDown
)

// NewDevices is the device service over st.
func NewDevices(st DeviceStore, record func(context.Context, *journal.Event), changed func(), now func() time.Time) *Devices {
	return remote.NewDevices(st, record, changed, now)
}

// SQLDevices is the DeviceStore over `remote_devices`.
func SQLDevices(w func() TxQuerier, r func() store.Querier) DeviceStore {
	return remote.SQLDevices(w, r)
}

// SQLPush is the PushStore over `remote_push` and `remote_push_key`.
func SQLPush(w func() TxQuerier, r func() store.Querier) PushStore { return remote.SQLPush(w, r) }

// The verdicts on serve's status.
const (
	VerdictOK        = remote.VerdictOK
	VerdictMissing   = remote.VerdictMissing
	VerdictElsewhere = remote.VerdictElsewhere
	VerdictFunnel    = remote.VerdictFunnel
	VerdictUnknown   = remote.VerdictUnknown
)

// TransportServe is `tailscale serve` and TransportLAN patrol's own port on the home network.
const (
	TransportServe = remote.TransportServe
	TransportLAN   = remote.TransportLAN
)

// ServeTransport is the transport of serve forwarding host.
func ServeTransport(host string) Transport { return remote.ServeTransport(host) }

// ServeRefusal is the guard of requests serve forwards for host.
func ServeRefusal(host string) Refuse { return remote.ServeRefusal(host) }

// ReadServeStatus is the verdict on `tailscale serve status --json` for host forwarded to addr.
func ReadServeStatus(data []byte, host, addr string) ServeVerdict {
	return remote.ReadServeStatus(data, host, addr)
}
