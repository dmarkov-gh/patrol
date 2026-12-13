// Package remotetest is a phone's passkey for tests: it answers challenges as a WebAuthn authenticator does.
package remotetest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"slices"
	"testing"
)

// The flags of the authenticator data: user present, user verified, credential attested.
const (
	Present  = 0x01
	Verified = 0x04
	Attested = 0x40
)

const aaguidLen = 16

// Key is one passkey: its credential id, private key and public key as SPKI DER.
type Key struct {
	ID, SPKI []byte

	priv *ecdsa.PrivateKey
}

// Parts is what an answer is built of, for a test to spoil one before it is signed.
type Parts struct {
	Type, Challenge, Origin, RP string
	CrossOrigin                 bool
	Flags                       byte
	Count                       uint32
	Credential                  []byte
	// Forged signs with another key.
	Forged bool
}

// Answer is the raw fields of a registration, whose Signature is empty, or of an assertion.
type Answer struct {
	Credential, ClientData, AuthData, Signature []byte
}

// NewKey draws a P-256 passkey.
func NewKey(tb testing.TB) *Key {
	tb.Helper()

	const idLen = 20

	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		tb.Fatal(err)
	}

	spki, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		tb.Fatal(err)
	}

	id := make([]byte, idLen)
	if _, err = rand.Read(id); err != nil {
		tb.Fatal(err)
	}

	return &Key{ID: id, SPKI: spki, priv: priv}
}

// Register answers the registration challenge of host, its parts changed by spoil.
func (k *Key) Register(tb testing.TB, host, challenge string, spoil ...func(*Parts)) Answer {
	tb.Helper()

	p := k.parts("webauthn.create", host, challenge, Present|Verified|Attested, spoil)
	auth := slices.Concat(authData(p), make([]byte, aaguidLen))
	auth = binary.BigEndian.AppendUint16(auth, uint16(len(p.Credential))) //nolint:gosec // a short test id

	return Answer{Credential: k.ID, ClientData: clientData(tb, p), AuthData: append(auth, p.Credential...)}
}

// Assert signs an action's challenge for host, its parts changed by spoil.
func (k *Key) Assert(tb testing.TB, host, challenge string, spoil ...func(*Parts)) Answer {
	tb.Helper()

	p := k.parts("webauthn.get", host, challenge, Present|Verified, spoil)
	a := Answer{Credential: p.Credential, ClientData: clientData(tb, p), AuthData: authData(p)}

	signer := k.priv
	if p.Forged {
		signer = NewKey(tb).priv
	}

	client := sha256.Sum256(a.ClientData)
	signed := sha256.Sum256(slices.Concat(a.AuthData, client[:]))

	var err error
	if a.Signature, err = ecdsa.SignASN1(rand.Reader, signer, signed[:]); err != nil {
		tb.Fatal(err)
	}

	return a
}

func (k *Key) parts(kind, host, challenge string, flags byte, spoil []func(*Parts)) *Parts {
	p := &Parts{Type: kind, Challenge: challenge, Origin: "https://" + host, RP: host, Flags: flags, Credential: k.ID}
	for _, f := range spoil {
		f(p)
	}

	return p
}

func clientData(tb testing.TB, p *Parts) []byte {
	tb.Helper()

	b, err := json.Marshal(map[string]any{"type": p.Type, "challenge": p.Challenge, "origin": p.Origin, "crossOrigin": p.CrossOrigin})
	if err != nil {
		tb.Fatal(err)
	}

	return b
}

func authData(p *Parts) []byte {
	rp := sha256.Sum256([]byte(p.RP))

	return binary.BigEndian.AppendUint32(append(rp[:], p.Flags), p.Count)
}
