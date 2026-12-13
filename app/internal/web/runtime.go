package web

import (
	"context"
	"errors"
	"net/http"

	"patrol/internal/profile"
	"patrol/internal/vitals"
)

// OnRuntime sets the reader of /patrol/api/runtime; only that route calls it.
func (s *Server) OnRuntime(fn func(context.Context) vitals.Reading) { s.runtime = fn }

// OnRuntimeHistory sets the reader of the last day of readings, /patrol/api/runtime/history.
func (s *Server) OnRuntimeHistory(fn func() vitals.Day) { s.history = fn }

func (s *Server) runtimeHistoryJSON(w http.ResponseWriter, _ *http.Request) {
	if s.history == nil {
		http.Error(w, "no runtime history", http.StatusServiceUnavailable)

		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, s.history())
}

// Profiles is the source of the slow-board captures the /patrol/api/profiles routes serve.
type Profiles interface {
	Entries() ([]profile.Entry, error)
	Open(name string) (*profile.Opened, error)
}

// OnProfiles sets the source of the /patrol/api/profiles routes.
func (s *Server) OnProfiles(src Profiles) { s.profiles = src }

func (s *Server) runtimeJSON(w http.ResponseWriter, r *http.Request) {
	if s.runtime == nil {
		http.Error(w, "no runtime reader", http.StatusServiceUnavailable)

		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, s.runtime(r.Context()))
}

func (s *Server) profilesJSON(w http.ResponseWriter, _ *http.Request) {
	if s.profiles == nil {
		http.Error(w, "no profiles source", http.StatusServiceUnavailable)

		return
	}

	list, err := s.profiles.Entries()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, list)
}

func (s *Server) profileJSON(w http.ResponseWriter, r *http.Request) {
	if s.profiles == nil {
		http.Error(w, "no profiles source", http.StatusServiceUnavailable)

		return
	}

	o, err := s.profiles.Open(r.PathValue("name"))

	switch {
	case errors.Is(err, profile.ErrNoCapture):
		http.Error(w, err.Error(), http.StatusNotFound)

		return
	case err != nil:
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, o)
}
