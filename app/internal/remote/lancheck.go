package remote

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
	"unicode"

	"patrol/internal/textcut"
)

// The steps of a phone check, in their order, and how one ended.
const (
	LANStepTLS      = "tls"
	LANStepPage     = "page"
	LANStepRegister = "register"
	LANStepAssert   = "assert"

	LANOK     = "ok"
	LANFailed = "failed"
)

const (
	lanIOTime     = 10 * time.Second
	lanBodyMax    = 16 << 10
	lanNonceBytes = 16

	lanCreate = "create"
	lanGet    = "get"

	lanNonceMark = "__NONCE__"
)

//go:embed lancheck.html
var lanPage []byte

// LANStep is how one step of a phone check ended; Error says why it failed.
type LANStep struct {
	Step, Outcome, Error string
	At                   time.Time
}

// LANCheck is the phone check: one static page that registers a throwaway passkey and asserts it.
type LANCheck struct {
	LANSide

	// Key is the sha256 of the key text in the fragment of the page's URL.
	Key [sha256.Size]byte
	// Report hears each step, from several goroutines.
	Report func(LANStep)
	Now    func() time.Time

	mu         sync.Mutex
	passed     map[string]bool
	challenges map[string]*challenge
	credential []byte
	publicKey  []byte
}

// Serve answers on ln until ctx ends, then closes it with every connection.
func (c *LANCheck) Serve(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{Handler: http.HandlerFunc(c.serve), ReadHeaderTimeout: lanHeaderTime, ReadTimeout: lanIOTime,
		WriteTimeout: lanIOTime}

	if err := c.LANSide.Serve(ctx, ln, srv, func(_ netip.Addr, reason string, err error) {
		if err != nil || reason == "" {
			c.once(LANStepTLS, err)
		}
	}); err != nil {
		return fmt.Errorf("phone check: %w", err)
	}

	return nil
}

func (c *LANCheck) report(step string, err error) {
	s := LANStep{Step: step, Outcome: LANOK, At: c.Now()}
	if err != nil {
		s.Outcome, s.Error = LANFailed, plain(err.Error())
	}

	c.Report(s)
}

// once reports a step that stays passed: a browser drops spare connections, whose handshakes fail.
func (c *LANCheck) once(step string, err error) {
	c.mu.Lock()

	was := c.passed[step]
	if err == nil && !was {
		if c.passed == nil {
			c.passed = map[string]bool{}
		}

		c.passed[step] = true
	}

	c.mu.Unlock()

	if !was {
		c.report(step, err)
	}
}

// lanPost is the body of the page's posts; its byte fields are standard base64.
type lanPost struct {
	Key        string `json:"key"`
	Kind       string `json:"kind"`
	Step       string `json:"step"`
	Error      string `json:"error"`
	Credential []byte `json:"credential"`
	Client     []byte `json:"client"`
	Auth       []byte `json:"auth"`
	PublicKey  []byte `json:"public_key"`
	Algorithm  int    `json:"algorithm"`
	Signature  []byte `json:"signature"`
}

func (c *LANCheck) serve(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")

	switch {
	case r.Host != c.Host():
		refuseLAN(w, http.StatusForbidden, RefusedHost)
	case r.Method == http.MethodGet && r.URL.Path == "/":
		servePage(w)
	case r.Method != http.MethodPost:
		refuseLAN(w, http.StatusNotFound, "not found")
	case r.Header.Get("Origin") != "https://"+c.Host():
		refuseLAN(w, http.StatusForbidden, RefusedOrigin)
	default:
		c.post(w, r)
	}
}

func servePage(w http.ResponseWriter) {
	nonce, err := randText(lanNonceBytes)
	if err != nil {
		refuseLAN(w, http.StatusInternalServerError, err.Error())

		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'nonce-"+nonce+"'; style-src 'nonce-"+nonce+
		"'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")

	_, _ = w.Write(bytes.ReplaceAll(lanPage, []byte(lanNonceMark), []byte(nonce)))
}

