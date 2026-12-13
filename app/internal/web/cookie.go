package web

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"patrol/internal/features"
	"patrol/internal/remote"
)

// KeyURL adds a one-time key to u, before any fragment; opening it sets the page's cookie.
func (s *Server) KeyURL(u string) string {
	k, err := randomHex()
	if err != nil {
		return u
	}

	now := time.Now()

	s.keyMu.Lock()

	for old, at := range s.keys {
		if now.After(at) {
			delete(s.keys, old)
		}
	}

	s.keys[k] = now.Add(s.limits.KeyLife)
	s.keyMu.Unlock()

	base, frag, hasFrag := strings.Cut(u, "#")

	path, query, _ := strings.Cut(base, "?")

	query = dropKey(query)
	if query != "" {
		query += "&"
	}

	base = path + "?" + query + keyParam + "=" + k
	if hasFrag {
		base += "#" + frag
	}

	return base
}

// Handler is what Serve serves, its guard included.
func (s *Server) Handler() http.Handler { return s.handler(features.EntryLoopback) }

func randomHex() (string, error) {
	raw := make([]byte, tokenBytes)

	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("token: %w", err)
	}

	return hex.EncodeToString(raw), nil
}

func (s *Server) takeKey(k string) bool {
	s.keyMu.Lock()
	defer s.keyMu.Unlock()

	at, ok := s.keys[k]
	delete(s.keys, k)

	return ok && time.Now().Before(at)
}

func (s *Server) cookieName() string { return "patrol-" + s.port }

func (s *Server) desktopCookieName() string { return "patrol-desktop-" + s.port }

// desktopCookie is whether r carries the desktop cookie and whether its device is live.
func (s *Server) desktopCookie(r *http.Request) (present, live bool) {
	c, err := r.Cookie(s.desktopCookieName())
	if err != nil || s.tail.devices == nil {
		return false, false
	}

	_, refused := s.tail.devices.AuthDesktop(context.WithoutCancel(r.Context()), c.Value)

	return true, refused == ""
}

// hasCookie: a desktop cookie alone decides, so a forgotten device is refused beside a valid page cookie; else the
// page cookie of this run.
func (s *Server) hasCookie(r *http.Request) bool {
	if present, live := s.desktopCookie(r); present {
		return live
	}

	c, err := r.Cookie(s.cookieName())

	return err == nil && subtle.ConstantTimeCompare([]byte(c.Value), []byte(s.secret)) == 1
}

// admitDesktop records the request's browser as a desktop device and sets its cookie, unless it has a live one.
func (s *Server) admitDesktop(w http.ResponseWriter, r *http.Request) {
	if s.tail.devices == nil {
		return
	}

	if _, live := s.desktopCookie(r); live {
		return
	}

	token, err := s.tail.devices.AddDesktop(context.WithoutCancel(r.Context()), r.UserAgent())
	if err != nil {
		fmt.Fprintln(s.log, "web: admit a desktop device:", err)

		return
	}

	//nolint:gosec // loopback http cannot carry Secure
	http.SetCookie(w, &http.Cookie{
		Name: s.desktopCookieName(), Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode,
		MaxAge: int(remote.DeviceLife.Seconds()),
	})
}

// dropKey is the raw query less every k parameter, the rest untouched.
func dropKey(query string) string {
	var keep []string

	for p := range strings.SplitSeq(query, "&") {
		if p != "" && p != keyParam && !strings.HasPrefix(p, keyParam+"=") {
			keep = append(keep, p)
		}
	}

	return strings.Join(keep, "&")
}

// withoutKey is the request's path and query less the k parameter, the rest untouched.
func withoutKey(u *url.URL) string {
	out := "/" + strings.TrimLeft(u.EscapedPath(), "/")
	if q := dropKey(u.RawQuery); q != "" {
		out += "?" + q
	}

	return out
}

// refuseDeviceCookie answers 403 to a loopback request carrying a device's cookie, which only a process that stole it
// sends here; true once it has answered.
func refuseDeviceCookie(w http.ResponseWriter, r *http.Request) bool {
	if _, err := r.Cookie(deviceCookie); err != nil {
		return false
	}

	http.Error(w, "a device cookie on loopback", http.StatusForbidden)

	return true
}

// cookieOK admits a request with the page's cookie; a loopback GET with a live key sets it and redirects without the
// key. False once it has answered.
func (s *Server) cookieOK(w http.ResponseWriter, r *http.Request, entry features.EntryPoint) bool {
	if strings.HasPrefix(r.URL.Path, "/patrol/assets/") || r.URL.Path == "/patrol/theme.css" {
		return true
	}

	has := s.hasCookie(r)

	if k := r.URL.Query().Get(keyParam); entry == features.EntryLoopback && r.Method == http.MethodGet && k != "" {
		switch {
		case s.takeKey(k):
			//nolint:gosec // loopback http cannot carry Secure
			http.SetCookie(w, &http.Cookie{
				Name: s.cookieName(), Value: s.secret, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode,
			})
			s.admitDesktop(w, r)
		case !has:
			http.Error(w, "open the page from the patrol menu", http.StatusForbidden)

			return false
		}

		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, withoutKey(r.URL), http.StatusSeeOther) //nolint:gosec // a local path, one slash

		return false
	}

	if !has {
		http.Error(w, "open the page from the patrol menu", http.StatusForbidden)

		return false
	}

	return true
}
