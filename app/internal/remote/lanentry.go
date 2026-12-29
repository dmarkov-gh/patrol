package remote

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"time"

	"patrol/internal/journal"
	"patrol/internal/textcut"
)

// LANLife is how long the token of a phone on the LAN lives from its pairing, and LANIdle how long it lives unused.
const (
	LANLife = 7 * 24 * time.Hour
	LANIdle = 3 * 24 * time.Hour
)

const (
	lanConns      = 32
	lanAddrConns  = 8
	lanHandshake  = 10 * time.Second
	lanHeaderTime = 5 * time.Second
	lanIdleTime   = time.Minute
	lanHeaderMax  = 16 << 10
	lanPanics     = 5

	capWindow    = 24 * time.Hour
	capAddr      = 5
	capStrangers = 50
	capDevice    = 20
	capOwn       = 5
)

// LANSide is a listener on the LAN, the phone check's or the LAN entry's: whom it lets in and what its page is called.
type LANSide struct {
	Cert *LANCert
	Port int
	Net  netip.Prefix
	// Own are this Mac's addresses, which are refused: its sessions run there.
	Own func() ([]netip.Addr, error)
	// Open, when set, lets a new connection in only while it answers true.
	Open func() bool
}

// Host is the one host a request may name: the certificate's name with the port.
func (s *LANSide) Host() string { return net.JoinHostPort(s.Cert.Name, strconv.Itoa(s.Port)) }

// Refuse refuses a request without TLS, for another Host, from another Origin on a write or not from another machine of
// the subnet; "" passes. No forwarded header is read.
func (s *LANSide) Refuse(r *http.Request) string {
	host := s.Host()

	switch {
	case r.TLS == nil:
		return RefusedProto
	case r.Host != host:
		return RefusedHost
	case r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("Origin") != "https://"+host:
		return RefusedOrigin
	}

	return s.refuseAddr(CallerIP(r))
}

// CallerIP is the address the connection of r comes from, invalid when there is none.
func CallerIP(r *http.Request) netip.Addr {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}

	return ap.Addr().Unmap()
}

// Heard gets, from several goroutines, each connection refused before TLS with its reason, and each handshake's end: no
// error, RefusedTLS with a protocol error, or no reason with the error of a connection the client dropped.
type Heard func(from netip.Addr, reason string, err error)

// Serve answers with srv on ln until ctx ends, then closes ln with every connection, open streams included. It sets srv's
// limits except ReadTimeout and WriteTimeout, which would end a stream.
func (s *LANSide) Serve(ctx context.Context, ln net.Listener, srv *http.Server, heard Heard) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	srv.ReadHeaderTimeout, srv.IdleTimeout, srv.MaxHeaderBytes = lanHeaderTime, lanIdleTime, lanHeaderMax
	srv.ErrorLog = panicLog(srv.ErrorLog)

	l := &lanListener{Listener: ln, side: s, heard: heard, done: ctx.Done(), ready: make(chan net.Conn), failed: make(chan error),
		open: map[netip.Addr]int{}}

	var wg sync.WaitGroup

	wg.Go(func() { l.accept(ctx) })

	stop := context.AfterFunc(ctx, func() { _ = srv.Close() })
	defer stop()

	err := srv.Serve(l)

	cancel()

	_ = srv.Close()

	wg.Wait()

	if errors.Is(err, http.ErrServerClosed) || errors.Is(err, net.ErrClosed) {
		return nil
	}

	return fmt.Errorf("serve the LAN: %w", err)
}

func (s *LANSide) refuseAddr(from netip.Addr) string {
	own, err := s.Own()

	switch {
	case err != nil || !from.IsValid():
		return RefusedAddress
	case slices.ContainsFunc(own, func(a netip.Addr) bool { return a.Unmap() == from }):
		return RefusedOwn
	case !s.Net.Contains(from):
		return RefusedAddress
	}

	return ""
}

// lanListener hands out the admitted connections whose TLS handshake is done.
type lanListener struct {
	net.Listener

	side   *LANSide
	heard  Heard
	done   <-chan struct{}
	ready  chan net.Conn
	failed chan error

	mu    sync.Mutex
	total int
	open  map[netip.Addr]int
}

// Accept is the next connection past its handshake.
func (l *lanListener) Accept() (net.Conn, error) {
	select {
	case conn := <-l.ready:
		return conn, nil
	case err := <-l.failed:
		return nil, err
	case <-l.done:
		return nil, net.ErrClosed
	}
}

// accept closes a refused connection before TLS and shakes hands with the rest, at most lanConns open at once and
// lanAddrConns of one address.
func (l *lanListener) accept(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()

	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			// http.Server calls Accept again after a temporary error, so the loop goes on until Serve ends.
			select {
			case l.failed <- err:
				continue
			case <-l.done:
				return
			}
		}

		from := netip.Addr{}
		if tcp, ok := conn.RemoteAddr().(*net.TCPAddr); ok {
			from = tcp.AddrPort().Addr().Unmap()
		}

		if reason := l.side.refuseAddr(from); reason != "" {
			_ = conn.Close()

			l.heard(from, reason, nil)

			continue
		}

		if l.side.Open != nil && !l.side.Open() || !l.take(from) {
			_ = conn.Close()

			continue
		}

		wg.Go(func() { l.handshake(ctx, from, &slotConn{Conn: conn, free: sync.OnceFunc(func() { l.free(from) })}) })
	}
}

func (l *lanListener) take(from netip.Addr) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.total >= lanConns || l.open[from] >= lanAddrConns {
		return false
	}

	l.total++
	l.open[from]++

	return true
}

