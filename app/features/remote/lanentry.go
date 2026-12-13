package remote

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"patrol/sdk"
	"patrol/sdk/journal"
	sdkremote "patrol/sdk/remote"
)

// The page commands that switch the LAN entry on and off, on the desktop page only.
const (
	CmdLANOn  = "remote-lan-on"
	CmdLANOff = "remote-lan-off"
)

const (
	// problemEntry is the job problem of the LAN entry's port or switch failing.
	problemEntry = Name + "-lan-entry"

	// entryEvery is how often the network is checked, and entryFresh how old a passed check lets a connection in.
	entryEvery = 5 * time.Second
	entryFresh = 10 * time.Second

	whyOff   = "turned off"
	whyMoved = "this Mac is on another network"

	keyInterface = "interface"
)

var errEntryOn = errors.New("the LAN entry is on and holds the port; turn it off first")

// lanEntry is the LAN entry: while its switch is on, the page for paired phones on the network it was turned on in.
type lanEntry struct {
	l *lan
	// forget forgets the phones paired on the LAN.
	forget func(ctx context.Context) error
	every  time.Duration

	woken chan struct{}
	// opened hands a port to the loop, which serves it.
	opened chan *entryPort
	// checked is when the network last passed, in wall clock nanoseconds: the monotonic clock stands still in sleep.
	checked atomic.Int64

	// port is the open one, guarded by lan.cmd.
	port *entryPort
}

// entryPort is one open port of the entry; why, set before close, says why it closed.
type entryPort struct {
	sdkremote.LANSide

	ln     net.Listener
	on     sdkremote.LANNet
	closed chan struct{}
	done   chan struct{}
	close  func()
	why    string
}

func newLANEntry(l *lan, forget func(context.Context) error) *lanEntry {
	return &lanEntry{l: l, forget: forget, every: entryEvery, woken: make(chan struct{}, 1), opened: make(chan *entryPort)}
}

// wake has the loop check the entry now.
func (e *lanEntry) wake() {
	select {
	case e.woken <- struct{}{}:
	default:
	}
}

// fresh says the network passed a check at most entryFresh ago; a stale check wakes the loop.
func (e *lanEntry) fresh() bool {
	age := time.Duration(e.l.now().UnixNano() - e.checked.Load())
	if age >= 0 && age <= entryFresh {
		return true
	}

	e.wake()

	return false
}

// show puts v into the block and says whether it is new.
func (e *lanEntry) show(v *LANEntryView) bool {
	if e.l.board().Entry == *v {
		return false
	}

	e.l.update(func(old *LANView) { old.Entry = *v })

	return true
}

// turnOn runs `remote-lan-on`: it opens the port itself, so a taken one is the command's error, then saves the switch.
func (e *lanEntry) turnOn(ctx context.Context) error {
	e.l.cmd.Lock()
	defer e.l.cmd.Unlock()

	if e.running() {
		return nil
	}

	cert, on, err := e.l.ready(ctx)
	if err != nil {
		return err
	}

	gw, err := sdkremote.ReadLANGateway(ctx, e.l.scutil, on.Name)
	if err != nil {
		return fmt.Errorf("the LAN entry stays off: %w", err)
	}

	e.checked.Store(e.l.now().UnixNano())
	e.l.stop()

	p, err := e.listen(ctx, cert, on)
	if err != nil {
		return err
	}

	if err = sdkremote.SaveLANSwitch(e.l.dir, sdkremote.LANSwitch{Interface: on.Name, Gateway: gw.IP, MAC: gw.MAC,
		At: e.l.now().Unix()}); err != nil {
		_ = p.ln.Close()

		return err
	}

	return e.hand(ctx, p)
}

// turnOff runs `remote-lan-off`; the paired phones stay.
func (e *lanEntry) turnOff() error {
	e.l.cmd.Lock()
	defer e.l.cmd.Unlock()

	return e.drop(whyOff)
}

// drop closes the port for why and drops the switch; the caller holds lan.cmd.
func (e *lanEntry) drop(why string) error {
	e.shut(why)

	if err := sdkremote.DropLANSwitch(e.l.dir); err != nil {
		return err
	}

	e.l.h.Dismiss(problemEntry)
	e.show(&LANEntryView{State: StateOff})

	return nil
}

func (e *lanEntry) running() bool {
	if e.port == nil {
		return false
	}

	select {
	case <-e.port.done:
		return false
	default:
		return true
	}
}

// shut closes the open port for why and waits until it is free.
func (e *lanEntry) shut(why string) {
	if !e.running() {
		return
	}

	e.port.why = why
	e.port.close()
	<-e.port.done

	e.port = nil
}

func (e *lanEntry) listen(ctx context.Context, cert *sdkremote.LANCert, on sdkremote.LANNet) (*entryPort, error) {
	ln, port, err := e.l.bind(ctx, on)
	if err != nil {
		return nil, fmt.Errorf("the LAN entry: %w", err)
	}

	p := &entryPort{ln: ln, on: on, closed: make(chan struct{}), done: make(chan struct{}),
		Cert: cert, Port: port, Net: on.Addr.Masked(), Own: e.l.own, Open: e.fresh}
	p.close = sync.OnceFunc(func() { close(p.closed) })

	return p, nil
}

// hand gives p to the loop and shows it.
func (e *lanEntry) hand(ctx context.Context, p *entryPort) error {
	select {
	case e.opened <- p:
	case <-ctx.Done():
		_ = p.ln.Close()

		return fmt.Errorf("open the LAN entry: %w", ctx.Err())
	}

	e.port = p

	e.l.h.Dismiss(problemEntry)
	e.show(&LANEntryView{On: true, State: StateRunning, Address: "https://" + p.Host(), Listen: p.ln.Addr().String(), Interface: p.on.Name})

	return nil
}

