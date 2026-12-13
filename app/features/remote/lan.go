package remote

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"patrol/sdk"
	"patrol/sdk/journal"
	"patrol/sdk/proc"
	sdkremote "patrol/sdk/remote"
)

// The page commands of the LAN certificate and its phone check.
const (
	CmdLANMake   = "remote-lan-make"
	CmdLANRemove = "remote-lan-remove"
	CmdLANCheck  = "remote-lan-check"
)

const (
	// lanDir is the certificate's directory under the run one; every session is denied it by name, even while it is absent.
	lanDir = "remote-lan"
	// problemLAN is the job problem of a certificate that ends soon or no longer fits the Mac.
	problemLAN = Name + "-lan"

	lanEvery   = time.Hour
	lanWarning = 30 * 24 * time.Hour
	lanLife    = 10 * time.Minute
	// lanEvents is how many steps of one check the journal keeps.
	lanEvents = 20
	// lanStop is remote-lan-check's argument that closes the open check.
	lanStop = "-"

	keyStep    = "step"
	keyOutcome = "outcome"
	keyCheck   = "check"
	keyError   = "error"
)

var (
	errLANOff       = errors.New("the remote feature is off")
	errLANEnded     = errors.New("the LAN certificate has ended; make a new one")
	errLANRenamed   = errors.New("the LAN certificate is for another Bonjour name")
	errLANInterface = errors.New("no interface for the LAN")
	errLANKey       = errors.New("want the sha256 of the check's key")

	plainPath = regexp.MustCompile(`^[A-Za-z0-9_./-]+$`)
)

// lan is the LAN certificate, the phone check on it, the LAN entry and the block's LAN part.
type lan struct {
	h          Host
	dir        string
	iface      string
	port       int
	run        runner
	scutil     sdkremote.Scutil
	interfaces func() ([]sdkremote.LANNet, error)
	// source is the address the default route leaves from, invalid without one.
	source func(ctx context.Context) netip.Addr
	own    func() ([]netip.Addr, error)
	now    func() time.Time
	life   time.Duration
	record func(ctx context.Context, e *journal.Event)
	entry  *lanEntry

	// opened hands a check to the loop, which serves it.
	opened chan *phoneCheck
	// cmd holds one command at a time.
	cmd sync.Mutex

	mu    sync.Mutex
	view  LANView
	check *phoneCheck
}

// phoneCheck is one open check; id is its start in unix milliseconds.
type phoneCheck struct {
	*sdkremote.LANCheck

	ln     net.Listener
	id     int64
	closed chan struct{}
	done   chan struct{}
	close  func()

	// logged and over are guarded by lan.mu.
	logged int
	over   bool
}

func newLAN(h Host, sec *Section, runDir string, devices *sdkremote.Devices, record func(context.Context, *journal.Event)) *lan {
	l := &lan{h: h, dir: filepath.Join(runDir, lanDir), iface: sec.LANInterface, port: sec.LANPort, run: proc.OutputEnv,
		interfaces: sdkremote.LANNets, source: routeSource, own: sdkremote.OwnAddrs, now: time.Now, life: lanLife, record: record,
		opened: make(chan *phoneCheck), view: LANView{Entry: LANEntryView{State: StateOff}}}
	l.scutil = func(ctx context.Context, stdin string) ([]byte, error) {
		return proc.OutputInput(ctx, proc.Environ(), stdin, "/usr/sbin/scutil")
	}
	l.entry = newLANEntry(l, func(ctx context.Context) error { return devices.ForgetTransport(ctx, sdkremote.TransportLAN) })

	return l
}

// board is the block's LAN part.
func (l *lan) board() LANView {
	l.mu.Lock()
	defer l.mu.Unlock()

	v := l.view
	v.Steps = append([]LANStepView{}, v.Steps...)

	return v
}

func (l *lan) update(edit func(v *LANView)) {
	l.mu.Lock()
	edit(&l.view)
	l.mu.Unlock()

	l.h.Push(KeyRemote)
}

// bonjour is the Mac's Bonjour name now.
func (l *lan) bonjour(ctx context.Context) (string, error) {
	out, err := l.run(ctx, proc.Environ(), "/usr/sbin/scutil", "--get", "LocalHostName")
	if err != nil {
		return "", fmt.Errorf("read the Bonjour name: %w", err)
	}

	return strings.ToLower(strings.TrimSpace(string(out))) + ".local", nil
}

