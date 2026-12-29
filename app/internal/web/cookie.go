package web

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strings"
	"sync"
	"time"

	"patrol/internal/features"
)

const (
	// OpenPath trades the one-time key in KeyHeader for the credential every other request carries in CredentialHeader.
	OpenPath         = "/patrol/api/open"
	KeyHeader        = "Patrol-Key"
	CredentialHeader = "Patrol-Credential" //nolint:gosec // a header's name
	// refusedHeader marks a 403 for want of a live credential, apart from every other refusal.
	refusedHeader = "Patrol-Refused"

	streamPath = "/patrol/api/stream"

	credentialAbsent = "absent"
	credentialLive   = "live"
	credentialStale  = "stale"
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

// KeyURL adds a one-time key to u, before any fragment; the page it opens trades the key for its credential.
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

// Handler is what Serve serves, its guard included.
func (s *Server) Handler() http.Handler { return s.handler(features.EntryLoopback) }

func randomHex() (string, error) {
	raw := make([]byte, tokenBytes)

	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("token: %w", err)
	}

	return hex.EncodeToString(raw), nil
}

// keyed says the loopback entry needs a credential.
func (s *Server) keyed() bool { return !s.open || s.locked }

// isShell says r reads the page's HTML, theme or assets, which carry nothing secret.
func isShell(r *http.Request) bool {
	return r.Method == http.MethodGet && (r.URL.Path == "/patrol" || r.URL.Path == "/patrol/theme.css" ||
		strings.HasPrefix(r.URL.Path, "/patrol/assets/"))
}

func sameSecret(got, want string) bool {
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// credentialOf is whether r carries a live credential, this run's secret or a desktop device's token, and its state.
func (s *Server) credentialOf(r *http.Request) (ok bool, state string) {
	got := r.Header.Get(CredentialHeader)

	switch {
	case got == "":
		return false, credentialAbsent
	case sameSecret(got, s.secret):
		return true, credentialLive
	case s.tail.devices == nil:
		return false, credentialStale
	}

	if _, refused := s.tail.devices.AuthDesktop(context.WithoutCancel(r.Context()), got); refused != "" {
		return false, refused
	}

	return true, credentialLive
}

// openPage trades r's one-time key for a credential: the live one r already carries, else one of its own.
func (s *Server) openPage(w http.ResponseWriter, r *http.Request) {
	if !s.keys.take(r.Header.Get(KeyHeader)) {
		s.logRefusal(r, "spent")
		http.Error(w, pageClosed, http.StatusForbidden)

		return
	}

	credential := r.Header.Get(CredentialHeader)
	if ok, _ := s.credentialOf(r); !ok {
		credential = s.newCredential(r)
	}

	sendCredential(w, credential)
}

// newCredential admits the request's browser as a desktop device; without devices it is this run's secret.
func (s *Server) newCredential(r *http.Request) string {
	if s.tail.devices == nil {
		return s.secret
	}

	token, err := s.tail.devices.AddDesktop(context.WithoutCancel(r.Context()), r.UserAgent())
	if err != nil {
		fmt.Fprintln(s.log, "web: admit a desktop device:", err)

		return s.secret
	}

	return token
}

func sendCredential(w http.ResponseWriter, credential string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, credential) //nolint:gosec // plain text with nosniff
}

const pageClosed = "open the page from the patrol menu"

func (s *Server) logRefusal(r *http.Request, key string) {
	if s.refusals == nil {
		return
	}

	q := r.URL.Query()
	_, state := s.credentialOf(r)

	fmt.Fprintf(s.refusals, "web: page refused: %s %q in=%q bridge=%t kit=%t agent=%.200q credential=%q key=%s\n",
		r.Method, r.URL.Path, q.Get("in"), q.Has("bridge"), q.Has("kit"), r.UserAgent(), state, key)
}

// refusePage answers 403 to a request without a live credential, logs what it lacked and reports a refused Dock or
// Bridge page by its stream.
func (s *Server) refusePage(w http.ResponseWriter, r *http.Request) {
	s.logRefusal(r, "none")

	w.Header().Set(refusedHeader, "1")
	http.Error(w, pageClosed, http.StatusForbidden)

	q := r.URL.Query()
	if r.Method != http.MethodGet || r.URL.Path != streamPath || q.Get("in") != "cmux" || q.Has("kit") || s.tabRefused == nil {
		return
	}

	now, last := time.Now().UnixNano(), s.tabRefusedAt.Load()
	if now-last >= int64(time.Minute) && s.tabRefusedAt.CompareAndSwap(last, now) {
		s.tabRefused()
	}
}

// expireCookies drops the cookies that once opened the page and the view, which a browser sends to every port of the host.
func (s *Server) expireCookies(w http.ResponseWriter, r *http.Request) {
	names := []string{"patrol-" + s.port, "patrol-desktop-" + s.port}
	if s.ro.port != "" {
		names = append(names, "patrol-view-"+s.ro.port)
	}

	for _, name := range names {
		if _, err := r.Cookie(name); err != nil {
			continue
		}

		//nolint:gosec // loopback http cannot carry Secure
		http.SetCookie(w, &http.Cookie{Name: name, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
	}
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

// credentialOK admits the page's shell and a request with a live credential, and answers the key exchange. False once
// it has answered.
func (s *Server) credentialOK(w http.ResponseWriter, r *http.Request) bool {
	switch {
	case r.Method == http.MethodGet && r.URL.Path == OpenPath:
		s.openPage(w, r)

		return false
	case isShell(r):
		return true
	}

	if ok, _ := s.credentialOf(r); !ok {
		s.refusePage(w, r)

		return false
	}

	return true
}
