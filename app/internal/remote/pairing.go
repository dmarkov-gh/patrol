package remote

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"time"
)

const (
	pairLife      = 2 * time.Minute
	keyBytes      = 16
	pendingBytes  = 32
	claimIDBytes  = 8
	tokenBytes    = 32
	codeSpace     = 1_000_000
	maxCodeMisses = 5
	nameMax       = 64
)

// The states Poll answers.
const (
	PollWaiting  = "waiting"
	PollGone     = "gone"
	PollApproved = "approved"
)

var (
	// ErrPairingClosed: no key is live, it expired or a claim already used it.
	ErrPairingClosed = errors.New("no pairing is open")
	// ErrWrongKey, a key of another transport included, leaves the pairing open.
	ErrWrongKey = errors.New("wrong pairing key")
	// ErrNoClaim: the claim id names no live claim.
	ErrNoClaim = errors.New("the claim is gone")
	// ErrWrongCode: the code is not the claim's; the last allowed miss destroys the claim.
	ErrWrongCode = errors.New("wrong code")
)

// Claim is what the claiming phone gets: the claim's id, its pending secret and the code the user types on the desktop.
type Claim struct {
	ID, Pending, Code string
}

type claim struct {
	Claim

	transport         TransportName
	login, node, name string
	at, until         time.Time
	misses            int
	approved          bool
}

// PairingView is the pairing as the desktop page shows it: never the key or the code.
type PairingView struct {
	Open      bool
	Transport TransportName
	Expires   int64
	Claim     *ClaimView
}

// ClaimView is the claimer as the desktop page shows it.
type ClaimView struct {
	ID, Login, Node, Name string
	At                    int64
}

// pairing is the one open pairing: a live key of its transport, or the claim that burnt it.
type pairing struct {
	transport TransportName
	key       string
	until     time.Time
	claim     *claim
}

// start draws a new key for a phone on t, ending any key or claim before it.
func (p *pairing) start(now time.Time, t TransportName) (string, time.Time, error) {
	key, err := randText(keyBytes)
	if err != nil {
		return "", time.Time{}, err
	}

	*p = pairing{transport: t, key: key, until: now.Add(pairLife)}

	return key, p.until, nil
}

// take burns a live key of t for a new claim by login on node.
func (p *pairing) take(now time.Time, t TransportName, key, login, node, name string) (Claim, error) {
	if p.key == "" || !now.Before(p.until) {
		p.key = ""

		return Claim{}, ErrPairingClosed
	}

	if t == "" || t != p.transport || subtle.ConstantTimeCompare([]byte(key), []byte(p.key)) != 1 {
		return Claim{}, ErrWrongKey
	}

	c := &claim{transport: t, login: login, node: node, name: cutName(name), at: now, until: now.Add(pairLife)}

	var err error
	if c.ID, err = randText(claimIDBytes); err != nil {
		return Claim{}, err
	}

	if c.Pending, err = randText(pendingBytes); err != nil {
		return Claim{}, err
	}

	if c.Code, err = randCode(); err != nil {
		return Claim{}, err
	}

	*p = pairing{claim: c}

	return c.Claim, nil
}

// live is the claim id names, nil when none lives.
func (p *pairing) live(now time.Time, id string) *claim {
	if p.claim == nil || !now.Before(p.claim.until) {
		p.claim = nil

		return nil
	}

	if id != "" && subtle.ConstantTimeCompare([]byte(id), []byte(p.claim.ID)) != 1 {
		return nil
	}

	return p.claim
}

// approve marks the claim id names when code is its own; destroyed says the miss ended it.
func (p *pairing) approve(now time.Time, id, code string) (bool, error) {
	c := p.live(now, id)
	if c == nil || id == "" {
		return false, ErrNoClaim
	}

	if subtle.ConstantTimeCompare([]byte(code), []byte(c.Code)) != 1 {
		c.misses++
		if c.misses >= maxCodeMisses {
			p.claim = nil

			return true, ErrWrongCode
		}

		return false, ErrWrongCode
	}

	c.approved = true

	return false, nil
}

// handOut takes the approved claim for the holder of its pending secret on its transport t, once.
func (p *pairing) handOut(now time.Time, t TransportName, pending string) (approved *claim, state string) {
	c := p.live(now, "")
	if c == nil || t != c.transport || pending == "" || subtle.ConstantTimeCompare([]byte(pending), []byte(c.Pending)) != 1 {
		return nil, PollGone
	}

	if !c.approved {
		return nil, PollWaiting
	}

	p.claim = nil

	return c, PollApproved
}

func (p *pairing) view(now time.Time) PairingView {
	if c := p.live(now, ""); c != nil {
		return PairingView{Open: true, Transport: c.transport, Expires: c.until.Unix(),
			Claim: &ClaimView{ID: c.ID, Login: c.login, Node: c.node, Name: c.name, At: c.at.Unix()}}
	}

	if p.key != "" && now.Before(p.until) {
		return PairingView{Open: true, Transport: p.transport, Expires: p.until.Unix()}
	}

	return PairingView{}
}

func (p *pairing) open(now time.Time) bool { return p.view(now).Open }

func randText(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("random: %w", err)
	}

	return base64.RawURLEncoding.EncodeToString(b), nil
}

func randCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(codeSpace))
	if err != nil {
		return "", fmt.Errorf("random: %w", err)
	}

	return fmt.Sprintf("%06d", n.Int64()), nil
}

func cutName(s string) string {
	r := []rune(s)
	if len(r) > nameMax {
		return string(r[:nameMax])
	}

	return s
}
