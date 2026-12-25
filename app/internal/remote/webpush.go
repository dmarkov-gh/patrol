package remote

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// pushDomain is the suffix of every host of Apple's push service.
	pushDomain = ".push.apple.com"

	pushTTL     = 5 * time.Minute
	pushTimeout = 10 * time.Second
	// pushAnswerMax is how much of the push service's answer is read.
	pushAnswerMax = 4 << 10

	// vapidLife is the life of a VAPID token, renewed once less than vapidSpare of it is left.
	vapidLife  = 12 * time.Hour
	vapidSpare = time.Hour

	// pushRecord is the record size of the one record a push is, and the most bytes Apple takes.
	pushRecord   = 4096
	pushSaltLen  = 16
	pushAuthLen  = 16
	pushPointLen = 65
	pushKeyLen   = 16
	pushNonceLen = 12
	// pushLast is the delimiter that ends the last record.
	pushLast = 2
	// scalarLen is the length of a P-256 scalar, and an ES256 signature is two.
	scalarLen = 32
	sigLen    = 2 * scalarLen

	schemeHTTPS = "https"
)

// The refusals of a push, as the page shows them; none holds the endpoint.
var (
	ErrPushEndpoint = errors.New("the push address is not one of Apple's push service")
	ErrPushKeys     = errors.New("the phone gave no valid push keys")
	ErrPushSend     = errors.New("the notification was not sent")
)

// PushSubscription is what the phone's `pushManager.subscribe` answered: P256dh is an uncompressed P-256 point.
type PushSubscription struct {
	Endpoint     string
	P256dh, Auth []byte
}

// CheckEndpoint is raw as the address of Apple's push service: https on port 443 without userinfo, its host lowercased.
func CheckEndpoint(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, ErrPushEndpoint // a parse error repeats raw
	}

	host, port := strings.ToLower(u.Hostname()), u.Port()

	// The characters also refuse an IPv6 literal, whose zone may end in any name.
	named := strings.HasSuffix(host, pushDomain) && !strings.ContainsFunc(host, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '.' && r != '-'
	})

	if u.Scheme != schemeHTTPS || u.User != nil || port != "" && port != "443" || !named {
		return nil, ErrPushEndpoint
	}

	u.Host = host

	return u, nil
}

// check wants an endpoint of Apple, a point of P-256 and a secret of 16 bytes.
func (s *PushSubscription) check() error {
	if _, err := CheckEndpoint(s.Endpoint); err != nil {
		return err
	}

	if _, err := ecdh.P256().NewPublicKey(s.P256dh); err != nil || len(s.Auth) != pushAuthLen {
		return ErrPushKeys
	}

	return nil
}

// encryptPush is plain as the aes128gcm body of RFC 8291 for the phone of uaPublic and auth. sender and salt must be
// new for each push.
func encryptPush(plain, uaPublic, auth []byte, sender *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	ua, err := ecdh.P256().NewPublicKey(uaPublic)
	if err != nil {
		return nil, ErrPushKeys
	}

	shared, err := sender.ECDH(ua)
	if err != nil {
		return nil, fmt.Errorf("push secret: %w", err)
	}

	from := sender.PublicKey().Bytes()

	secret, err := hkdf.Key(sha256.New, shared, auth, "WebPush: info\x00"+string(uaPublic)+string(from), sha256.Size)
	if err != nil {
		return nil, fmt.Errorf("push secret: %w", err)
	}

	key, err := hkdf.Key(sha256.New, secret, salt, "Content-Encoding: aes128gcm\x00", pushKeyLen)
	if err != nil {
		return nil, fmt.Errorf("push key: %w", err)
	}

	nonce, err := hkdf.Key(sha256.New, secret, salt, "Content-Encoding: nonce\x00", pushNonceLen)
	if err != nil {
		return nil, fmt.Errorf("push nonce: %w", err)
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("push cipher: %w", err)
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("push cipher: %w", err)
	}

	body := binary.BigEndian.AppendUint32(slices.Clone(salt), pushRecord)
	body = append(body, pushPointLen)
	body = append(body, from...)

	if n := len(body) + len(plain) + 1 + gcm.Overhead(); n > pushRecord {
		return nil, fmt.Errorf("a push of %d bytes, over %d", n, pushRecord)
	}

	return gcm.Seal(body, nonce, append(slices.Clone(plain), pushLast), nil), nil
}