// refresh reads the certificate and the Bonjour name into the view and raises or dismisses the job problem; an error is of
// the certificate, or of the name while a certificate is made.
func (l *lan) refresh(ctx context.Context) (*sdkremote.LANCert, error) {
	cert, err := sdkremote.LANRead(l.dir)
	name, nerr := l.bonjour(ctx)

	if cerr := ctx.Err(); cerr != nil {
		return nil, fmt.Errorf("read the LAN certificate: %w", cerr)
	}

	v := LANView{}

	switch {
	case errors.Is(err, sdkremote.ErrNoLANCert):
		v.NameNow = name
	case err != nil:
		v.NameNow, v.Error = name, err.Error()
	default:
		err = nerr

		v.Made, v.Name, v.Ends = true, cert.Name, cert.NotAfter.Unix()
		v.Expiring = cert.NotAfter.Sub(l.now()) <= lanWarning
		v.CA, v.Reveal = base64.StdEncoding.EncodeToString(cert.CA), "/usr/bin/open -R "+quoted(filepath.Join(l.dir, sdkremote.LANCAFile))

		if nerr != nil {
			v.Error = nerr.Error()
		} else if name != cert.Name {
			v.NameNow = name
		}
	}

	l.update(func(old *LANView) {
		v.Check, v.Steps, v.Entry = old.Check, old.Steps, old.Entry
		*old = v
	})
	l.entry.wake()

	switch {
	case errors.Is(err, sdkremote.ErrNoLANCert):
		l.h.Dismiss(problemLAN)
	case err != nil:
		l.h.Failf(ctx, problemLAN, "remote: %v", err)
	case v.NameNow != "":
		l.h.Failf(ctx, problemLAN, "remote: the LAN certificate is for %s, this Mac is now %s", v.Name, v.NameNow)
	case v.Expiring:
		l.h.Failf(ctx, problemLAN, "remote: the LAN certificate ends %s", cert.NotAfter.Format(time.DateOnly))
	default:
		l.h.Dismiss(problemLAN)
	}

	return cert, err
}

