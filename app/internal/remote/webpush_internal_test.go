package remote

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// The subscription of the example in RFC 8291, section 5.
const (
	rfcUAPublic = "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"
	rfcAuth     = "BTBZMqHH6r4Tts7J_aSIgg"
)

const (
	pushToken    = "s3cret-device-token"
	pushEndpoint = "https://web.push.apple.com/" + pushToken
	pushContact  = "mailto:patrol@example.com"
)

func unbase64(t *testing.T, s string) []byte {
	t.Helper()

	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}

	return b
}

// subscriptionAt is a valid subscription at endpoint.
func subscriptionAt(t *testing.T, endpoint string) PushSubscription {
	t.Helper()

	return PushSubscription{Endpoint: endpoint, P256dh: unbase64(t, rfcUAPublic), Auth: unbase64(t, rfcAuth)}
}

// sentPush is a request the fake push service got.
type sentPush struct {
	url  string
	head http.Header
	body []byte
}

// fakeApple answers each push with status, a redirect to another path, or fails with err.
type fakeApple struct {
	mu     sync.Mutex
	status int
	err    error
	got    []sentPush
}

func (f *fakeApple) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}

	f.got = append(f.got, sentPush{url: r.URL.String(), head: r.Header, body: body})

	if f.err != nil {
		return nil, f.err
	}

	return &http.Response{StatusCode: f.status, Header: http.Header{"Location": {"https://web.push.apple.com/elsewhere"}},
		Body: io.NopCloser(strings.NewReader("{}")), Request: r}, nil
}

func (f *fakeApple) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return len(f.got)
}

// lastMessage is the last push's message, decrypted with the private key of the RFC 8291 subscription.
func (f *fakeApple) lastMessage(t *testing.T) []byte {
	t.Helper()

	f.mu.Lock()
	body := f.got[len(f.got)-1].body
	f.mu.Unlock()

	ua, err := ecdh.P256().NewPrivateKey(unbase64(t, "q1dXpw3UpT5VOmu_cf_v6ih07Aems3njxI-JWgLcM94"))
	if err != nil {
		t.Fatal(err)
	}

	// The header is the salt, the record size, the key id's length and the sender's public key.
	salt, sender, sealed := body[:16], body[21:21+int(body[20])], body[21+int(body[20]):]

	as, err := ecdh.P256().NewPublicKey(sender)
	if err != nil {
		t.Fatal(err)
	}

	secret, err := ua.ECDH(as)
	if err != nil {
		t.Fatal(err)
	}

	derive := func(secret, salt []byte, info string, n int) []byte {
		out, derr := hkdf.Key(sha256.New, secret, salt, info, n)
		if derr != nil {
			t.Fatal(derr)
		}

		return out
	}
	ikm := derive(secret, unbase64(t, rfcAuth), "WebPush: info\x00"+string(ua.PublicKey().Bytes())+string(sender), 32)

	block, err := aes.NewCipher(derive(ikm, salt, "Content-Encoding: aes128gcm\x00", 16))
	if err != nil {
		t.Fatal(err)
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}

	plain, err := gcm.Open(nil, derive(ikm, salt, "Content-Encoding: nonce\x00", 12), sealed, nil)
	if err != nil {
		t.Fatal(err)
	}

	return plain[:bytes.LastIndexByte(plain, 2)]
}

func TestEncryptPushRFC8291(t *testing.T) {
	t.Parallel()

	sender, err := ecdh.P256().NewPrivateKey(unbase64(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}

	got, err := encryptPush([]byte("When I grow up, I want to be a watermelon"), unbase64(t, rfcUAPublic), unbase64(t, rfcAuth),
		sender, unbase64(t, "DGv6ra1nlYgDCS1FRnbzlw"))
	if err != nil {
		t.Fatal(err)
	}

	const want = "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_" +
		"yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if text := base64.RawURLEncoding.EncodeToString(got); text != want {
		t.Errorf("body\n%s, want\n%s", text, want)
	}

	if _, err = encryptPush(make([]byte, pushRecord), unbase64(t, rfcUAPublic), unbase64(t, rfcAuth), sender,
		make([]byte, pushSaltLen)); err == nil {
		t.Error("a message over one record passed")
	}
}

// badEndpoints are the addresses patrol neither keeps nor sends to.
func badEndpoints() map[string]string {
	return map[string]string{
		"http":            "http://web.push.apple.com/x",
		"userinfo":        "https://user@web.push.apple.com/x",
		"no dot boundary": "https://evilpush.apple.com/x",
		"foreign suffix":  "https://push.apple.com.example.com/x",
		"bare domain":     "https://push.apple.com/x",
		"trailing dot":    "https://web.push.apple.com./x",
		"IPv4":            "https://17.0.0.1/x",
		"IPv6":            "https://[2620:149::1]/x",
		"IPv6 zone":       "https://[fe80::1%25.push.apple.com]/x",
		"port":            "https://web.push.apple.com:8443/x",
		"no host":         "https:web.push.apple.com/x",
		"unparsable":      "https://web.push.apple.com/%zz",
		"empty":           "",
	}
}

