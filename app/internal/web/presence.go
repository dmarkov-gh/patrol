package web

import (
	"net/http"
	"time"
)

const herePath = "/patrol/api/here"

// OnHere calls fn, which must not block, on each beat of a page the user is on; set before Run.
func (s *Server) OnHere(fn func()) { s.onHere = fn }

// here keeps when the user was last on the page in memory and hands the beat on.
func (s *Server) here(w http.ResponseWriter, _ *http.Request) {
	s.seenAt.Store(time.Now().UnixNano())

	if s.onHere != nil {
		s.onHere()
	}

	s.answer(w, http.StatusOK, "")
}

// UserSeen says a page told of the user within the last within.
func (s *Server) UserSeen(within time.Duration) bool {
	at := s.seenAt.Load()

	return at != 0 && time.Since(time.Unix(0, at)) < within
}
