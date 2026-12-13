package lang

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// Profile is the language of the patrol profile, read from its settings.json.
type Profile struct {
	mu     sync.Mutex
	dir    string
	set    bool
	read   bool
	result string
}

// SetSettingsDir names the config dir of the patrol profile whose settings.json holds Claude's `language`; "" is
// claude's default dir.
func (p *Profile) SetSettingsDir(dir string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.dir, p.set, p.read = dir, true, false
}

// UserLanguage is the `language` of the profile's settings.json, read once per dir; "" when the dir was never set or
// the file or key is missing or bad, which turns the script rule off.
func (p *Profile) UserLanguage() string {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.set {
		return ""
	}

	if !p.read {
		p.result, p.read = readLanguage(p.dir), true
	}

	return p.result
}

func readLanguage(dir string) string {
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}

		dir = filepath.Join(home, ".claude")
	}

	raw, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		return ""
	}

	var s struct {
		Language string `json:"language"`
	}

	if json.Unmarshal(raw, &s) != nil {
		return ""
	}

	return s.Language
}