func quoted(path string) string {
	if plainPath.MatchString(path) {
		return path
	}

	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

// make makes the certificate for the Mac's Bonjour name in place of the old one, whose LAN phones it forgets: the old key
// may have leaked.
func (l *lan) make(ctx context.Context) error {
	l.cmd.Lock()
	defer l.cmd.Unlock()

	name, err := l.bonjour(ctx)
	if err != nil {
		return err
	}

	l.stop()

	if err := l.entry.drop("a new certificate was made"); err != nil {
		return err
	}

	if _, err := sdkremote.LANMake(l.dir, name, l.now()); err != nil {
		return err
	}

	return errors.Join(l.entry.forget(ctx), l.forget(ctx))
}

// remove removes the certificate and its key and forgets the LAN phones.
func (l *lan) remove(ctx context.Context) error {
	l.cmd.Lock()
	defer l.cmd.Unlock()

	l.stop()

	if err := l.entry.drop("the certificate was removed"); err != nil {
		return err
	}

	if err := sdkremote.LANRemove(l.dir); err != nil {
		return err
	}

	forgot := l.entry.forget(ctx)

	if err := l.forget(ctx); !errors.Is(err, sdkremote.ErrNoLANCert) {
		return errors.Join(forgot, err)
	}

	return forgot
}

// forget drops the steps of a check on the certificate before this one and refreshes the view.
func (l *lan) forget(ctx context.Context) error {
	l.update(func(v *LANView) { v.Steps = nil })

	_, err := l.refresh(ctx)

	return err
}

// open runs `remote-lan-check SHA256`: it listens, so a taken port is the command's error, and hands the check to the loop;
// lanStop closes the open one.
func (l *lan) open(ctx context.Context, arg string) error {
	l.cmd.Lock()
	defer l.cmd.Unlock()

	if arg == lanStop {
		l.stop()

		return nil
	}

	key, err := hex.DecodeString(arg)
	if err != nil || len(key) != sha256.Size {
		return errLANKey
	}

	if _, on, serr := sdkremote.ReadLANSwitch(l.dir); serr != nil {
		return serr
	} else if on {
		return errEntryOn
	}

	cert, on, err := l.ready(ctx)
	if err != nil {
		return err
	}

	l.stop()

	c, err := l.listen(ctx, cert, on)
	if err != nil {
		return err
	}

	c.Key = [sha256.Size]byte(key)

	return l.hand(ctx, c)
}

// ready is the certificate and the interface a listener on the LAN opens with now; an error while the feature is off, the
// certificate does not fit this Mac or no interface is picked.
func (l *lan) ready(ctx context.Context) (cert *sdkremote.LANCert, on sdkremote.LANNet, err error) {
	if _, off := sdk.FeatureUserOff(ctx, l.h.Store(Name).Read())[Name]; off {
		return nil, on, errLANOff
	}

	if cert, err = l.refresh(ctx); err != nil {
		return nil, on, err
	}

	if verr := l.valid(cert); verr != nil {
		return nil, on, verr
	}

	nets, err := l.interfaces()
	if err != nil {
		return nil, on, err
	}

	on, err = pickInterface(l.iface, nets, l.source(ctx))

	return cert, on, err
}

// valid says cert has not ended and is for the Bonjour name of the last refresh.
func (l *lan) valid(cert *sdkremote.LANCert) error {
	if !l.now().Before(cert.NotAfter) {
		return errLANEnded
	}

	if now := l.board().NameNow; now != "" && now != cert.Name {
		return fmt.Errorf("%w: it is for %s, this Mac is %s", errLANRenamed, cert.Name, now)
	}

	return nil
}

// bind listens on the one address of on and answers the port it got.
func (l *lan) bind(ctx context.Context, on sdkremote.LANNet) (net.Listener, int, error) {
	var lc net.ListenConfig

	ln, err := lc.Listen(ctx, "tcp4", netip.AddrPortFrom(on.Addr.Addr(), uint16(l.port)).String()) //nolint:gosec // Validate bounds it
	if err != nil {
		return nil, 0, fmt.Errorf("listen on the LAN: %w", err)
	}

	port := l.port
	if addr, ok := ln.Addr().(*net.TCPAddr); ok {
		port = addr.Port
	}

	return ln, port, nil
}

func (l *lan) listen(ctx context.Context, cert *sdkremote.LANCert, on sdkremote.LANNet) (*phoneCheck, error) {
	ln, port, err := l.bind(ctx, on)
	if err != nil {
		return nil, fmt.Errorf("the phone check: %w", err)
	}

	c := &phoneCheck{ln: ln, id: l.now().UnixMilli(), closed: make(chan struct{}), done: make(chan struct{})}
	c.close = sync.OnceFunc(func() { close(c.closed) })
	c.LANCheck = &sdkremote.LANCheck{Cert: cert, Port: port, Net: on.Addr.Masked(), Own: l.own, Now: l.now}

	return c, nil
}

// hand shows c as the open check and gives it to the loop.
func (l *lan) hand(ctx context.Context, c *phoneCheck) error {
	rctx := context.WithoutCancel(ctx)
	c.Report = func(s sdkremote.LANStep) { l.step(rctx, c, &s) }

	l.mu.Lock()
	l.check = c
	l.mu.Unlock()

	l.update(func(v *LANView) {
		v.Steps = nil
		v.Check = &LANCheckView{Origin: "https://" + net.JoinHostPort(c.Cert.Name, strconv.Itoa(c.Port)),
			Until: l.now().Add(l.life).Unix(), SHA256: hex.EncodeToString(c.Key[:])}
	})

	select {
	case l.opened <- c:
		return nil
	case <-ctx.Done():
		_ = c.ln.Close()
		l.drop(c)

		return fmt.Errorf("open the phone check: %w", ctx.Err())
	}
}

// stop closes the open check and waits until its port is free.
func (l *lan) stop() {
	l.mu.Lock()
	c := l.check
	l.mu.Unlock()

	if c != nil {
		c.close()
		<-c.done
	}
}

// off closes the open check without waiting for it.
func (l *lan) off() {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.check != nil {
		l.check.close()
	}
}

// drop takes the ended check c out of the view; its steps stay.
func (l *lan) drop(c *phoneCheck) {
	l.mu.Lock()

	c.over = true
	if l.check == c {
		l.check, l.view.Check = nil, nil
	}

	l.mu.Unlock()

	close(c.done)
	l.h.Push(KeyRemote)
}

// loop refreshes the certificate's state now and every lanEvery, serves the checks and runs the entry's loop, until ctx
// ends.
func (l *lan) loop(ctx context.Context) {
	tick := time.NewTicker(lanEvery)
	defer tick.Stop()

	var wg sync.WaitGroup
	defer wg.Wait()

	l.restore(ctx)

	_, _ = l.refresh(ctx)

	// After the refresh, which tells whether the certificate is for this Mac.
	wg.Go(func() { l.entry.loop(ctx) })

	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			_, _ = l.refresh(ctx)
		case c := <-l.opened:
			wg.Go(func() { l.serve(ctx, c) })
		}
	}
}

