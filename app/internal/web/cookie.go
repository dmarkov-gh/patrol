package web

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"patrol/internal/features"
	"patrol/internal/remote"
)

// keyring holds one-time keys until they are taken or their life ends.
type keyring struct {
	life time.Duration
	mu   sync.Mutex
	keys map[string]time.Time
}

func newKeyring(life time.Duration) *keyring {
	return &keyring{life: life, keys: map[string]time.Time{}}
}

// mint adds a new key and drops the expired ones.
func (k *keyring) mint() (string, error) {
	key, err := randomHex()
	if err != nil {
		return "", err
	}

	k.add(key, k.life)

	return key, nil
}

func (k *keyring) add(key string, life time.Duration) {
	k.mu.Lock()
	defer k.mu.Unlock()

	now := time.Now()

	maps.DeleteFunc(k.keys, func(_ string, at time.Time) bool { return now.After(at) })
	k.keys[key] = now.Add(life)
}

// take removes key and says whether it was live.
func (k *keyring) take(key string) bool {
	k.mu.Lock()
	defer k.mu.Unlock()

	at, ok := k.keys[key]
	delete(k.keys, key)

	return ok && time.Now().Before(at)
}

// KeyURL adds a one-time key to u, before any fragment; opening it sets the page's cookie.
func (s *Server) KeyURL(u string) string {
	k, err := s.keys.mint()
	if err != nil {
		return u
	}

	return withKey(u, k)
}

// withKey is u with k as its only key, before any fragment.
func withKey(u, k string) string {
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
		case s.keys.take(k):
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
