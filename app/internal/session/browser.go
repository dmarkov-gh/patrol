package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"patrol/internal/roles"
)

const (
	strictFlag   = "--strict-mcp-config"
	browserMCPNs = "mcp__browser__"
	serversKey   = "mcpServers"
)

var (
	notSessionRune = regexp.MustCompile(`[^A-Za-z0-9-]+`)

	errMCP = errors.New("mcp servers")
)

// BrowserSession is the REPL session name of a patrol session.
func BrowserSession(name string) string {
	return notSessionRune.ReplaceAllString(name, "-")
}

// browserServer is the .mcp.json entry of the browser REPL (root's `patrol cmux mcp`), in workspace ws when set; run
// from dir when set, else $TMPDIR: the REPL's fs writes only under its working directory, never the repo root.
func browserServer(root, name, ws, dir string) map[string]any {
	cwd := `"$TMPDIR"`
	if dir != "" {
		cwd = quote(dir)
	}

	bin := quote(filepath.Join(root, "bin", "patrol"))

	script := `cd ` + cwd + ` && exec ` + bin + ` cmux mcp --session ` + BrowserSession(name)
	if ws != "" {
		script += " --workspace " + ws
	}

	return map[string]any{"command": "zsh", "args": []string{"-c", script}}
}

// roleSettings is the --settings JSON with a Skill(NAME) deny and a skillOverrides "off" entry added for each skill the
// role's row denies; a row with none returns settings unchanged.
func roleSettings(tb *roles.Table, settings, role string, kind roles.Kind) (string, error) {
	denied := tb.For(role, kind).DenySkills
	if len(denied) == 0 {
		return settings, nil
	}

	var doc map[string]any
	if err := json.Unmarshal([]byte(settings), &doc); err != nil {
		return "", fmt.Errorf("decode settings: %w", err)
	}

	permissions, _ := doc["permissions"].(map[string]any)
	if permissions == nil {
		permissions = map[string]any{}
	}

	deny, _ := permissions["deny"].([]any)

	for _, name := range denied {
		rule := "Skill(" + name + ")"
		if !slices.Contains(deny, any(rule)) {
			deny = append(deny, rule)
		}
	}

	permissions["deny"] = deny
	doc["permissions"] = permissions

	overrides, _ := doc["skillOverrides"].(map[string]any)
	if overrides == nil {
		overrides = map[string]any{}
	}

	for _, name := range denied {
		overrides[name] = "off"
	}

	doc["skillOverrides"] = overrides

	b, err := json.Marshal(doc)
	if err != nil {
		return "", fmt.Errorf("encode settings: %w", err)
	}

	return string(b), nil
}

func projectServers(root string) (map[string]json.RawMessage, error) {
	file := filepath.Join(root, ".mcp.json")

	b, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errMCP, err)
	}

	var doc map[string]map[string]json.RawMessage
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("%w: %s: %w", errMCP, file, err)
	}

	return doc[serversKey], nil
}

// AgentBrowser reports whether the tools of the agent called agent under root hold the browser server's.
func AgentBrowser(root, agent string) bool {
	def, err := agentDef(filepath.Join(root, ".claude", "agents", agent+".md"))
	if err != nil {
		return false
	}

	switch tools := def["tools"].(type) {
	case []string:
		for _, t := range tools {
			if strings.HasPrefix(t, browserMCPNs) {
				return true
			}
		}
	case []any:
		for _, t := range tools {
			if s, ok := t.(string); ok && strings.HasPrefix(s, browserMCPNs) {
				return true
			}
		}
	}

	return false
}
