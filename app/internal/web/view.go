package web

import (
	"context"
	"crypto/subtle"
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

// readOnlyView has a credential of its own, as a cookie reaches every port of the host.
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

// ViewKeyURL is the view's address with a one-time key; opening it sets the view's cookie.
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

func (s *Server) viewCookieName() string { return "patrol-view-" + s.ro.port }

func (s *Server) hasViewCookie(r *http.Request) bool {
	c, err := r.Cookie(s.viewCookieName())

	return err == nil && subtle.ConstantTimeCompare([]byte(c.Value), []byte(s.ro.secret)) == 1
}

// viewGuard admits only a GET with the view's own cookie; any other method is refused whatever the request carries.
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

	if !s.viewCookieOK(w, r) {
		return
	}

	mux.ServeHTTP(w, r.WithContext(withEntry(r.Context(), entryView)))
}

// viewCookieOK admits a GET with the view's cookie; one with a live key sets it and redirects without the key. False
// once it has answered.
func (s *Server) viewCookieOK(w http.ResponseWriter, r *http.Request) bool {
	has := s.hasViewCookie(r)
	k := r.URL.Query().Get(keyParam)

	switch {
	case k != "" && s.ro.keys.take(k):
		//nolint:gosec // loopback http cannot carry Secure
		http.SetCookie(w, &http.Cookie{
			Name: s.viewCookieName(), Value: s.ro.secret, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode,
		})
	case !has:
		http.Error(w, viewClosed, http.StatusForbidden)

		return false
	case k == "":
		return true
	}

	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, withoutKey(r.URL), http.StatusSeeOther) //nolint:gosec // a local path, one slash

	return false
}
