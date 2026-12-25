package web

import (
	"net/http"
)

const actNewIssue = "new-issue"

// phoneWrites says the phone may write once more within l; it has answered the request when not.
func (s *Server) phoneWrites(w http.ResponseWriter, r *http.Request, l *phoneLimit) bool {
	dev, ok := deviceIn(r.Context())
	if !ok {
		s.refusePhone(w, r, http.StatusForbidden, errPhoneMac.Error())

		return false
	}

	if s.desk == nil {
		s.answer(w, http.StatusServiceUnavailable, errNoDesk.Error())

		return false
	}

	return s.withinLimit(w, r, l, dev)
}
