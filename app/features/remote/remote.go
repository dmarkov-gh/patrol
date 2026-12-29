// Package remote is the remote feature: the page's entries for the phones the user paired, a loopback listener `tailscale
// serve` forwards the tailnet to and the LAN entry; and the LAN certificate with the phone check.
package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"patrol/sdk"
	"patrol/sdk/journal"
	"patrol/sdk/page"
	"patrol/sdk/proc"
	sdkremote "patrol/sdk/remote"
	"patrol/sdk/store"
)

// Name is the remote feature; KeyRemote its board key and JobRemote its loop.
const (
	Name      = "remote"
	KeyRemote = "remote"
	JobRemote = "remote"
)

// The page commands of the tailnet entry's switch.
const (
	CmdTailnetOn  = "remote-tailnet-on"
	CmdTailnetOff = "remote-tailnet-off"
)

const (
	featurePage = "page"
	keyHost     = "host"
	keyAddr     = "addr"
	pageTailnet = "tailnet"
	pageLAN     = "lan"
	pageDesktop = "desktop"
	routePatrol = "patrol"
	actor       = "patrol"

	// The item kind and the row kind of an issue's question, which the deputy may answer.
	itemIssue    = "issue"
	kindQuestion = "question"

	kindOff     = "feature.off"
	kindOn      = "feature.on"
	subSwitched = "remote-switch"
	subOn       = "remote-switch-on"
	keyFeature  = "feature"
	keyReason   = "reason"
	keyLogin    = "login"
	keyNode     = "node"
	keyClaim    = "claim"
	keyID       = "id"
	keyVia      = "transport"
	devices     = "remote_devices"
	tablePush   = "remote_push"
	tableKey    = "remote_push_key"
	tableRow    = "remote_push_row"
	// notifyEvery is how often the waiting rows are looked at, and presentWithin how long after the page's last beat the
	// user counts as on it.
	notifyEvery   = 10 * time.Second
	presentWithin = 2 * time.Minute
	// tailnetOff is the file under the run directory that keeps the tailnet entry off; none means on.
	tailnetOff = "remote-tailnet-off"

	// problemServe is the job problem of serve not forwarding the host to the listener.
	problemServe = Name + "-serve"
	// statusEvery is how often a running listener asks serve where it forwards.
	statusEvery = time.Minute
	// problemUnserve is the job problem of serve staying on after the listener closed.
	problemUnserve = Name + "-unserve"
	// disableWithin bounds the serve removal at teardown.
	disableWithin = 10 * time.Second
)

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 105

	return sdk.Entry{
		Caps:   []sdk.Capability{sdk.CapStoreOwn, sdk.CapStoreRead},
		Order:  order,
		What:   "The page for the user's phones on the tailnet, behind tailscale serve, and on the home network",
		Icon:   sdk.IconKeyRound,
		Parent: featurePage,
		Needs:  []string{featurePage},
		Pages:  []string{pageTailnet, pageLAN, pageDesktop},
		Publishes: []sdk.Publish{
			{Kind: sdkremote.KindUp, Keys: []string{keyHost, keyAddr}},
			{Kind: sdkremote.KindDown},
			{Kind: sdkremote.KindRefused, Keys: []string{keyHost, "origin", "path", keyReason, "headers", keyNode, keyVia, "last"}},
			{Kind: sdkremote.KindPair, Keys: []string{"expires"}},
			{Kind: sdkremote.KindClaim, Keys: []string{keyVia, keyLogin, keyNode, keyClaim}},
			{Kind: sdkremote.KindPaired, Keys: []string{keyID, "kind", keyVia, keyLogin, keyNode, "name"}},
			{Kind: sdkremote.KindPairEnd, Keys: []string{keyReason, keyClaim}},
			{Kind: sdkremote.KindForgot, Keys: []string{keyID, keyLogin, "by"}},
			{Kind: sdkremote.KindAct, Keys: []string{"action", "target", keyOutcome, keyID, "device", keyLogin, keyNode, keyVia}},
			{Kind: sdkremote.KindPasskey, Keys: []string{keyID, keyLogin, keyNode}},
			{Kind: sdkremote.KindPush, Keys: []string{keyID, keyOutcome, "status", "what", "rows", "groups"}},
			{Kind: sdkremote.KindLANCheck, Keys: []string{keyStep, keyOutcome, keyCheck, keyError}},
			{Kind: sdkremote.KindLANUp, Keys: []string{keyHost, keyAddr, keyInterface}},
			{Kind: sdkremote.KindLANDown, Keys: []string{keyReason}},
		},
		Hears: []sdk.Hear{
			{Kind: kindOff, Match: []string{keyFeature}, By: subSwitched},
			{Kind: kindOn, Match: []string{keyFeature}, By: subOn},
		},
	}
}

