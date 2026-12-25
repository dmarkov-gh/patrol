package web

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"patrol/internal/features"
	"patrol/internal/journal"
	"patrol/internal/remote"
)

const (
	// lanWrite is how long a request on the LAN without a device may take to read its answer.
	lanWrite = 30 * time.Second
	// lanBody is how long a request on the LAN may take to send its body.
	lanBody = 10 * time.Second
)

// tailnet is what the entries for a phone admit it with: the devices and the transports they come by.
type tailnet struct {
	devices *remote.Devices

	mu         sync.RWMutex
	transports map[remote.TransportName]transport

	refusals          *remote.RefusalCap
	lanWrite, lanBody time.Duration
}

// via is the transport named name, the zero one when it is not registered.
func (t *tailnet) via(name remote.TransportName) transport {
	t.mu.RLock()
	defer t.mu.RUnlock()

	return t.transports[name]
}

// on says a transport has a host.
func (t *tailnet) on() bool {
	t.mu.RLock()
	defer t.mu.RUnlock()

	for _, via := range t.transports {
		if via.Host != "" {
			return true
		}
	}

	return false
}

// transport is a registered transport and the page token its paired phones post with; the zero one admits nobody.
type transport struct {
	remote.Transport

	token string
}

// SetDevices admits the devices d pairs on t to the tailnet entry, beside the transports set before; call it before
// serving.
func (s *Server) SetDevices(d *remote.Devices, t remote.Transport) {
	s.tail.devices = d
	s.SetTransport(t)
}

// SetTransport registers t in place of the transport of its name, whose page token it keeps; requests may run meanwhile.
func (s *Server) SetTransport(t remote.Transport) {
	s.tail.mu.Lock()
	defer s.tail.mu.Unlock()

	token := s.tail.transports[t.Name].token
	if token == "" {
		token, _ = randomHex() // an empty token admits no post
	}

	if s.tail.transports == nil {
		s.tail.transports = map[remote.TransportName]transport{}
		s.tail.refusals, s.tail.lanWrite, s.tail.lanBody = remote.NewRefusalCap(time.Now), lanWrite, lanBody
	}

	s.tail.transports[t.Name] = transport{Transport: t, token: token}
}

// ServeLAN serves the LAN entry side on ln until ctx ends, then closes it with every open stream; off it, the transport
// has no host and its phones' windows are closed, so no pairing opens for it.
func (s *Server) ServeLAN(ctx context.Context, ln net.Listener, side *remote.LANSide) error {
	s.SetTransport(remote.LANTransport(side.Host()))
	defer s.SetTransport(remote.LANTransport(""))
	defer s.closeWindows(remote.TransportLAN)

	srv := &http.Server{Handler: s.TailnetHandler(remote.TransportLAN, side.Refuse), ReadHeaderTimeout: s.limits.HeaderTimeout,
		ErrorLog: log.New(s.log, "", 0), BaseContext: func(net.Listener) context.Context { return ctx }}

	if err := side.Serve(ctx, ln, srv, func(from netip.Addr, reason string, _ error) {
		if reason != "" {
			s.recordLAN(ctx, from, nil, reason)
		}
	}); err != nil {
		return fmt.Errorf("serve LAN: %w", err)
	}

	return nil
}

// closeWindows ends the windows of every phone on t.
func (s *Server) closeWindows(t remote.TransportName) {
	if s.tail.devices != nil {
		s.tail.devices.CloseWindows(t)
	}
}

// ServeTailnet serves TailnetHandler of t on ln until ctx ends, then closes it with every open stream and window.
func (s *Server) ServeTailnet(ctx context.Context, ln net.Listener, t remote.TransportName, refuse remote.Refuse) error {
	defer s.closeWindows(t)

	srv := &http.Server{
		Handler: s.TailnetHandler(t, refuse), ReadHeaderTimeout: s.limits.HeaderTimeout,
		BaseContext: func(net.Listener) context.Context { return context.WithoutCancel(ctx) },
	}

	closed := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(closed)

		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.limits.ShutdownTimeout)
		defer cancel()

		_ = srv.Shutdown(sctx)
		_ = srv.Close()
	})

	err := srv.Serve(ln)
	// Serve returns as soon as Shutdown starts.
	if !stop() {
		<-closed
	}

	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve tailnet: %w", err)
	}

	return nil
}

// TailnetHandler is the entry point for a phone on the transport t: what refuse refuses gets 403 and an event; the rest
// goes to the routes as EntryTailnet, whose guard asks for a device of t.
func (s *Server) TailnetHandler(t remote.TransportName, refuse remote.Refuse) http.Handler {
	h := s.handler(features.EntryTailnet)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(withTransport(r.Context(), t))

		if t == remote.TransportLAN {
			s.lanDeadlines(w, r)
		}

		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", csp)
		w.Header().Set("Cache-Control", "no-store")

		if reason := refuse(r); reason != "" {
			s.refuseTailnet(w, r, reason)

			return
		}

		h.ServeHTTP(w, r)
	})
}

// lanDeadlines bounds a request on the LAN until the guard admits its device. Without them a stranger that reads no
// answer keeps its connection forever: the server has no timeout of its own, which would end a stream.
func (s *Server) lanDeadlines(w http.ResponseWriter, r *http.Request) {
	rc, now := http.NewResponseController(w), time.Now()

	_ = rc.SetWriteDeadline(now.Add(s.tail.lanWrite))

	if r.ContentLength != 0 {
		_ = rc.SetReadDeadline(now.Add(s.tail.lanBody))
	}
}

