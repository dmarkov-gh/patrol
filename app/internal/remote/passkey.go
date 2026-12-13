package remote

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"

	"patrol/internal/journal"
)

const (
	// passkeyWindow is how long after its pairing a phone may register its passkey.
	passkeyWindow  = 10 * time.Minute
	challengeLife  = 2 * time.Minute
	challengeBytes = 32
	// maxChallenges is how many challenges a device holds, the oldest dropped.
	maxChallenges = 4

	// algES256 is the COSE id of ECDSA on P-256 with SHA-256.
	algES256 = -7

	typeCreate = "webauthn.create"
	typeGet    = "webauthn.get"

	// FieldPageToken is the form field of the page token; a field of PasskeyPrefix belongs to the passkey. Neither is
	// part of an action.
	FieldPageToken = "t"
	PasskeyPrefix  = "passkey_"
)

// The layout of WebAuthn's authenticator data: the hash of the relying party id, the flags and a counter, then in a
// registration an AAGUID, the length of the credential id and the id.
const (
	flagsAt      = sha256.Size
	authDataMin  = flagsAt + 1 + 4
	credLenAt    = authDataMin + 16
	credentialAt = credLenAt + 2

	flagPresent  = 0x01
	flagVerified = 0x04
	flagAttested = 0x40
)

// The refusals of a passkey, as the phone shows them.
var (
	ErrNoPasskey   = errors.New("this phone has no passkey; add one at the top of the page")
	ErrPasskey     = errors.New("the passkey was not accepted; nothing was done")
	ErrHasPasskey  = errors.New("this phone already has a passkey")
	ErrPasskeyLate = errors.New("the 10 minutes to add a passkey have passed; press Forget this device and pair again")
	ErrPasskeyKey  = errors.New("the phone gave no ES256 passkey, the only kind patrol takes")
)

// Registration is what the phone's `navigator.credentials.create` answered; PublicKey is SPKI DER.
type Registration struct {
	Credential, ClientData, AuthData, PublicKey []byte
	Algorithm                                   int
}

// Assertion is what the phone's `navigator.credentials.get` answered.
type Assertion struct {
	Credential, ClientData, AuthData, Signature []byte
}

// challenge is one unused challenge of a device: for its registration, or for the one action of that hash.
type challenge struct {
	text     string
	register bool
	action   [sha256.Size]byte
	until    time.Time
}

// RelyingParty is the WebAuthn relying party id of the entry of host, whose port it drops.
func RelyingParty(host string) string {
	host = normal(host)
	if name, _, err := net.SplitHostPort(host); err == nil {
		return name
	}

	return host
}

// PasskeyUntil is when the device's registration of a passkey closes.
func (d *Device) PasskeyUntil() time.Time { return time.Unix(d.Created, 0).Add(passkeyWindow) }

// HasPasskey says the device registered a passkey.
func (d *Device) HasPasskey() bool { return len(d.Credential) > 0 }

// ActionHash names the action a challenge is bound to: the method, path, query and form without the page token and the
// passkey's own fields.
func ActionHash(method string, u *url.URL, form url.Values) ([sha256.Size]byte, error) {
	form = maps.Clone(form)
	maps.DeleteFunc(form, func(k string, _ []string) bool {
		return k == FieldPageToken || strings.HasPrefix(k, PasskeyPrefix)
	})

	b, err := json.Marshal([][]byte{[]byte(method), []byte(u.EscapedPath()), []byte(u.RawQuery), []byte(form.Encode())})
	if err != nil {
		return [sha256.Size]byte{}, fmt.Errorf("action hash: %w", err)
	}

	return sha256.Sum256(b), nil
}

// OfferPasskey answers the challenge dev registers its passkey with.
func (d *Devices) OfferPasskey(dev *Device) (string, error) {
	if err := d.mayRegister(dev); err != nil {
		return "", err
	}

	return d.issue(dev.ID, &challenge{register: true})
}