func TestCheckEndpoint(t *testing.T) {
	t.Parallel()

	for name, raw := range badEndpoints() {
		if u, err := CheckEndpoint(raw); !errors.Is(err, ErrPushEndpoint) {
			t.Errorf("%s: %v, %v", name, u, err)
		}
	}

	for _, raw := range []string{pushEndpoint, "https://WEB.Push.Apple.com:443/" + pushToken} {
		if u, err := CheckEndpoint(raw); err != nil || u.String() != pushEndpoint {
			t.Errorf("%s: %v, %v", raw, u, err)
		}
	}
}

func TestSendRefusesRedirectAndBadEndpoint(t *testing.T) {
	t.Parallel()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	apple := &fakeApple{status: http.StatusTemporaryRedirect}
	p := newPushSender(time.Now, pushContact)
	p.client.Transport = apple

	for name, raw := range badEndpoints() {
		sub := subscriptionAt(t, raw)
		if _, err = p.send(t.Context(), key, &sub, []byte("x"), pushTTL); !errors.Is(err, ErrPushEndpoint) || apple.count() != 0 {
			t.Errorf("%s: %v, %d requests", name, err, apple.count())
		}
	}

	sub := subscriptionAt(t, pushEndpoint)
	if status, serr := p.send(t.Context(), key, &sub, []byte("x"), pushTTL); serr != nil || status != http.StatusTemporaryRedirect || apple.count() != 1 {
		t.Errorf("a redirect: %d, %v, %d requests", status, serr, apple.count())
	}

	for name, cause := range map[string]error{"refused": errors.New("dial " + pushEndpoint), "deadline": context.DeadlineExceeded,
		"dns": &net.DNSError{Err: "no such host", Name: pushEndpoint}} {
		apple.err = cause

		if _, err = p.send(t.Context(), key, &sub, []byte("x"), pushTTL); !errors.Is(err, ErrPushSend) {
			t.Fatalf("%s: %v", name, err)
		}

		for ; err != nil; err = errors.Unwrap(err) {
			if strings.Contains(err.Error(), pushToken) {
				t.Errorf("%s: the error names the endpoint: %v", name, err)
			}
		}
	}
}

// Each push has its own sender key and salt; the VAPID token stays for an hour at least and is signed for the origin.
func TestSendSignsAndSalts(t *testing.T) {
	t.Parallel()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	c := &clock{at: time.Unix(1_800_000_000, 0)}
	apple := &fakeApple{status: http.StatusCreated}
	p := newPushSender(c.now, pushContact)
	p.client.Transport = apple
	sub := subscriptionAt(t, pushEndpoint)

	for _, wait := range []time.Duration{0, time.Hour, vapidLife} {
		c.add(wait)

		if _, err = p.send(t.Context(), key, &sub, []byte("x"), pushTTL); err != nil {
			t.Fatal(err)
		}
	}

	first, second, third := apple.got[0], apple.got[1], apple.got[2]

	head := pushSaltLen + 5
	if bytes.Equal(first.body[:pushSaltLen], second.body[:pushSaltLen]) ||
		bytes.Equal(first.body[head:head+pushPointLen], second.body[head:head+pushPointLen]) {
		t.Error("two pushes share a salt or a sender key")
	}

	if first.head.Get("Authorization") != second.head.Get("Authorization") ||
		first.head.Get("Authorization") == third.head.Get("Authorization") {
		t.Error("the VAPID token was not kept for an hour or not renewed at its end")
	}

	if first.url != pushEndpoint || first.head.Get("Content-Encoding") != "aes128gcm" || first.head.Get("TTL") != "300" {
		t.Errorf("request %s %v", first.url, first.head)
	}

	token, _, ok := strings.Cut(strings.TrimPrefix(first.head.Get("Authorization"), "vapid t="), ", k=")
	parts := strings.Split(token, ".")

	if !ok || len(parts) != 3 {
		t.Fatalf("authorization %q", first.head.Get("Authorization"))
	}

	var claims struct {
		Aud string `json:"aud"`
		Sub string `json:"sub"`
		Exp int64  `json:"exp"`
	}
	if err = json.Unmarshal(unbase64(t, parts[1]), &claims); err != nil {
		t.Fatal(err)
	}

	if left := time.Unix(claims.Exp, 0).Sub(time.Unix(1_800_000_000, 0)); claims.Aud != "https://web.push.apple.com" ||
		claims.Sub != pushContact || left <= 0 || left > 24*time.Hour {
		t.Errorf("claims %+v", claims)
	}

	sum, sig := sha256.Sum256([]byte(parts[0]+"."+parts[1])), unbase64(t, parts[2])
	if len(sig) != 2*scalarLen || !ecdsa.Verify(&key.PublicKey, sum[:], new(big.Int).SetBytes(sig[:scalarLen]),
		new(big.Int).SetBytes(sig[scalarLen:])) {
		t.Error("the VAPID token is not signed by the key")
	}
}