// Host is what the module reads of the core.
type Host interface {
	sdk.CoreHost
	Web() *page.Server
	Live(feature string) bool
	// DeputyKeeps says the deputy still has the issue's question ask, waiting since since.
	DeputyKeeps(ctx context.Context, ask, since int64) bool
}

// Transport is how the tailnet reaches the listener: the guard of a request, whether Tailscale is stopped, where serve
// forwards, the commands that switch serve on and off (shown on the page) and Enable and Disable, which run them.
type Transport interface {
	Refuse(r *http.Request) string
	Stopped(ctx context.Context) bool
	Status(ctx context.Context) (sdkremote.ServeVerdict, error)
	Commands() (on, off string)
	Enable(ctx context.Context) error
	Disable(ctx context.Context) error
}

type runner = sdkremote.Runner

// serve is the tailscale-serve transport.
type serve struct {
	cli, host, addr string
	refuse          sdkremote.Refuse
	run             runner
}

func newServe(sec *Section, run runner) *serve {
	return &serve{cli: sec.CLI, host: sec.Host, addr: sec.Addr, refuse: sdkremote.ServeRefusal(sec.Host), run: run}
}

func (s *serve) Refuse(r *http.Request) string { return s.refuse(r) }

// Stopped says the user disconnected Tailscale; a status that cannot be read is not stopped.
func (s *serve) Stopped(ctx context.Context) bool {
	out, err := s.run(ctx, append(proc.Environ(), "TAILSCALE_BE_CLI=1"), s.cli, "status", "--json", "--peers=false")
	if err != nil {
		return false
	}

	var st map[string]any

	return json.Unmarshal(out, &st) == nil && st["BackendState"] == "Stopped"
}

// Status reads `serve status --json`;TAILSCALE_BE_CLI makes the macOS app's binary act as the CLI.
func (s *serve) Status(ctx context.Context) (sdkremote.ServeVerdict, error) {
	out, err := s.run(ctx, append(proc.Environ(), "TAILSCALE_BE_CLI=1"), s.cli, "serve", "status", "--json")
	if err != nil {
		return sdkremote.ServeVerdict{Verdict: sdkremote.VerdictUnknown}, fmt.Errorf("%s serve status: %w", s.cli, err)
	}

	return sdkremote.ReadServeStatus(out, s.host, s.addr), nil
}

func (s *serve) Commands() (on, off string) {
	return s.cli + " serve --bg --https=443 http://" + s.addr, s.cli + " serve --https=443 off"
}

// Enable makes serve forward the host to the addr.
func (s *serve) Enable(ctx context.Context) error {
	return s.exec(ctx, "serve", "--bg", "--https=443", "http://"+s.addr)
}

// Disable removes serve's forward of port 443.
func (s *serve) Disable(ctx context.Context) error {
	return s.exec(ctx, "serve", "--https=443", "off")
}

func (s *serve) exec(ctx context.Context, args ...string) error {
	out, err := s.run(ctx, append(proc.Environ(), "TAILSCALE_BE_CLI=1"), s.cli, args...)
	if err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}

		return err
	}

	return nil
}

// Remote is the module over h and its section.
type Remote struct {
	h   Host
	sec *Section
	t   Transport

	// switched hears the user's switch of the feature or of the tailnet entry.
	switched chan struct{}
	devices  *sdkremote.Devices
	lan      *lan
	offMark  string
	// every is how often serve is checked, statusEvery outside tests.
	every time.Duration
	// leftover says unserve left serve's config in place, Tailscale being stopped.
	leftover bool

	mu   sync.Mutex
	view RemoteView
}