// RegisterPasskey keeps the passkey of r on dev, once and within passkeyWindow of its pairing.
func (d *Devices) RegisterPasskey(ctx context.Context, host string, dev *Device, r *Registration) error {
	if err := d.mayRegister(dev); err != nil {
		return err
	}

	if err := checkClient(host, r.ClientData, typeCreate, func(text string) bool {
		c := d.take(dev.ID, text)

		return c != nil && c.register
	}); err != nil {
		return err
	}

	if err := checkRegistration(host, r); err != nil {
		return err
	}

	done, err := d.st.SetPasskey(ctx, dev.ID, d.now().Add(-passkeyWindow).Unix(), r.Credential, r.PublicKey,
		&journal.Event{Kind: KindPasskey, Actor: actorUser, Text: fmt.Sprintf("added a passkey to device %d", dev.ID)})
	if err != nil {
		return err
	}

	if !done {
		return ErrHasPasskey
	}

	d.changed()

	return nil
}

// Challenge answers the challenge dev signs the action of that hash with.
func (d *Devices) Challenge(dev *Device, action [sha256.Size]byte) (string, error) {
	if !dev.HasPasskey() {
		return "", ErrNoPasskey
	}

	return d.issue(dev.ID, &challenge{action: action})
}

// Assert passes a once when dev's passkey signed a challenge of that action with the user verified.
func (d *Devices) Assert(host string, dev *Device, a *Assertion, action [sha256.Size]byte) error {
	if !dev.HasPasskey() {
		return ErrNoPasskey
	}

	if err := checkClient(host, a.ClientData, typeGet, func(text string) bool {
		c := d.take(dev.ID, text)

		return c != nil && !c.register && c.action == action
	}); err != nil {
		return err
	}

	return checkAssertion(host, a, dev.Credential, dev.PublicKey)
}

// windowKey is whose confirm window it is.
type windowKey struct {
	device    int64
	transport TransportName
}

// SetWindow sets how long after an accepted assertion a device's window stays open; 0 keeps windows off.
func (d *Devices) SetWindow(length time.Duration) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.window = length
}

// OpenWindow opens the window of dev on t for its whole length from now, dropping the ended ones of every device.
func (d *Devices) OpenWindow(dev *Device, t TransportName) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.window <= 0 {
		return
	}

	// Round drops the monotonic clock, which stands still while the Mac sleeps.
	now := d.now().Round(0)

	maps.DeleteFunc(d.windows, func(_ windowKey, end time.Time) bool { return !now.Before(end) })
	d.windows[windowKey{dev.ID, t}] = now.Add(d.window)
}

// Window is how long the window of dev on t stays open, 0 when it is closed.
func (d *Devices) Window(dev *Device, t TransportName) time.Duration {
	d.mu.Lock()
	defer d.mu.Unlock()

	end, ok := d.windows[windowKey{dev.ID, t}]
	if !ok {
		return 0
	}

	return max(0, end.Sub(d.now()))
}

// CloseWindows ends the windows of every device on t.
func (d *Devices) CloseWindows(t TransportName) {
	d.mu.Lock()
	defer d.mu.Unlock()

	maps.DeleteFunc(d.windows, func(k windowKey, _ time.Time) bool { return k.transport == t })
}

func refusedPasskey(why string) error { return fmt.Errorf("%w: %s", ErrPasskey, why) }

func (d *Devices) mayRegister(dev *Device) error {
	switch {
	case dev.Kind != DevicePhone:
		return refusedPasskey(RefusedKind)
	case dev.HasPasskey():
		return ErrHasPasskey
	case d.now().Unix() > dev.PasskeyUntil().Unix():
		return ErrPasskeyLate
	}

	return nil
}

