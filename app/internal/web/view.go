package web

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"

	"patrol/internal/features"
	"patrol/internal/supervise"
)

// entryView is the read-only view of the page, on a loopback port of its own.
const entryView features.EntryPoint = "view"

const (
	viewReadOnly = "this view of the page is read-only; nothing was done"
	viewClosed   = "open the view by the URL `scripts/patrol page view` prints"
)

// readOnlyView has a key and a credential of its own; neither opens the page, nor the page's the view.
type readOnlyView struct {
	addr, port, secret string
	keys               *keyring
}

var errNoView = errors.New("the page has no read-only view")

// SetView gives the server a read-only view at addr, which RunView listens on.
func (s *Server) SetView(addr string) error {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("view addr %q: %w", addr, err)
	}

	secret, err := randomHex()
	if err != nil {
		return err
	}

	s.ro.addr, s.ro.port, s.ro.secret = addr, port, secret

	return nil
}

// ViewHandler is what RunView serves, its guard included.
func (s *Server) ViewHandler() http.Handler { return s.handler(entryView) }

// ViewKeyURL is the view's address with a one-time key, which the page trades for the view's credential.
func (s *Server) ViewKeyURL() (string, error) {
	if s.ro.addr == "" {
		return "", errNoView
	}

	k, err := s.ro.keys.mint()
	if err != nil {
		return "", err
	}

	return withKey(PageURL(s.ro.addr), k), nil
}

// RunView serves the view until ctx ends.
func (s *Server) RunView(ctx context.Context) error {
	if s.ro.addr == "" {
		return errNoView
	}

	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", s.ro.addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", s.ro.addr, err)
	}

	srv := s.httpServer(ctx, entryView)

	s.Sup.Go("view-shutdown", supervise.Loop, func() {
		<-ctx.Done()
		s.shutdown(ctx, srv)
	})

	return serveOn(srv, ln)
}

// viewGuard admits only a GET of the shell or with the view's own credential; any other method is refused whatever the
// request carries.
func (s *Server) viewGuard(w http.ResponseWriter, r *http.Request, mux *http.ServeMux) {
	if refuseDeviceCookie(w, r) {
		return
	}

	if s.ro.addr == "" || r.Host != s.ro.addr && r.Host != "localhost:"+s.ro.port {
		http.Error(w, "bad host", http.StatusForbidden)

		return
	}

	if r.Method != http.MethodGet {
		s.answer(w, http.StatusForbidden, viewReadOnly)

		return
	}

	s.expireCookies(w, r)

	if r.URL.Path == OpenPath {
		s.openView(w, r)

		return
	}

	if !isShell(r) && !sameSecret(r.Header.Get(CredentialHeader), s.ro.secret) {
		w.Header().Set(refusedHeader, "1")
		http.Error(w, viewClosed, http.StatusForbidden)

		return
	}

	mux.ServeHTTP(w, r.WithContext(withEntry(r.Context(), entryView)))
}

// openView trades r's one-time key for the view's credential.
func (s *Server) openView(w http.ResponseWriter, r *http.Request) {
	if !s.ro.keys.take(r.Header.Get(KeyHeader)) {
		http.Error(w, viewClosed, http.StatusForbidden)

		return
	}

	sendCredential(w, s.ro.secret)
}