// New is the module over h and the run directory; a nil sec is the default section, which keeps the tailnet entry off.
func New(h Host, sec *Section, run string) *Remote {
	if sec == nil {
		sec = DefaultSection()
	}

	t := newServe(sec, proc.OutputEnv)
	on, off := t.Commands()

	r := &Remote{h: h, sec: sec, t: t, switched: make(chan struct{}, 1), offMark: filepath.Join(run, tailnetOff), every: statusEvery,
		view: RemoteView{State: StateOff, Host: sec.Host, Addr: sec.Addr, On: on, Off: off}}

	write, read := func() sdkremote.TxQuerier { return h.Store(Name).Write() }, func() store.Querier { return h.Store(Name).Read() }
	r.devices = sdkremote.NewDevices(sdkremote.SQLDevices(write, read), r.record, func() { h.Push(KeyRemote) }, time.Now)
	r.devices.SetWindow(time.Duration(sec.ConfirmMinutes) * time.Minute)
	r.devices.SetPush(sdkremote.SQLPush(write, read), sec.PushContact,
		func(ctx context.Context) bool { return r.on(ctx) && r.View().State == StateRunning })
	r.lan = newLAN(h, sec, run, r.devices, r.record)

	if w := h.Web(); w != nil {
		w.SetDevices(r.devices, sdkremote.ServeTransport(sec.Host))
	}

	return r
}

// Declaration is the module with no run bound.
func Declaration() sdk.Module {
	match := map[string][]string{keyFeature: {Name}}

	return sdk.Module{Name: Name, Feature: Row(), Section: func() any { return DefaultSection() },
		Keeps: sdk.Owned{Tables: []string{devices, tablePush, tableKey, tableRow}, Entries: []string{".run/" + lanDir, ".run/" + tailnetOff}},
		Commands: []sdk.Command{
			sdk.PageCommand(CmdTailnetOn).MacOnly(), sdk.PageCommand(CmdTailnetOff).MacOnly(),
			sdk.PageCommand(CmdLANMake).MacOnly(), sdk.PageCommand(CmdLANRemove).MacOnly(),
			sdk.PageCommand(CmdLANCheck, sdk.Field("sha256", sdk.ArgDigest)).MacOnly(),
			sdk.PageCommand(CmdLANOn).MacOnly(), sdk.PageCommand(CmdLANOff).MacOnly(),
		},
		Jobs: []sdk.Job{{ID: JobRemote, Rank: 450, Class: sdk.JobClassLoop, Label: "Remote",
			Does: []string{
				"listens on remote.addr",
				"serves paired phones",
				"reads tailscale serve status",
				"turns tailscale serve on and off",
				"checks the LAN certificate",
				"serves paired phones on the LAN",
			}}},
		Subscriptions: []sdk.Subscription{
			{Name: subSwitched, Kind: kindOff, Match: match},
			{Name: subOn, Kind: kindOn, Match: match},
		},
		Sections: []sdk.BoardSection{{Key: KeyRemote, Routes: []string{routePatrol}, Keeper: true, View: RemoteView{}}},
		Switches: []sdk.Switch{
			{Key: keySwitchTailnet, Doc: "Whether paired phones open the page through tailscale serve; it needs remote.host",
				Default: sdk.StateOn, Store: ".run/" + tailnetOff,
				Values: []sdk.Choice{{Value: sdk.StateOn, Command: CmdTailnetOn}, {Value: sdk.StateOff, Command: CmdTailnetOff}}},
			{Key: keySwitchLAN, Doc: "Whether paired phones open the page on the home network; it needs the LAN certificate",
				Default: sdk.StateOff, Store: ".run/" + lanDir + "/entry.json",
				Values: []sdk.Choice{{Value: sdk.StateOn, Command: CmdLANOn}, {Value: sdk.StateOff, Command: CmdLANOff}}},
		},
		Links: []sdk.SettingLink{{Key: "remote-devices", Doc: "The phones paired to the tailnet and LAN entries",
			To: "#/patrol/feature/remote#page-tailnet"}},
	}
}

// The keys of the feature's switches.
const (
	keySwitchTailnet = "remote-tailnet"
	keySwitchLAN     = "remote-lan"
)

