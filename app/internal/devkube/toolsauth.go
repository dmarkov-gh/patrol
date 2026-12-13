package devkube

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// ToolsAuth is the dev OAuth login through the gateway.
type ToolsAuth struct {
	Login      string        `yaml:"login"       doc:"the login path on the forwarded gateway; empty refuses --tools-auth"`
	Headers    []string      `yaml:"headers"     doc:"'K: V' headers of the login and of every request" secret:"true"`
	CSRFCookie string        `yaml:"csrf_cookie" doc:"the session cookie that holds the CSRF token"`
	CSRFHeader string        `yaml:"csrf_header" doc:"the header the CSRF token goes back in"`
	TTL        time.Duration `yaml:"ttl"         doc:"how long a cached session is reused"`
}

// ToolsSession is the cookies of one login, cached between calls.
type ToolsSession struct {
	Cookies map[string]string `json:"cookies"`
	At      time.Time         `json:"at"`

	auth   ToolsAuth
	base   string
	file   string
	cached bool
}

const maxLoginBody = 1 << 20

var (
	errLogin    = errors.New("tools login")
	errNoAnswer = errors.New("no readable response")
)

func localPath(p string) bool {
	return strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "//") && !strings.ContainsAny(p, " \r\n")
}

func (t *ToolsAuth) validate() error {
	if t.Login == "" {
		return nil
	}

	switch {
	case !localPath(t.Login):
		return bad("tools_auth login", t.Login)
	case slices.ContainsFunc(t.Headers, func(h string) bool { return !header.MatchString(h) }):
		return fmt.Errorf("%w: tools_auth headers: each is 'K: V'", ErrArg)
	case !headerName.MatchString(t.CSRFHeader):
		return bad("tools_auth csrf_header", t.CSRFHeader)
	case t.CSRFCookie == "":
		return fmt.Errorf("%w: tools_auth csrf_cookie is empty", ErrArg)
	case t.TTL <= 0:
		return fmt.Errorf("%w: tools_auth ttl is not above 0", ErrArg)
	}

	return nil
}

// ToolsSession is the session cached in cacheDir for the forwarded port while younger than ttl, else a new login's.
func (c *Config) ToolsSession(ctx context.Context, port, cacheDir string) (*ToolsSession, error) {
	if c.ToolsAuth.Login == "" {
		return nil, fmt.Errorf("%w --tools-auth: kind.devkube.tools_auth is empty", ErrArg)
	}

	p, err := c.Port(port)
	if err != nil {
		return nil, err
	}

	sum := sha256.Sum256(fmt.Appendf(nil, "%#v", c.ToolsAuth))
	s := &ToolsSession{
		auth: c.ToolsAuth,
		base: fmt.Sprintf("http://localhost:%d", p),
		file: filepath.Join(cacheDir, fmt.Sprintf("%d-%s.json", p, hex.EncodeToString(sum[:8]))),
	}

	if s.load() {
		return s, nil
	}

	return s.renew(ctx)
}

func (s *ToolsSession) load() bool {
	data, err := os.ReadFile(s.file)
	if err != nil || json.Unmarshal(data, s) != nil {
		return false
	}

	s.cached = time.Since(s.At) < s.auth.TTL && s.Cookies[s.auth.CSRFCookie] != ""

	return s.cached
}

// renew drops the cache, logs in and caches the new session.
func (s *ToolsSession) renew(ctx context.Context) (*ToolsSession, error) {
	if err := s.drop(); err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()

	next := &ToolsSession{Cookies: map[string]string{}, At: time.Now(), auth: s.auth, base: s.base, file: s.file}
	if err := next.login(ctx); err != nil {
		return nil, err
	}

	err := next.save()

	return next, err
}

func (s *ToolsSession) drop() error {
	if err := os.Remove(s.file); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("drop the cached tools session: %w", err)
	}

	return nil
}

func (s *ToolsSession) save() error {
	data, err := json.Marshal(s)
	if err != nil {
		return fmt.Errorf("encode the tools session: %w", err)
	}

	dir := filepath.Dir(s.file)
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("make the tools session dir: %w", err)
	}

	if err = os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("close the tools session dir: %w", err)
	}

	// CreateTemp makes the file 0600.
	f, err := os.CreateTemp(dir, "session-*")
	if err != nil {
		return fmt.Errorf("cache the tools session: %w", err)
	}
	defer func() { _ = os.Remove(f.Name()) }()

	_, werr := f.Write(data)
	if err = errors.Join(werr, f.Close()); err != nil {
		return fmt.Errorf("cache the tools session: %w", err)
	}

	if err = os.Rename(f.Name(), s.file); err != nil {
		return fmt.Errorf("cache the tools session: %w", err)
	}

	return nil
}

// login follows the login's data.redirect.url by hand; no error of it holds a query, a cookie or a body.
func (s *ToolsSession) login(ctx context.Context) error {
	body, err := s.get(ctx, "login", s.auth.Login)
	if err != nil {
		return err
	}

	var reply struct {
		Data struct {
			Redirect struct {
				URL string `json:"url"`
			} `json:"redirect"`
		} `json:"data"`
	}

	if json.Unmarshal(body, &reply) != nil || !localPath(reply.Data.Redirect.URL) {
		return fmt.Errorf("%w: the response holds no data.redirect.url path", errLogin)
	}

	if _, err = s.get(ctx, "callback", reply.Data.Redirect.URL); err != nil {
		return err
	}

	if s.Cookies[s.auth.CSRFCookie] == "" {
		return fmt.Errorf("%w: no %s cookie", errLogin, s.auth.CSRFCookie)
	}

	return nil
}

// get sends one step of the login with the cookies so far, keeps those the response sets and returns its body.
func (s *ToolsSession) get(ctx context.Context, step, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+path, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("%w: bad %s path", errLogin, step)
	}

	s.setHeaders(req)
	s.addCookies(req)

	resp, err := newClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", errLogin, step, safeCause(err))
	}
	defer resp.Body.Close()

	if resp.StatusCode >= http.StatusBadRequest {
		return nil, fmt.Errorf("%w: %s: status %d", errLogin, step, resp.StatusCode)
	}

	for _, c := range resp.Cookies() {
		if c.Value != "" && c.MaxAge >= 0 {
			s.Cookies[c.Name] = c.Value
		}
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxLoginBody))
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", errLogin, step, safeCause(err))
	}

	return body, nil
}

func (s *ToolsSession) setHeaders(req *http.Request) {
	for _, h := range s.auth.Headers {
		k, v, _ := strings.Cut(h, ": ")
		req.Header.Set(k, v)
	}
}

func (s *ToolsSession) addCookies(req *http.Request) {
	req.Header.Del("Cookie")

	for _, name := range slices.Sorted(maps.Keys(s.Cookies)) {
		req.AddCookie(&http.Cookie{Name: name, Value: s.Cookies[name]}) //nolint:gosec // a request cookie has no attributes
	}
}

// apply puts the session on req, replacing same-named headers.
func (s *ToolsSession) apply(req *http.Request) {
	s.setHeaders(req)
	req.Header.Set(s.auth.CSRFHeader, s.Cookies[s.auth.CSRFCookie])
	s.addCookies(req)
}

// safeCause is the part of a transport error that quotes neither the URL nor the response.
func safeCause(err error) error {
	if op, ok := errors.AsType[*net.OpError](err); ok {
		return op
	}

	for _, known := range []error{context.DeadlineExceeded, context.Canceled, io.ErrUnexpectedEOF} {
		if errors.Is(err, known) {
			return known
		}
	}

	return errNoAnswer
}