func (s *Server) refuseTailnet(w http.ResponseWriter, r *http.Request, reason string) {
	s.recordRefused(r, reason)
	http.Error(w, reason, http.StatusForbidden)
}

func (s *Server) recordRefused(r *http.Request, reason string) {
	if name, _ := r.Context().Value(transportKey{}).(remote.TransportName); name == remote.TransportLAN {
		s.recordLAN(r.Context(), remote.CallerIP(r), r, reason)

		return
	}

	s.recordEvent(r.Context(), remote.RefusedEvent(r, reason))
}

// recordLAN records a refusal on the LAN unless its cap is full: the device's once the guard admitted one, this Mac's for
// its own address, else the stranger's. r is nil for a connection refused before HTTP.
func (s *Server) recordLAN(ctx context.Context, from netip.Addr, r *http.Request, reason string) {
	var record, last bool

	if dev, ok := deviceIn(ctx); ok {
		record, last = s.tail.refusals.Device(dev.ID)
	} else if reason == remote.RefusedOwn {
		record, last = s.tail.refusals.Own()
	} else {
		record, last = s.tail.refusals.Stranger(from)
	}

	if record {
		s.recordEvent(ctx, remote.LANRefusedEvent(from.String(), r, reason, last))
	}
}

func (s *Server) recordEvent(ctx context.Context, e *journal.Event) {
	if s.journal == nil {
		return
	}

	if _, err := s.journal.Record(context.WithoutCancel(ctx), e); err != nil {
		fmt.Fprintln(s.log, "web: record a refusal:", err)
	}
}

// TailnetToken is the page token a phone paired on t posts with.
func (s *Server) TailnetToken(t remote.TransportName) string { return s.tail.via(t).token }

// tailnetGuard admits a paired device's request, or any to an open route, on the entry's routes; a POST also needs a
// form phoneFormOK reads, the transport's origin and page token and, for an action, the phone's passkey or open window.
func (s *Server) tailnetGuard(w http.ResponseWriter, r *http.Request, mux *http.ServeMux, served map[string]features.Entries) {
	ctx := r.Context()

	via := s.transportOf(ctx)
	if via.Host == "" {
		s.refuseTailnet(w, r, remote.RefusedTransport)

		return
	}

	_, pattern := mux.Handler(r)
	open := tailnetOpen[pattern]

	dev, reason := s.deviceOf(r, &via)
	if reason != "" && !open {
		s.refuseTailnet(w, r, reason)

		return
	}

	if reason == "" {
		var cancel context.CancelFunc

		ctx, cancel = s.tail.devices.Bind(ctx, &dev, via.Life)
		defer cancel()

		ctx = withDevice(ctx, &dev)
		r = r.WithContext(ctx)

		if via.Name == remote.TransportLAN {
			// The server keeps the deadline of one request for the next on its connection.
			_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
		}
	}

	if !s.entriesOf(r, pattern, served).Serves(features.EntryTailnet) {
		http.Error(w, entryRefused, http.StatusForbidden)

		return
	}

	if r.Method == http.MethodPost && (!s.tailnetPostOK(w, r, &via, open) || !open && !s.phonePostOK(w, r, &dev, pattern)) {
		return
	}

	mux.ServeHTTP(w, r.WithContext(withEntry(ctx, features.EntryTailnet)))
}

// phoneFormOK caps a phone's POST body and reads it ahead of the page token: files only to a paired device on an upload
// path, under the desktop's cap; false once it has answered.
func (s *Server) phoneFormOK(w http.ResponseWriter, r *http.Request, open bool) bool {
	if !isMultipart(r) {
		r.Body = http.MaxBytesReader(w, r.Body, phoneBody)

		return true
	}

	if open || !isUpload(r.URL.Path) {
		s.refuseTailnet(w, r, remote.RefusedAction)

		return false
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxIssueUpload)

	return s.readUpload(w, r)
}

// deviceOf is the device of the request's cookie and of the login via names, or why there is none.
func (s *Server) deviceOf(r *http.Request, via *transport) (dev remote.Device, refused string) {
	c, err := r.Cookie(deviceCookie)
	if err != nil || s.tail.devices == nil {
		return remote.Device{}, remote.RefusedPaired
	}

	login, _ := via.Caller(r)

	// A device is judged, and its last use kept, even for a request whose client already left.
	return s.tail.devices.Auth(context.WithoutCancel(r.Context()), via.Transport, c.Value, login)
}

// tailnetPostOK wants the https origin of via's host, a form phoneFormOK reads and, past the open routes, via's page
// token.
func (s *Server) tailnetPostOK(w http.ResponseWriter, r *http.Request, via *transport, open bool) bool {
	if r.Header.Get("Origin") != "https://"+via.Host {
		http.Error(w, "forbidden", http.StatusForbidden)

		return false
	}

	if !s.phoneFormOK(w, r, open) {
		return false
	}

	if !open && (via.token == "" || subtle.ConstantTimeCompare([]byte(r.PostFormValue(remote.FieldPageToken)), []byte(via.token)) != 1) {
		s.answer(w, http.StatusForbidden, "the page was stale; nothing was done")

		return false
	}

	return true
}
