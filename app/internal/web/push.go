package web

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"patrol/internal/features"
	"patrol/internal/remote"
)

const (
	pushSubscribePath = "/patrol/api/remote/push/subscribe"
	pushTestPath      = "/patrol/api/remote/push/test"
)

// pushSubscribe keeps the push subscription of the phone that posts it, on serve only.
func (s *Server) pushSubscribe(w http.ResponseWriter, r *http.Request, dev *remote.Device) {
	if s.transportOf(r.Context()).Name != remote.TransportServe {
		s.answer(w, http.StatusForbidden, remote.RefusedTransport)

		return
	}

	s.answerPush(w, s.tail.devices.Subscribe(r.Context(), dev, remote.PushSubscription{
		Endpoint: r.PostFormValue("endpoint"), P256dh: passkeyBytes(r, "p256dh"), Auth: passkeyBytes(r, "auth"),
	}), "")
}

// pushTest sends a test notification to the form's device on loopback; a phone on serve sends one only to itself, and
// naming another is refused.
func (s *Server) pushTest(w http.ResponseWriter, r *http.Request) {
	if s.tail.devices == nil {
		s.answer(w, http.StatusConflict, "remote is off")

		return
	}

	id, err := strconv.ParseInt(r.PostFormValue("id"), 10, 64)

	if entryPointOf(r.Context()) == features.EntryTailnet {
		dev, ok := deviceIn(r.Context())

		switch {
		case !ok:
			s.answer(w, http.StatusForbidden, remote.RefusedPaired)

			return
		case s.transportOf(r.Context()).Name != remote.TransportServe:
			s.answer(w, http.StatusForbidden, remote.RefusedTransport)

			return
		case err == nil && id != dev.ID:
			s.answer(w, http.StatusForbidden, remote.RefusedAction)

			return
		}

		id, err = dev.ID, nil
	}

	if err != nil {
		s.answer(w, http.StatusBadRequest, "no device id")

		return
	}

	s.answerPush(w, s.tail.devices.SendTest(r.Context(), id, s.tail.via(remote.TransportServe).Transport), "Test notification sent")
}

// answerPush answers done, or a refusal of package remote with its own text; any other error is patrol's fault.
func (s *Server) answerPush(w http.ResponseWriter, err error, done string) {
	switch {
	case err == nil:
		s.answer(w, http.StatusOK, done)
	case errors.Is(err, remote.ErrPushEndpoint), errors.Is(err, remote.ErrPushKeys):
		s.answer(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, remote.ErrNoDevice), errors.Is(err, remote.ErrNoPush):
		s.answer(w, http.StatusNotFound, err.Error())
	case errors.Is(err, remote.ErrPushOff), errors.Is(err, remote.ErrPushGone):
		s.answer(w, http.StatusConflict, err.Error())
	case errors.Is(err, remote.ErrPushSend):
		s.answer(w, http.StatusBadGateway, err.Error())
	default:
		fmt.Fprintln(s.log, "web: push:", err)
		s.answer(w, http.StatusInternalServerError, "patrol could not handle the notification; its log says why")
	}
}
