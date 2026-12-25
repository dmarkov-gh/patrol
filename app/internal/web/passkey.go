package web

import (
	"cmp"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"patrol/internal/remote"
)

const (
	webauthnOptionsPath   = "/patrol/api/remote/passkey/options"
	webauthnRegisterPath  = "/patrol/api/remote/passkey/register"
	webauthnChallengePath = "/patrol/api/remote/passkey/challenge"

	fieldCredential = remote.PasskeyPrefix + "credential"
	fieldClient     = remote.PasskeyPrefix + "client"
	fieldAuth       = remote.PasskeyPrefix + "auth"
	fieldSignature  = remote.PasskeyPrefix + "signature"
	fieldKey        = remote.PasskeyPrefix + "key"
	fieldAlgorithm  = remote.PasskeyPrefix + "alg"
	fieldPath       = remote.PasskeyPrefix + "path"

	// metaOn is the content of the patrol-passkey tag of a phone that has its passkey and of the patrol-push tag of a
	// subscribed one.
	metaOn = "on"
	// confirmHeader holds the whole seconds the device's window stays open, 0 when it is closed, on each action's answer.
	confirmHeader = "Patrol-Confirm"
)

// phonePostOK judges a paired phone's POST past the page token: forgetting itself and its beat pass, the passkey routes have a
// limit of their own, any other is an action, which wants an assertion or the device's open window.
func (s *Server) phonePostOK(w http.ResponseWriter, r *http.Request, dev *remote.Device, pattern string) bool {
	switch pattern {
	case "POST " + forgetPath, "POST " + herePath:
		return true
	case "POST " + webauthnOptionsPath, "POST " + webauthnRegisterPath, "POST " + webauthnChallengePath:
		return s.withinLimit(w, r, s.challenges, dev)
	}

	via := s.transportOf(r.Context())

	var err error

	switch {
	case !dev.HasPasskey():
		err = remote.ErrNoPasskey
	case hasPasskeyField(r) || s.tail.devices.Window(dev, via.Name) == 0:
		err = s.assertAction(r, dev, &via)
	}

	w.Header().Set(confirmHeader, strconv.FormatInt(int64(s.tail.devices.Window(dev, via.Name)/time.Second), 10))

	if err != nil {
		s.refusePasskey(w, r, err)

		return false
	}

	return s.withinLimit(w, r, s.phone, dev)
}

// hasPasskeyField says r's form holds a field of the passkey.
func hasPasskeyField(r *http.Request) bool {
	for name := range r.PostForm {
		if strings.HasPrefix(name, remote.PasskeyPrefix) {
			return true
		}
	}

	return false
}

// assertAction checks the assertion of the action r posts and opens the device's window on via.
func (s *Server) assertAction(r *http.Request, dev *remote.Device, via *transport) error {
	action, err := remote.ActionHash(r.Method, r.URL, r.PostForm)
	if err != nil {
		return err
	}

	err = s.tail.devices.Assert(via.Host, dev, &remote.Assertion{
		Credential: passkeyBytes(r, fieldCredential), ClientData: passkeyBytes(r, fieldClient),
		AuthData: passkeyBytes(r, fieldAuth), Signature: passkeyBytes(r, fieldSignature),
	}, action)
	if err != nil {
		return err
	}

	s.tail.devices.OpenWindow(dev, via.Name)

	return nil
}

// passkeyBytes is a base64url field of the passkey, nil when it is missing or malformed.
func passkeyBytes(r *http.Request, name string) []byte {
	b, err := base64.RawURLEncoding.DecodeString(r.PostFormValue(name))
	if err != nil {
		return nil
	}

	return b
}

// refusePasskey answers a refusal of package remote with its own text; any other error is patrol's fault.
func (s *Server) refusePasskey(w http.ResponseWriter, r *http.Request, err error) {
	for _, refusal := range []error{remote.ErrNoPasskey, remote.ErrPasskey, remote.ErrHasPasskey, remote.ErrPasskeyLate,
		remote.ErrPasskeyKey} {
		if !errors.Is(err, refusal) {
			continue
		}

		reason := remote.RefusedPasskey
		if errors.Is(err, remote.ErrNoPasskey) {
			reason = remote.RefusedNoPasskey
		}

		s.recordRefused(r, reason)
		s.answer(w, http.StatusForbidden, refusal.Error())

		return
	}

	fmt.Fprintln(s.log, "web: passkey:", err)
	s.answer(w, http.StatusInternalServerError, "the passkey could not be checked; nothing was done")
}