// vapidToken is a signed VAPID token and its end.
type vapidToken struct {
	text string
	end  time.Time
}

// pushSender posts pushes, keeping the VAPID token of each origin; contact is the mailto: or https URL the tokens name.
type pushSender struct {
	client  *http.Client
	now     func() time.Time
	contact string

	mu     sync.Mutex
	tokens map[string]vapidToken
}

func newPushSender(now func() time.Time, contact string) *pushSender {
	return &pushSender{now: now, contact: contact, tokens: map[string]vapidToken{}, client: &http.Client{Timeout: pushTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// send posts plain to sub, signed with key, and answers the push service's status. Its errors never hold the endpoint.
func (p *pushSender) send(ctx context.Context, key *ecdsa.PrivateKey, sub *PushSubscription, plain []byte,
	ttl time.Duration,
) (int, error) {
	to, err := CheckEndpoint(sub.Endpoint)
	if err != nil {
		return 0, err
	}

	sender, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return 0, fmt.Errorf("push sender key: %w", err)
	}

	salt := make([]byte, pushSaltLen)
	if _, err = rand.Read(salt); err != nil {
		return 0, fmt.Errorf("push salt: %w", err)
	}

	body, err := encryptPush(plain, sub.P256dh, sub.Auth, sender, salt)
	if err != nil {
		return 0, err
	}

	auth, err := p.authorization("https://"+to.Host, key)
	if err != nil {
		return 0, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, to.String(), bytes.NewReader(body))
	if err != nil {
		return 0, ErrPushEndpoint
	}

	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", strconv.Itoa(int(ttl/time.Second)))

	resp, err := p.client.Do(req)
	if err != nil {
		return 0, unreached(err)
	}

	defer func() { _ = resp.Body.Close() }()

	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, pushAnswerMax))

	return resp.StatusCode, nil
}

// unreached says why no answer came, without err: a *url.Error repeats the endpoint, also through Unwrap.
func unreached(err error) error {
	var (
		dns     *net.DNSError
		timeout net.Error
	)

	switch {
	case errors.As(err, &dns):
		return fmt.Errorf("%w: the name of Apple's push service was not found", ErrPushSend)
	case errors.As(err, &timeout) && timeout.Timeout():
		return fmt.Errorf("%w: Apple's push service did not answer in time", ErrPushSend)
	}

	return fmt.Errorf("%w: no connection to Apple's push service", ErrPushSend)
}

// authorization is the VAPID header for origin, its token reused until vapidSpare before its end.
func (p *pushSender) authorization(origin string, key *ecdsa.PrivateKey) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	now := p.now()

	maps.DeleteFunc(p.tokens, func(_ string, t vapidToken) bool { return t.end.Sub(now) <= vapidSpare })

	t, ok := p.tokens[origin]
	if !ok {
		t.end = now.Add(vapidLife)

		var err error
		if t.text, err = signVAPID(origin, p.contact, t.end, key); err != nil {
			return "", err
		}

		p.tokens[origin] = t
	}

	public, err := key.PublicKey.Bytes()
	if err != nil {
		return "", fmt.Errorf("push key: %w", err)
	}

	return "vapid t=" + t.text + ", k=" + base64.RawURLEncoding.EncodeToString(public), nil
}

// signVAPID is the ES256 JWT of RFC 8292 for origin until end, naming contact.
func signVAPID(origin, contact string, end time.Time, key *ecdsa.PrivateKey) (string, error) {
	claims, err := json.Marshal(map[string]any{"aud": origin, "exp": end.Unix(), "sub": contact})
	if err != nil {
		return "", fmt.Errorf("push token: %w", err)
	}

	text := base64.RawURLEncoding.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." +
		base64.RawURLEncoding.EncodeToString(claims)
	sum := sha256.Sum256([]byte(text))

	r, s, err := ecdsa.Sign(rand.Reader, key, sum[:])
	if err != nil {
		return "", fmt.Errorf("push token: %w", err)
	}

	sig := make([]byte, sigLen)
	r.FillBytes(sig[:scalarLen])
	s.FillBytes(sig[scalarLen:])

	return text + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}