// Module is Declaration with the loop, the command runs, the subscriptions and the section's build set.
func (r *Remote) Module() sdk.Module {
	m := Declaration()
	m.Jobs[0].Run = r.run

	runs := map[string]func(context.Context, string) error{
		CmdTailnetOn:  func(ctx context.Context, _ string) error { return r.turnTailnet(ctx, true) },
		CmdTailnetOff: func(ctx context.Context, _ string) error { return r.turnTailnet(ctx, false) },
		CmdLANMake:    func(ctx context.Context, _ string) error { return r.lan.make(ctx) },
		CmdLANRemove:  func(ctx context.Context, _ string) error { return r.lan.remove(ctx) },
		CmdLANCheck:   r.lan.open,
		CmdLANOn:      func(ctx context.Context, _ string) error { return r.lan.entry.turnOn(ctx) },
		CmdLANOff:     func(context.Context, string) error { return r.lan.entry.turnOff() },
	}

	for i := range m.Commands {
		run := runs[m.Commands[i].Name]
		m.Commands[i].Run = func(ctx context.Context, arg string) (bool, error) { return false, run(ctx, arg) }
	}

	for i := range m.Subscriptions {
		off := m.Subscriptions[i].Kind == kindOff
		m.Subscriptions[i].Run = func(ctx context.Context, tx store.Querier, _ *journal.Event) error {
			var err error

			if off {
				r.lan.off()
				// Written here too: a quick off and on would leave the loop nothing to see.
				err = errors.Join(r.markOff(""), r.devices.DropPush(ctx, tx))
			}

			r.lan.entry.wake()
			r.wake()

			return err
		}
	}

	m.Sections[0].Build = func(ctx context.Context) (any, error) { return r.board(ctx) }

	set := map[string]func(context.Context) (bool, error){keySwitchTailnet: r.tailnetSet, keySwitchLAN: r.lanSet}
	for i := range m.Switches {
		m.Switches[i].IsSet = set[m.Switches[i].Key]
	}

	return m
}

// View is the remote block.
func (r *Remote) View() RemoteView {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.view
}

// board is the remote block with the devices, the pairing and the LAN part.
func (r *Remote) board(ctx context.Context) (RemoteView, error) {
	v := r.View()
	v.LAN = r.lan.board()
	v.Enabled = r.enabled()

	if !v.Enabled {
		// An unreadable marker names no reason.
		if why, err := os.ReadFile(r.offMark); err == nil && string(why) == OffStopped {
			v.OffReason = OffStopped
		}
	}

	dv, err := r.devices.View(ctx)
	if err != nil {
		return v, fmt.Errorf("remote devices: %w", err)
	}

	v.Devices = make([]DeviceView, 0, len(dv.Devices))
	for i := range dv.Devices {
		d := &dv.Devices[i]
		v.Devices = append(v.Devices, DeviceView{ID: d.ID, Kind: d.Kind, Transport: string(d.Transport), Name: d.Name, Login: d.Login,
			Node: d.Node, Created: d.Created, LastSeen: d.LastSeen, Until: d.Until().Unix(),
			Passkey: d.HasPasskey()})

		if state, ok := dv.Pushed[d.ID]; ok {
			last := &v.Devices[len(v.Devices)-1]
			last.Push, last.PushError = true, state.Failed
		}
	}

	v.Pairing = PairingView{Open: dv.Pairing.Open, Transport: string(dv.Pairing.Transport), Expires: dv.Pairing.Expires}
	if c := dv.Pairing.Claim; c != nil {
		v.Pairing.Claim = &ClaimView{ID: c.ID, Login: c.Login, Node: c.Node, Name: c.Name, At: c.At}
	}

	return v, nil
}

// wake tells the loop the user switched the feature.
func (r *Remote) wake() {
	select {
	case r.switched <- struct{}{}:
	default:
	}
}

func (r *Remote) update(edit func(v *RemoteView)) {
	r.mu.Lock()
	edit(&r.view)
	r.mu.Unlock()

	r.h.Push(KeyRemote)
}

// on says remote is configured and neither the feature nor the tailnet entry is switched off by the user; a feature
// seen off switches the entry off.
func (r *Remote) on(ctx context.Context) bool {
	if _, off := sdk.FeatureUserOff(ctx, r.h.Store(Name).Read())[Name]; off {
		if err := r.markOff(""); err != nil {
			r.h.Failf(ctx, Name+"-switch", "%v", err)
		}

		return false
	}

	return r.sec.Host != "" && r.enabled()
}

// enabled is the user's switch of the tailnet entry; a marker that cannot be read means off.
func (r *Remote) enabled() bool {
	_, err := os.Stat(r.offMark)

	return errors.Is(err, fs.ErrNotExist)
}

// tailnetSet says the marker file keeps the user's or patrol's off.
func (r *Remote) tailnetSet(context.Context) (bool, error) {
	_, err := os.Stat(r.offMark)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("remote: read the tailnet entry's switch: %w", err)
	}

	return true, nil
}

func (r *Remote) lanSet(context.Context) (bool, error) {
	_, on, err := sdkremote.ReadLANSwitch(r.lan.dir)

	return on, err
}

// markOff switches the tailnet entry off; reason is OffStopped or empty.
func (r *Remote) markOff(reason string) error {
	if err := os.WriteFile(r.offMark, []byte(reason), 0o600); err != nil {
		return fmt.Errorf("remote: switch the tailnet entry off: %w", err)
	}

	return nil
}