// post answers a post whose body holds the key.
func (c *LANCheck) post(w http.ResponseWriter, r *http.Request) {
	var p lanPost
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, lanBodyMax)).Decode(&p); err != nil {
		refuseLAN(w, http.StatusBadRequest, "bad body")

		return
	}

	key := sha256.Sum256([]byte(p.Key))
	if subtle.ConstantTimeCompare(key[:], c.Key[:]) != 1 {
		refuseLAN(w, http.StatusForbidden, "wrong key")

		return
	}

	switch r.URL.Path {
	case "/challenge":
		c.offer(w, p.Kind)
	case "/register":
		err := c.register(&p)
		c.report(LANStepRegister, err)
		answerStep(w, err)
	case "/assert":
		err := c.assert(&p)
		c.report(LANStepAssert, err)
		answerStep(w, err)
	case "/fail":
		if p.Step != LANStepRegister && p.Step != LANStepAssert {
			refuseLAN(w, http.StatusBadRequest, "no such step")

			return
		}

		c.report(p.Step, errors.New(p.Error))
		answerStep(w, nil)
	default:
		refuseLAN(w, http.StatusNotFound, "not found")
	}
}

// offer answers a new challenge of kind in place of its last one.
func (c *LANCheck) offer(w http.ResponseWriter, kind string) {
	if kind != lanCreate && kind != lanGet {
		refuseLAN(w, http.StatusBadRequest, "no such kind")

		return
	}

	text, err := randText(challengeBytes)
	if err != nil {
		refuseLAN(w, http.StatusInternalServerError, err.Error())

		return
	}

	c.mu.Lock()

	if c.challenges == nil {
		c.challenges = map[string]*challenge{}
	}

	c.challenges[kind] = &challenge{text: text, until: c.Now().Add(challengeLife)}

	c.mu.Unlock()

	c.once(LANStepPage, nil)
	answerLAN(w, http.StatusOK, map[string]string{"challenge": text, "rp": RelyingParty(c.Host())})
}

// use says text is kind's live challenge and uses it up.
func (c *LANCheck) use(kind string) func(text string) bool {
	return func(text string) bool {
		c.mu.Lock()
		defer c.mu.Unlock()

		ch := c.challenges[kind]
		if ch == nil || ch.text != text {
			return false
		}

		delete(c.challenges, kind)

		return c.Now().Before(ch.until)
	}
}

func (c *LANCheck) register(p *lanPost) error {
	if err := checkClient(c.Host(), p.Client, typeCreate, c.use(lanCreate)); err != nil {
		return err
	}

	r := &Registration{Credential: p.Credential, ClientData: p.Client, AuthData: p.Auth, PublicKey: p.PublicKey, Algorithm: p.Algorithm}
	if err := checkRegistration(c.Host(), r); err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.credential, c.publicKey = r.Credential, r.PublicKey

	return nil
}

func (c *LANCheck) assert(p *lanPost) error {
	if err := checkClient(c.Host(), p.Client, typeGet, c.use(lanGet)); err != nil {
		return err
	}

	c.mu.Lock()
	credential, key := c.credential, c.publicKey
	c.mu.Unlock()

	if len(credential) == 0 {
		return refusedPasskey("none registered")
	}

	return checkAssertion(c.Host(), &Assertion{Credential: p.Credential, ClientData: p.Client, AuthData: p.Auth, Signature: p.Signature},
		credential, key)
}

func answerStep(w http.ResponseWriter, err error) {
	if err != nil {
		refuseLAN(w, http.StatusBadRequest, err.Error())

		return
	}

	answerLAN(w, http.StatusOK, map[string]string{})
}

func refuseLAN(w http.ResponseWriter, status int, why string) {
	answerLAN(w, status, map[string]string{"error": why})
}

func answerLAN(w http.ResponseWriter, status int, body map[string]string) {
	b, err := json.Marshal(body)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)

		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	_, _ = w.Write(b)
}

// plain is s on one line, cut to maxValue.
func plain(s string) string {
	return textcut.Bytes(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}

		return r
	}, s), maxValue)
}