// loop checks the entry now, on a wake and every e.every, and serves its ports, until ctx ends.
func (e *lanEntry) loop(ctx context.Context) {
	tick := time.NewTicker(e.every)
	defer tick.Stop()

	var wg sync.WaitGroup
	defer wg.Wait()

	// Apart from the checks, which hold lan.cmd as the command that hands over a port does.
	wg.Go(func() {
		for {
			select {
			case <-ctx.Done():
				return
			case p := <-e.opened:
				wg.Go(func() { e.serve(ctx, p) })
			}
		}
	})

	for {
		e.check(ctx)

		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-e.woken:
		}
	}
}

// serve answers the phones on p until it is closed or ctx ends, and journals both ends.
func (e *lanEntry) serve(ctx context.Context, p *entryPort) {
	defer close(p.done)

	var wg sync.WaitGroup
	defer wg.Wait()

	sctx, cancel := context.WithCancel(ctx)
	defer cancel()

	wg.Go(func() {
		select {
		case <-p.closed:
			cancel()
		case <-sctx.Done():
		}
	})

	rctx := context.WithoutCancel(ctx)
	addr := p.ln.Addr().String()

	e.l.record(rctx, &journal.Event{Kind: sdkremote.KindLANUp, Actor: actor,
		Text:    fmt.Sprintf("the LAN entry listens on %s for %s", addr, p.Host()),
		Payload: journal.JSON(map[string]string{keyHost: p.Host(), keyAddr: addr, keyInterface: p.on.Name})})

	err := e.l.h.Web().ServeLAN(sctx, p.ln, &p.LANSide)

	why := "patrol stopped"

	select {
	case <-p.closed:
		why = p.why
	default:
		if ctx.Err() == nil {
			why = fmt.Sprintf("the port ended by itself: %v", err)
		}
	}

	e.l.record(rctx, &journal.Event{Kind: sdkremote.KindLANDown, Actor: actor, Text: "the LAN entry is closed: " + why,
		Payload: journal.JSON(map[string]string{keyReason: why})})
}

// check opens, keeps or closes the port as the switch, the certificate and the network say.
func (e *lanEntry) check(ctx context.Context) {
	e.l.cmd.Lock()
	defer e.l.cmd.Unlock()

	sw, on, err := sdkremote.ReadLANSwitch(e.l.dir)
	_, off := sdk.FeatureUserOff(ctx, e.l.h.Store(Name).Read())[Name]

	switch {
	case ctx.Err() != nil:
		return
	case off:
		if err = e.drop("the remote feature is off"); err != nil {
			e.fail(ctx, err)
		}

		return
	case err != nil:
		e.shut(err.Error())
		e.fail(ctx, err)

		return
	case !on:
		e.shut(whyOff)
		e.l.h.Dismiss(problemEntry)
		e.show(&LANEntryView{State: StateOff})

		return
	}

	cert, n, why := e.fits(ctx, &sw)

	switch {
	case ctx.Err() != nil:
		return
	case why != "":
		e.shut(why)
		e.l.h.Dismiss(problemEntry)

		if why == whyMoved {
			why += ". Opens again on the one it was turned on in."
		}

		e.show(&LANEntryView{On: true, State: StateClosed, Interface: sw.Interface, Why: why})

		return
	}

	e.checked.Store(e.l.now().UnixNano())

	if e.running() && e.port.on.Addr == n.Addr {
		return
	}

	e.shut("the address changed to " + n.Addr.Addr().String())
	e.reopen(ctx, cert, n)
}

func (e *lanEntry) reopen(ctx context.Context, cert *sdkremote.LANCert, on sdkremote.LANNet) {
	p, err := e.listen(ctx, cert, on)
	if err == nil {
		err = e.hand(ctx, p)
	}

	if err != nil && ctx.Err() == nil {
		e.fail(ctx, err)
	}
}

// fail shows err, which the next check may clear, and raises it as a job problem once.
func (e *lanEntry) fail(ctx context.Context, err error) {
	if e.show(&LANEntryView{On: true, State: StateFailed, Why: err.Error()}) {
		e.l.h.Failf(ctx, problemEntry, "remote: %v", err)
	}
}

// fits is the certificate and the interface to listen with, or why the port stays closed: this is not the network the
// entry was turned on in, or no certificate is valid for this Mac.
func (e *lanEntry) fits(ctx context.Context, sw *sdkremote.LANSwitch) (cert *sdkremote.LANCert, on sdkremote.LANNet, why string) {
	cert, err := sdkremote.LANRead(e.l.dir)
	if err != nil {
		return nil, on, err.Error()
	}

	if err = e.l.valid(cert); err != nil {
		return nil, on, err.Error()
	}

	if e.l.iface != "" && e.l.iface != sw.Interface {
		return nil, on, "remote.lan_interface is now " + e.l.iface + ", the entry was turned on for " + sw.Interface
	}

	nets, err := e.l.interfaces()
	if err != nil {
		return nil, on, err.Error()
	}

	if on, err = pickInterface(sw.Interface, nets, netip.Addr{}); err != nil {
		return nil, on, "no private IPv4 address on " + sw.Interface
	}

	gw, err := sdkremote.ReadLANGateway(ctx, e.l.scutil, sw.Interface)
	if err != nil {
		return nil, on, err.Error()
	}

	if gw.IP != sw.Gateway || gw.MAC != sw.MAC {
		return nil, on, whyMoved
	}

	return cert, on, ""
}