func (l *lanListener) free(from netip.Addr) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.total--
	l.open[from]--

	if l.open[from] == 0 {
		delete(l.open, from)
	}
}

func (l *lanListener) handshake(ctx context.Context, from netip.Addr, raw net.Conn) {
	conn := tls.Server(raw, &tls.Config{Certificates: []tls.Certificate{l.side.Cert.TLS}, MinVersion: tls.VersionTLS13,
		NextProtos: []string{"http/1.1"}})

	hctx, cancel := context.WithTimeout(ctx, lanHandshake)
	defer cancel()

	if err := conn.HandshakeContext(hctx); err != nil {
		_ = conn.Close()

		if ctx.Err() != nil {
			return
		}

		reason := RefusedTLS
		if dropped(err) {
			reason = ""
		}

		l.heard(from, reason, err)

		return
	}

	l.heard(from, "", nil)

	select {
	case l.ready <- conn:
	case <-l.done:
		_ = conn.Close()
	}
}

// dropped says the client left before the handshake ended, as a browser does with a spare connection. crypto/tls reports
// an alert as a net.OpError too.
func dropped(err error) bool {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}

	var op *net.OpError

	return errors.As(err, &op) && op.Op != "remote error" && op.Op != "local error"
}

// slotConn frees its slot when it closes.
type slotConn struct {
	net.Conn

	free func()
}

func (c *slotConn) Close() error {
	c.free()

	return c.Conn.Close() //nolint:wrapcheck // a net.Conn passes its errors through
}

// panicWriter passes on the first panics a server logs and drops its other lines, which any caller can cause.
type panicWriter struct {
	w    io.Writer
	left int
}

// Write gets one message at a time: the log.Logger over it holds a lock.
func (p *panicWriter) Write(b []byte) (int, error) {
	if p.left > 0 && bytes.HasPrefix(b, []byte("http: panic")) {
		p.left--

		_, _ = p.w.Write(b)
	}

	return len(b), nil
}

func panicLog(to *log.Logger) *log.Logger {
	if to == nil {
		return log.New(io.Discard, "", 0)
	}

	return log.New(&panicWriter{w: to.Writer(), left: lanPanics}, "", 0)
}

// LANTransport is the transport of the LAN entry at host: no login, the node is the connection's address. An empty host
// admits nobody.
func LANTransport(host string) Transport {
	return Transport{Name: TransportLAN, Host: normal(host), Life: LANLife, Idle: LANIdle, NoLogin: true,
		Identity: func(r *http.Request) (login, node string) {
			if from := CallerIP(r); from.IsValid() {
				node = from.String()
			}

			return "", node
		}}
}

// RefusalCap bounds, in memory, the LAN refusals recorded in a capWindow: per stranger's address and for all strangers,
// and apart from them per paired device and for this Mac itself.
type RefusalCap struct {
	now func() time.Time

	mu        sync.Mutex
	start     time.Time
	strangers int
	own       int
	addrs     map[netip.Addr]int
	devices   map[int64]int
}

// NewRefusalCap is a cap that has counted nothing; now is its clock.
func NewRefusalCap(now func() time.Time) *RefusalCap { return &RefusalCap{now: now} }

// Stranger counts a refusal of an address no device is admitted from: record says it goes to the journal, last that the
// ones after it do not.
func (c *RefusalCap) Stranger(from netip.Addr) (record, last bool) {
	c.lock()
	defer c.mu.Unlock()

	if c.strangers >= capStrangers || c.addrs[from] >= capAddr {
		return false, false
	}

	c.strangers++
	c.addrs[from]++

	return true, c.strangers == capStrangers || c.addrs[from] == capAddr
}

// Device counts a refusal of a request of the paired device id.
func (c *RefusalCap) Device(id int64) (record, last bool) {
	c.lock()
	defer c.mu.Unlock()

	if c.devices[id] >= capDevice {
		return false, false
	}

	c.devices[id]++

	return true, c.devices[id] == capDevice
}

// Own counts a refusal of one of this Mac's own addresses.
func (c *RefusalCap) Own() (record, last bool) {
	c.lock()
	defer c.mu.Unlock()

	if c.own >= capOwn {
		return false, false
	}

	c.own++

	return true, c.own == capOwn
}

// lock starts a new window when the last one is over; the caller unlocks.
func (c *RefusalCap) lock() {
	c.mu.Lock()

	// Round drops the monotonic reading, which stands still while the Mac sleeps.
	if now := c.now().Round(0); c.addrs == nil || now.Sub(c.start) >= capWindow {
		c.start, c.strangers, c.own, c.addrs, c.devices = now, 0, 0, map[netip.Addr]int{}, map[int64]int{}
	}
}

// LANRefusedEvent is the event of a request from the address from refused for reason, r nil for a connection refused
// before HTTP; last says the refusals after it are not recorded.
func LANRefusedEvent(from string, r *http.Request, reason string, last bool) *journal.Event {
	payload := map[string]any{keyNode: from, keyTransport: TransportLAN, keyReason: reason, "last": last}

	if r != nil {
		payload["host"], payload["origin"], payload["path"] = textcut.Cut(r.Host, maxValue),
			textcut.Cut(r.Header.Get("Origin"), maxValue), textcut.Cut(r.URL.Path, maxValue)
	}

	text := fmt.Sprintf("refused a LAN request from %s: %s", from, reason)
	if last {
		text += "; more of these are not recorded for now"
	}

	return &journal.Event{Kind: KindRefused, Actor: actor, Text: text, Payload: journal.JSON(payload)}
}