// issue draws c's text and keeps it for device id, dropping the expired ones of every device.
func (d *Devices) issue(id int64, c *challenge) (string, error) {
	text, err := randText(challengeBytes)
	if err != nil {
		return "", err
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	now := d.now()
	c.text, c.until = text, now.Add(challengeLife)

	for k, list := range d.challenges {
		list = slices.DeleteFunc(list, func(old *challenge) bool { return !now.Before(old.until) })
		if len(list) == 0 {
			delete(d.challenges, k)

			continue
		}

		d.challenges[k] = list
	}

	list := d.challenges[id]
	list = append(list, c)
	d.challenges[id] = list[max(0, len(list)-maxChallenges):]

	return text, nil
}

// take removes the challenge of device id by its text, so it never passes twice; nil when the device holds none.
func (d *Devices) take(id int64, text string) *challenge {
	d.mu.Lock()
	defer d.mu.Unlock()

	list := d.challenges[id]

	k := slices.IndexFunc(list, func(c *challenge) bool { return c.text == text })
	if k < 0 {
		return nil
	}

	c := list[k]
	d.challenges[id] = slices.Delete(list, k, k+1)

	if !d.now().Before(c.until) {
		return nil
	}

	return c
}

// clientData is the part of WebAuthn's clientDataJSON the checks read.
//
//nolint:tagliatelle // WebAuthn wire format
type clientData struct {
	Type        string `json:"type"`
	Challenge   string `json:"challenge"`
	Origin      string `json:"origin"`
	CrossOrigin bool   `json:"crossOrigin"`
}

// checkClient uses up the challenge raw names, whatever else is wrong, and wants the type and the origin of host, its
// port included; use says the challenge was live and meant for this.
func checkClient(host string, raw []byte, kind string, use func(text string) bool) error {
	var c clientData
	if err := json.Unmarshal(raw, &c); err != nil {
		return refusedPasskey("client data")
	}

	used := use(c.Challenge)

	switch {
	case !used:
		return refusedPasskey("challenge")
	case c.Type != kind:
		return refusedPasskey("type")
	case c.Origin != "https://"+normal(host) || c.CrossOrigin:
		return refusedPasskey(RefusedOrigin)
	}

	return nil
}

// checkRegistration wants r attested for host with the user verified, naming its own credential and an ES256 key.
func checkRegistration(host string, r *Registration) error {
	if err := checkAuthData(host, r.AuthData, flagPresent|flagVerified|flagAttested); err != nil {
		return err
	}

	if !bytes.Equal(attestedCredential(r.AuthData), r.Credential) || len(r.Credential) == 0 {
		return refusedPasskey("foreign credential id")
	}

	if _, ok := p256Key(r.PublicKey); !ok || r.Algorithm != algES256 {
		return ErrPasskeyKey
	}

	return nil
}

// checkAssertion wants a signed for host by the credential of that SPKI DER key with the user verified.
func checkAssertion(host string, a *Assertion, credential, publicKey []byte) error {
	if !bytes.Equal(a.Credential, credential) {
		return refusedPasskey("foreign credential id")
	}

	if err := checkAuthData(host, a.AuthData, flagPresent|flagVerified); err != nil {
		return err
	}

	key, ok := p256Key(publicKey)
	if !ok {
		return refusedPasskey("stored key")
	}

	client := sha256.Sum256(a.ClientData)
	signed := sha256.Sum256(slices.Concat(a.AuthData, client[:]))

	if !ecdsa.VerifyASN1(key, signed[:], a.Signature) {
		return refusedPasskey("signature")
	}

	return nil
}

func checkAuthData(host string, data []byte, flags byte) error {
	rp := sha256.Sum256([]byte(RelyingParty(host)))

	switch {
	case len(data) < authDataMin || !bytes.Equal(data[:flagsAt], rp[:]):
		return refusedPasskey("relying party")
	case data[flagsAt]&flags != flags:
		return refusedPasskey("user not verified")
	}

	return nil
}

// attestedCredential is the credential id a registration's authenticator data names, nil when it is cut short.
func attestedCredential(data []byte) []byte {
	if len(data) < credentialAt {
		return nil
	}

	n := int(binary.BigEndian.Uint16(data[credLenAt:credentialAt]))
	if len(data) < credentialAt+n {
		return nil
	}

	return data[credentialAt : credentialAt+n]
}

func p256Key(der []byte) (*ecdsa.PublicKey, bool) {
	parsed, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, false
	}

	key, ok := parsed.(*ecdsa.PublicKey)

	return key, ok && key.Curve == elliptic.P256()
}
