package usage

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// ReadAccount is the account the config dir is logged into: its `.claude.json` accountUuid (`~/.claude.json` for the
// default dir). A missing, empty or half-written file gives "dir:" and the resolved dir.
func ReadAccount(dir string) string {
	home, _ := os.UserHomeDir()

	file, resolved := filepath.Join(dir, ".claude.json"), dir
	if dir == "" {
		file, resolved = filepath.Join(home, ".claude.json"), filepath.Join(home, ".claude")
	}

	var doc struct {
		OAuthAccount struct {
			AccountUUID string `json:"accountUuid"` //nolint:tagliatelle // Claude Code file format
		} `json:"oauthAccount"` //nolint:tagliatelle // Claude Code file format
	}

	if raw, err := os.ReadFile(file); err == nil && json.Unmarshal(raw, &doc) == nil && doc.OAuthAccount.AccountUUID != "" {
		return doc.OAuthAccount.AccountUUID
	}

	return "dir:" + resolved
}