// onDevice gives h the paired device of the request.
func (s *Server) onDevice(h func(http.ResponseWriter, *http.Request, *remote.Device)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		dev, ok := deviceIn(r.Context())
		if !ok {
			s.answer(w, http.StatusForbidden, remote.RefusedPaired)

			return
		}

		h(w, r, dev)
	}
}

// passkeyOptions answers what the phone creates its passkey with; the user handle is a new random one each time.
func (s *Server) passkeyOptions(w http.ResponseWriter, r *http.Request, dev *remote.Device) {
	challenge, err := s.tail.devices.OfferPasskey(dev)
	if err != nil {
		s.refusePasskey(w, r, err)

		return
	}

	handle, err := randomHex()
	if err != nil {
		s.refusePasskey(w, r, err)

		return
	}

	w.Header().Set("Content-Type", "application/json")
	s.writeJSON(w, PasskeyOptionsReply{PasskeyReply: s.passkeyReply(r, challenge), Handle: handle,
		Name: cmp.Or(dev.Login, dev.Name)})
}

// passkeyRegister keeps the passkey the phone created.
func (s *Server) passkeyRegister(w http.ResponseWriter, r *http.Request, dev *remote.Device) {
	alg, err := strconv.Atoi(r.PostFormValue(fieldAlgorithm))
	if err != nil {
		alg = 0
	}

	if err = s.tail.devices.RegisterPasskey(r.Context(), s.transportOf(r.Context()).Host, dev, &remote.Registration{
		Credential: passkeyBytes(r, fieldCredential), ClientData: passkeyBytes(r, fieldClient),
		AuthData: passkeyBytes(r, fieldAuth), PublicKey: passkeyBytes(r, fieldKey), Algorithm: alg,
	}); err != nil {
		s.refusePasskey(w, r, err)

		return
	}

	s.answer(w, http.StatusOK, "")
}

// passkeyChallenge answers the challenge of the action whose path and own form it gets.
func (s *Server) passkeyChallenge(w http.ResponseWriter, r *http.Request, dev *remote.Device) {
	target, err := url.Parse(r.PostFormValue(fieldPath))
	if err != nil {
		s.answer(w, http.StatusBadRequest, "bad action path")

		return
	}

	action, err := remote.ActionHash(http.MethodPost, target, r.PostForm)
	if err != nil {
		s.refusePasskey(w, r, err)

		return
	}

	challenge, err := s.tail.devices.Challenge(dev, action)
	if err != nil {
		s.refusePasskey(w, r, err)

		return
	}

	w.Header().Set("Content-Type", "application/json")
	s.writeJSON(w, PasskeyChallengeReply{PasskeyReply: s.passkeyReply(r, challenge),
		Credential: base64.RawURLEncoding.EncodeToString(dev.Credential)})
}

func (s *Server) passkeyReply(r *http.Request, challenge string) PasskeyReply {
	return PasskeyReply{OK: true, Challenge: challenge,
		RP: remote.RelyingParty(s.transportOf(r.Context()).Host)}
}

// passkeyMeta is the head tag saying whether a paired phone has its passkey, else until when it may register one.
func passkeyMeta(dev *remote.Device) string {
	state := metaOn
	if !dev.HasPasskey() {
		state = strconv.FormatInt(dev.PasskeyUntil().Unix(), 10)
	}

	return `<meta name="patrol-passkey" content="` + state + `">`
}

// confirmMeta is the head tag saying when the open window of dev on t ends, "" when it is closed.
func (s *Server) confirmMeta(dev *remote.Device, t remote.TransportName) string {
	left := s.tail.devices.Window(dev, t)
	if left == 0 {
		return ""
	}

	return `<meta name="patrol-confirm" content="` + strconv.FormatInt(time.Now().Add(left).Unix(), 10) + `">`
}
