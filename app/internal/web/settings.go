package web

import "net/http"

type (
	// ConfigView is the effective config the Patrol page shows: every section's values, defaults included.
	ConfigView struct {
		File     string          `json:"file"`
		Sections []ConfigSection `json:"sections"`
		Routes   []ProfileRoute  `json:"routes"`
		// Allowed are the dangerous capabilities the config grants, by feature.
		Allowed []ConfigGrant `json:"allowed,omitempty"`
	}

	// ConfigGrant is a dangerous capability a feature's config section grants and what it allows.
	ConfigGrant struct {
		Feature    string `json:"feature"`
		Capability string `json:"capability"`
		Does       string `json:"does"`
	}

	ConfigSection struct {
		Name string      `json:"name"`
		Rows []ConfigRow `json:"rows"`
	}

	// ConfigRow is one value; Set: the file sets it, Default: equal to the default, Builtin: the default it differs from.
	ConfigRow struct {
		Key     string `json:"key"`
		Value   string `json:"value"`
		Set     bool   `json:"set"`
		Default bool   `json:"default,omitempty"`
		Builtin string `json:"builtin,omitempty"`
		Doc     string `json:"doc,omitempty"`
	}

	// ProfileRoute is the profile one kind of session runs on, and its config dir, "" for claude's default.
	ProfileRoute struct {
		Sessions string `json:"sessions"`
		Profile  string `json:"profile"`
		Dir      string `json:"dir"`
	}
)

// OnConfig serves v as the page's config.
func (s *Server) OnConfig(v *ConfigView) { s.config = v }

func (s *Server) configJSON(w http.ResponseWriter, _ *http.Request) {
	if s.config == nil {
		http.Error(w, "no config", http.StatusServiceUnavailable)

		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, s.config)
}