// turnTailnet sets the user's switch of the tailnet entry, which stays off while Tailscale is stopped.
func (r *Remote) turnTailnet(ctx context.Context, on bool) error {
	switch {
	case !on:
		if err := r.markOff(""); err != nil {
			return err
		}
	case r.sec.Host == "":
		return errors.New("set remote.host in config.yml to turn the tailnet entry on")
	case r.t.Stopped(ctx):
		// No error: a failed command raises a job problem, and the block names the reason.
		if err := r.markOff(OffStopped); err != nil {
			return err
		}
	default:
		if err := os.Remove(r.offMark); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remote: switch the tailnet entry on: %w", err)
		}
	}

	r.h.Push(KeyRemote)
	r.wake()

	return nil
}

// run keeps the listener up while the tailnet entry is on and closed while it is off, and the LAN part beside it whatever
// remote.host is, until ctx ends.
func (r *Remote) run(ctx context.Context) error {
	var wg sync.WaitGroup
	defer wg.Wait()

	wg.Go(func() { r.lan.loop(ctx) })

	if r.sec.Host != "" && !r.on(ctx) {
		r.unserve(ctx)
	}

	tick := time.NewTicker(r.every)
	defer tick.Stop()

	for {
		if r.on(ctx) {
			r.serve(ctx)
		} else if r.View().State != StateOff {
			// Only a failed listen gets here, with serve still forwarding to the addr.
			r.unserve(ctx)
			r.off("")
		}

		if !r.await(ctx, tick.C) {
			return nil
		}
	}
}

// await waits for a switch, false once ctx ends; each tick retries an unserve a stopped Tailscale put off.
func (r *Remote) await(ctx context.Context, tick <-chan time.Time) bool {
	for {
		select {
		case <-ctx.Done():
			return false
		case <-r.switched:
			return true
		case <-tick:
			if r.leftover && !r.on(ctx) {
				r.unserve(ctx)
			}
		}
	}
}

func (r *Remote) off(failed string) {
	r.h.Dismiss(problemServe)
	r.update(func(v *RemoteView) {
		v.State, v.Serve, v.ServeTarget, v.Error = StateOff, "", "", failed
		if failed != "" {
			v.State = StateFailed
		}
	})
}

// serve listens on the addr until ctx ends or the user switches the entry off; a listen failure leaves it closed until the
// next switch.
func (r *Remote) serve(ctx context.Context) {
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var lc net.ListenConfig

	ln, err := lc.Listen(sctx, "tcp", r.sec.Addr)
	if err != nil {
		r.off(err.Error())
		r.h.Failf(ctx, Name, "remote: listen on %s: %v; a process holding it gets the phones' cookies: Forget every device",
			r.sec.Addr, err)

		return
	}

	r.h.Dismiss(Name)
	r.record(ctx, &journal.Event{Kind: sdkremote.KindUp, Actor: actor,
		Text:    fmt.Sprintf("the tailnet entry listens on %s for %s", r.sec.Addr, r.sec.Host),
		Payload: journal.JSON(map[string]string{keyHost: r.sec.Host, keyAddr: r.sec.Addr})})
	r.update(func(v *RemoteView) { v.State, v.Error = StateRunning, "" })

	// The listener outlives sctx until serve is removed, so no stranger takes the addr while serve points at it.
	lctx, lcancel := context.WithCancel(context.WithoutCancel(ctx))
	defer lcancel()

	var wg sync.WaitGroup

	wg.Go(func() { r.notify(sctx) })
	wg.Go(func() {
		r.watch(sctx, cancel)
		<-sctx.Done()
		r.unserve(ctx)
		lcancel()
	})

	err = r.h.Web().ServeTailnet(lctx, ln, sdkremote.TransportServe, r.t.Refuse)

	cancel()
	wg.Wait()

	r.record(context.WithoutCancel(ctx), &journal.Event{Kind: sdkremote.KindDown, Actor: actor,
		Text: "the tailnet entry is closed"})

	if err != nil && ctx.Err() == nil {
		r.off(err.Error())
		r.h.Failf(ctx, Name, "remote: %v", err)

		return
	}

	r.off("")
}

func (r *Remote) record(ctx context.Context, e *journal.Event) {
	if _, err := journal.Record(ctx, r.h.Store(Name).Write(), e); err != nil {
		r.h.Failf(ctx, Name+"-journal", "remote: journal %s: %v", e.Kind, err)
	}
}