// serve answers c until its life passes, it is closed or ctx ends.
func (l *lan) serve(ctx context.Context, c *phoneCheck) {
	defer l.drop(c)

	var wg sync.WaitGroup
	defer wg.Wait()

	sctx, cancel := context.WithTimeout(ctx, l.life)
	defer cancel()

	wg.Go(func() {
		select {
		case <-c.closed:
			cancel()
		case <-sctx.Done():
		}
	})

	if err := c.Serve(sctx, c.ln); err != nil {
		l.h.Failf(ctx, Name, "remote: %v", err)
	}
}

// step puts a changed step of c into the view and the journal, at most lanEvents of them.
func (l *lan) step(ctx context.Context, c *phoneCheck, s *sdkremote.LANStep) {
	v := LANStepView{Step: s.Step, Outcome: s.Outcome, Error: s.Error, At: s.At.Unix()}

	l.mu.Lock()

	if c.over || l.check != c || !putStep(&l.view.Steps, &v) {
		l.mu.Unlock()

		return
	}

	c.logged++
	log := c.logged <= lanEvents

	l.mu.Unlock()

	if log {
		l.record(ctx, &journal.Event{Kind: sdkremote.KindLANCheck, Actor: actor, Text: "phone check: " + s.Step + " " + s.Outcome,
			Payload: journal.JSON(map[string]any{keyStep: s.Step, keyOutcome: s.Outcome, keyCheck: c.id, keyError: s.Error})})
	}

	l.h.Push(KeyRemote)
}

// putStep sets v among steps and says whether its outcome or error is new.
func putStep(steps *[]LANStepView, v *LANStepView) bool {
	i := slices.IndexFunc(*steps, func(s LANStepView) bool { return s.Step == v.Step })
	if i < 0 {
		*steps = append(*steps, *v)

		return true
	}

	old := (*steps)[i]
	(*steps)[i] = *v

	return old.Outcome != v.Outcome || old.Error != v.Error
}

// restore reads the steps of the last check back from the journal while a certificate is made.
func (l *lan) restore(ctx context.Context) {
	cert, err := sdkremote.LANRead(l.dir)
	if err != nil {
		return
	}

	events, err := journal.List(ctx, l.h.Store(Name).Read(),
		&journal.Query{Kinds: []string{sdkremote.KindLANCheck}, Limit: lanEvents, Newest: true})
	if err != nil {
		l.h.Failf(ctx, Name+"-journal", "remote: the last phone check: %v", err)

		return
	}

	var steps []LANStepView

	last := int64(0)

	for i := range events {
		var p struct {
			Step    string `json:"step"`
			Outcome string `json:"outcome"`
			Error   string `json:"error"`
			Check   int64  `json:"check"`
		}
		if json.Unmarshal(events[i].Payload, &p) != nil || time.UnixMilli(p.Check).Before(cert.Made) {
			continue
		}

		if p.Check != last {
			steps, last = nil, p.Check
		}

		putStep(&steps, &LANStepView{Step: p.Step, Outcome: p.Outcome, Error: p.Error, At: events[i].At})
	}

	l.update(func(v *LANView) { v.Steps = steps })
}

// pickInterface is the configured interface, else the only one, else the one the default route leaves from.
func pickInterface(configured string, nets []sdkremote.LANNet, source netip.Addr) (sdkremote.LANNet, error) {
	names := make([]string, 0, len(nets))

	for _, n := range nets {
		if n.Name == configured || configured == "" && (len(nets) == 1 || n.Addr.Addr() == source) {
			return n, nil
		}

		names = append(names, n.Name)
	}

	switch {
	case configured != "":
		return sdkremote.LANNet{}, fmt.Errorf("%w: remote.lan_interface %s has no private IPv4 address", errLANInterface, configured)
	case len(nets) == 0:
		return sdkremote.LANNet{}, fmt.Errorf("%w: none has a private IPv4 address", errLANInterface)
	}

	return sdkremote.LANNet{}, fmt.Errorf("%w: set remote.lan_interface to one of %s", errLANInterface, strings.Join(names, ", "))
}

// routeSource asks the routing table with an unsent UDP socket to a documentation address.
func routeSource(ctx context.Context) netip.Addr {
	var d net.Dialer

	conn, err := d.DialContext(ctx, "udp4", net.JoinHostPort("192.0.2.1", strconv.Itoa(1)))
	if err != nil {
		return netip.Addr{}
	}
	defer conn.Close()

	addr, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok {
		return netip.Addr{}
	}

	return addr.AddrPort().Addr().Unmap()
}
