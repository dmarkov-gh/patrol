package web

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"patrol/internal/features"
	"patrol/internal/remote"
)

const (
	pairPath    = "/patrol/api/remote/pair"
	approvePath = "/patrol/api/remote/approve"
	cancelPath  = "/patrol/api/remote/cancel"
	forgetPath  = "/patrol/api/remote/forget"
	claimPath   = "/patrol/api/remote/claim"
	pollPath    = "/patrol/api/remote/poll"

	deviceCookie = "__Host-patrol-device"
	claimCookie  = "__Host-patrol-claim"
	claimMaxAge  = 120
)

// tailnetOpen are the tailnet routes served without a device: the pair page and what it posts.
var tailnetOpen = map[string]bool{ //nolint:gochecknoglobals // a fixed set
	appRoute: true, assetsRoute: true, themeRoute: true, "POST " + claimPath: true, "POST " + pollPath: true,
}

// secureCookie is a `__Host-` cookie of an https entry for a phone; a negative maxAge clears it.
func secureCookie(name, value string, maxAge int) *http.Cookie {
	return &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: maxAge, Secure: true, HttpOnly: true,
		SameSite: http.SameSiteStrictMode}
}

// devicesOn wants the devices and a transport with a host.
func (s *Server) devicesOn(w http.ResponseWriter) bool {
	if s.tail.devices != nil && s.tail.on() {
		return true
	}

	s.answer(w, http.StatusConflict, "remote is off")

	return false
}

// pairStart opens a pairing on the form's transport, serve without one, and answers the URL with the key in its
// fragment, to this tab alone.
func (s *Server) pairStart(w http.ResponseWriter, r *http.Request) {
	if !s.devicesOn(w) {
		return
	}

	via := s.tail.via(cmp.Or(remote.TransportName(r.PostFormValue("transport")), remote.TransportServe))
	if via.Host == "" {
		s.answer(w, http.StatusConflict, "this transport is off")

		return
	}

	key, until, err := s.tail.devices.Pair(r.Context(), via.Name)
	if err != nil {
		s.answer(w, http.StatusInternalServerError, err.Error())

		return
	}

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	s.writeJSON(w, PairReply{OK: true, URL: "https://" + via.Host + "/patrol#pair=" + key,
		Expires: until.Unix()})
}

// pairApprove approves the claim the form names with the code the user typed.
func (s *Server) pairApprove(w http.ResponseWriter, r *http.Request) {
	if !s.devicesOn(w) {
		return
	}

	switch err := s.tail.devices.Approve(r.Context(), r.PostFormValue("claim"), strings.TrimSpace(r.PostFormValue("code"))); {
	case errors.Is(err, remote.ErrWrongCode), errors.Is(err, remote.ErrNoClaim):
		s.answer(w, http.StatusForbidden, err.Error())
	case err != nil:
		s.answer(w, http.StatusInternalServerError, err.Error())
	default:
		s.answer(w, http.StatusOK, "")
	}
}

// pairCancel ends the open pairing, also one whose transport is closed by now.
func (s *Server) pairCancel(w http.ResponseWriter, r *http.Request) {
	if s.tail.devices == nil {
		s.answer(w, http.StatusConflict, "remote is off")

		return
	}

	s.tail.devices.Cancel(r.Context())
	s.answer(w, http.StatusOK, "")
}

// deviceForget forgets the form's device on loopback; on the tailnet a device forgets only itself, and naming another
// is refused.
func (s *Server) deviceForget(w http.ResponseWriter, r *http.Request) {
	if s.tail.devices == nil {
		s.answer(w, http.StatusConflict, "remote is off")

		return
	}

	by := remote.ByDesktop

	id, err := strconv.ParseInt(r.PostFormValue("id"), 10, 64)
	if entryPointOf(r.Context()) == features.EntryTailnet {
		dev, ok := deviceIn(r.Context())
		if !ok {
			s.answer(w, http.StatusForbidden, remote.RefusedPaired)

			return
		}

		if err == nil && id != dev.ID {
			s.answer(w, http.StatusForbidden, remote.RefusedAction)

			return
		}

		id, err, by = dev.ID, nil, remote.ByDevice

		http.SetCookie(w, secureCookie(deviceCookie, "", -1))
	}

	if err != nil {
		s.answer(w, http.StatusBadRequest, "no device id")

		return
	}

	switch err = s.tail.devices.Forget(r.Context(), id, by); {
	case errors.Is(err, remote.ErrNoDevice):
		s.answer(w, http.StatusNotFound, err.Error())
	case err != nil:
		s.answer(w, http.StatusInternalServerError, err.Error())
	default:
		s.answer(w, http.StatusOK, "")
	}
}

// pairClaim burns the pairing key for the phone that posts it, sets its claim cookie and answers the code.
func (s *Server) pairClaim(w http.ResponseWriter, r *http.Request) {
	if s.tail.devices == nil {
		s.refuseTailnet(w, r, remote.RefusedKey)

		return
	}

	via := s.transportOf(r.Context())
	login, node := via.Caller(r)

	c, err := s.tail.devices.Claim(r.Context(), via.Name, r.PostFormValue("key"), login, node, r.UserAgent())
	if err != nil {
		s.refuseTailnet(w, r, remote.RefusedKey)

		return
	}

	http.SetCookie(w, secureCookie(claimCookie, c.Pending, claimMaxAge))
	w.Header().Set("Content-Type", "application/json")
	s.writeJSON(w, ClaimReply{OK: true, Code: c.Code})
}

// pairPoll answers the claim's state; once approved it sets the device cookie, this once.
func (s *Server) pairPoll(w http.ResponseWriter, r *http.Request) {
	state, token := remote.PollGone, ""
	via := s.transportOf(r.Context())

	if c, err := r.Cookie(claimCookie); err == nil && s.tail.devices != nil {
		var perr error
		if token, state, perr = s.tail.devices.Poll(r.Context(), via.Name, c.Value); perr != nil {
			fmt.Fprintln(s.log, "web: pair a device:", perr)
		}
	}

	switch state {
	case remote.PollApproved:
		http.SetCookie(w, secureCookie(deviceCookie, token, int(via.Life.Seconds())))
		http.SetCookie(w, secureCookie(claimCookie, "", -1))
	case remote.PollGone:
		http.SetCookie(w, secureCookie(claimCookie, "", -1))
	}

	w.Header().Set("Content-Type", "application/json")
	s.writeJSON(w, PollReply{OK: true, State: state})
}