// notify sends the phones the rows that wait for the user, until ctx ends.
func (r *Remote) notify(ctx context.Context) {
	tick := time.NewTicker(notifyEvery)
	defer tick.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}

		rows, err := sdkremote.Waiting(ctx, r.h.Store(Name).Read())
		if err == nil {
			r.hold(ctx, rows)

			web := r.h.Web()
			err = r.devices.Notify(ctx, rows, web != nil && web.UserSeen(presentWithin),
				sdkremote.ServeTransport(r.sec.Host))
		}

		if err != nil && ctx.Err() == nil {
			r.h.Failf(ctx, Name+"-push", "remote: notifications: %v", err)
		}
	}
}

// hold marks the rows no push goes for now: a switched-off feature's, and an issue question the deputy keeps.
func (r *Remote) hold(ctx context.Context, rows []sdkremote.Row) {
	for i := range rows {
		row := &rows[i]
		feature := row.Feature()
		row.Held = feature != "" && !r.h.Live(feature) ||
			row.ItemKind == itemIssue && row.Kind == kindQuestion && r.h.DeputyKeeps(ctx, row.ID, row.Since)
	}
}

// watch checks serve now and every r.every, and cancels the listener when the entry is switched off.
func (r *Remote) watch(ctx context.Context, cancel context.CancelFunc) {
	tick := time.NewTicker(r.every)
	defer tick.Stop()

	r.check(ctx)

	for {
		select {
		case <-ctx.Done():
			return
		case <-r.switched:
			if !r.on(ctx) {
				cancel()

				return
			}
		case <-tick.C:
			r.check(ctx)
		}
	}
}

// unserve removes serve when it forwards the host to our addr without Funnel; another target and Funnel are never
// touched. A stopped Tailscale refuses the removal, which is left for later. It outlives ctx's end.
func (r *Remote) unserve(ctx context.Context) {
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), disableWithin)
	defer cancel()

	if r.t.Stopped(c) {
		r.leftover = true

		return
	}

	v, err := r.t.Status(c)
	if err != nil || v.Verdict == sdkremote.VerdictUnknown {
		return
	}

	// Cleared only by a status that was read: a CLI that does not answer yet is asked again.
	r.leftover = false

	if v.Verdict != sdkremote.VerdictOK {
		return
	}

	if err := r.t.Disable(c); err != nil {
		r.h.Failf(c, problemUnserve, "remote: %v", err)

		return
	}

	r.h.Dismiss(problemUnserve)
}

// check puts serve's verdict into the block, enabling serve when it is missing; anything but ok is a job problem, the
// listener staying up. A stopped Tailscale switches the entry off instead.
func (r *Remote) check(ctx context.Context) {
	if r.t.Stopped(ctx) {
		if ctx.Err() != nil {
			return
		}

		if err := r.markOff(OffStopped); err != nil {
			r.h.Failf(ctx, Name+"-switch", "%v", err)

			return
		}

		r.h.Push(KeyRemote)
		r.wake()

		return
	}

	v, err := r.t.Status(ctx)
	if ctx.Err() != nil {
		return
	}

	if v.Verdict == sdkremote.VerdictMissing {
		if eerr := r.t.Enable(ctx); eerr != nil {
			if ctx.Err() == nil {
				r.update(func(view *RemoteView) { view.Serve, view.ServeTarget = v.Verdict, v.Target })
				r.h.Failf(ctx, problemServe, "remote: cannot enable tailscale serve: %v", eerr)
			}

			return
		}

		v, err = r.t.Status(ctx)
		if ctx.Err() != nil {
			return
		}
	}

	r.update(func(view *RemoteView) { view.Serve, view.ServeTarget = v.Verdict, v.Target })

	switch v.Verdict {
	case sdkremote.VerdictOK:
		r.h.Dismiss(problemServe)
	case sdkremote.VerdictMissing:
		r.h.Failf(ctx, problemServe, "remote: tailscale serve does not forward https://%s", r.sec.Host)
	case sdkremote.VerdictElsewhere:
		r.h.Failf(ctx, problemServe, "remote: tailscale serve forwards https://%s to %s, not to %s", r.sec.Host, v.Target,
			r.sec.Addr)
	case sdkremote.VerdictFunnel:
		r.h.Failf(ctx, problemServe, "remote: Funnel is on for %s, which puts the page on the internet", r.sec.Host)
	default:
		why := "not JSON"
		if err != nil {
			why = err.Error()
		}

		r.h.Failf(ctx, problemServe, "remote: cannot read tailscale serve status: %s", why)
	}
}
