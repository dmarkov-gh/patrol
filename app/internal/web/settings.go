package web

import (
	"context"
	"net/http"
)

type (
	// ConfigView is the effective config the Patrol page shows: every section's values, defaults included.
	ConfigView struct {
		File string `json:"file"`
		// Hash is the sha256 of the file these values were read from, "" without one.
		Hash     string          `json:"hash,omitempty"`
		Sections []ConfigSection `json:"sections"`
		Routes   []ProfileRoute  `json:"routes"`
		// Allowed are the dangerous capabilities the config grants, by feature.
		Allowed []ConfigGrant `json:"allowed,omitempty"`
		// Switches are the settings kept outside the file and Links the pages with settings kept as records, by feature.
		Switches []SwitchRow `json:"switches,omitempty"`
		Links    []LinkRow   `json:"links,omitempty"`
	}

	// SwitchRow is a setting a page command changes; Store is where it is kept, Set: the user or patrol chose a value there,
	// Live: a change acts without a reload. The board's own key holds its value unless Value does.
	SwitchRow struct {
		Feature string        `json:"feature"`
		Key     string        `json:"key"`
		Doc     string        `json:"doc"`
		Default string        `json:"default"`
		Values  []SwitchValue `json:"values"`
		Store   string        `json:"store"`
		Set     bool          `json:"set"`
		Live    bool          `json:"live"`
		Value   string        `json:"value,omitempty"`
	}

	// SwitchValue is a value of a switch and the page command with its fields that sets it, "" for a default no command sets.
	SwitchValue struct {
		Value   string            `json:"value"`
		Command string            `json:"command,omitempty"`
		Args    map[string]string `json:"args,omitempty"`
	}

	// LinkRow leads to settings kept as records on the page To, a #/ route.
	LinkRow struct {
		Feature string `json:"feature"`
		Key     string `json:"key"`
		Doc     string `json:"doc"`
		To      string `json:"to"`
	}

	// ConfigGrant is a dangerous capability a feature's config section grants and what it allows.
	ConfigGrant struct {
		Feature    string `json:"feature"`
		Capability string `json:"capability"`
		Does       string `json:"does"`
	}

	ConfigSection struct {
		Name   string        `json:"name"`
		Rows   []ConfigRow   `json:"rows"`
		Pieces []ConfigPiece `json:"pieces,omitempty"`
	}

	// ConfigPiece is what the file sets at a key without a form and under it, as YAML with its secrets redacted.
	ConfigPiece struct {
		Key     string `json:"key"`
		Text    string `json:"text"`
		Doc     string `json:"doc,omitempty"`
		Line    int    `json:"line"`              // of the file, where the key stands
		Own     bool   `json:"own,omitempty"`     // Text is the file's own lines, else written anew without comments
		Pending bool   `json:"pending,omitempty"` // a key in it waits for a reload
	}

	// ConfigRow is one value; Set: the file sets it, Default: to the default, which Builtin is on every row, "" for an empty one.
	// Edit is the kind of value config-set takes for it, live or after a reload, "" for a key the page does not edit.
	ConfigRow struct {
		Key     string `json:"key"`
		Value   string `json:"value"`
		Builtin string `json:"builtin"`
		Doc     string `json:"doc,omitempty"`
		Edit    string `json:"edit,omitempty"`
		Zero    string `json:"zero,omitempty"` // what 0 means for the key
		Store   string `json:"store"`          // where the value is kept
		Set     bool   `json:"set"`
		Default bool   `json:"default,omitempty"`
		Live    bool   `json:"live,omitempty"`    // an edit acts without a reload
		Pending bool   `json:"pending,omitempty"` // the file's value waits for a reload
		Running string `json:"running,omitempty"` // the value in effect while the file's waits
	}

	// ProfileRoute is the profile one kind of session runs on, and its config dir, "" for claude's default.
	ProfileRoute struct {
		Sessions string `json:"sessions"`
		Profile  string `json:"profile"`
		Dir      string `json:"dir"`
	}
)

// OnConfig serves v as the page's config from now on; v is not changed after.
func (s *Server) OnConfig(v *ConfigView) { s.config.Store(v) }

// OnSettings has fn complete each answer of the config with what moves between reloads; it changes no slice of its argument.
// Set it before the server runs.
func (s *Server) OnSettings(fn func(context.Context, ConfigView) ConfigView) { s.settings = fn }

func (s *Server) configJSON(w http.ResponseWriter, r *http.Request) {
	v := s.config.Load()
	if v == nil {
		http.Error(w, "no config", http.StatusServiceUnavailable)

		return
	}

	if s.settings != nil {
		out := s.settings(r.Context(), *v)
		v = &out
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, v)
}
