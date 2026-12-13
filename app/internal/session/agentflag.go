package session

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"patrol/internal/sandboxset"
)

const agentsFlag = "--agents"

const (
	keySkills     = "skills"
	keyTools      = "tools"
	keyDisallowed = "disallowedTools"
)

var errFrontmatter = errors.New("frontmatter")

func writeTools() []string { return []string{"Edit", "Write"} }

// chatAgents are the agents an interactive launch carries inline.
func chatAgents() []string { return []string{"editor", agentReviewer, "sage"} }

// withAgents adds --agents (root runs and any step): every agent in a file when headless, as only `claude -p` takes a
// path, else chatAgents and an agent chat's own agent inline.
func (m *Sessions) withAgents(s *Session, args []string, headless bool) ([]string, error) {
	if m.paths == nil || s.Cwd != m.paths.Root && s.Kind != KindStep {
		return args, nil
	}

	var (
		value string
		err   error
	)

	own, _ := AgentChatOf(s.Name)

	if headless {
		value, err = m.agentsFile(s.Name, s.Cwd == m.paths.Root, own)
	} else {
		value, err = m.chatAgentsJSON(sandboxset.Writer(s.Name), own)
	}

	if err != nil || value == "" {
		return args, err
	}

	return append(args, agentsFlag, value), nil
}

func (m *Sessions) agentsDir() string { return filepath.Join(m.paths.Root, ".claude", "agents") }

// chatAgentsJSON is chatAgents inline, and own, the agent chat's agent, when set.
func (m *Sessions) chatAgentsJSON(writer, own string) (string, error) {
	only := chatAgents()
	if own != "" {
		only = append(only, own)
	}

	return agentsJSON(m.agentsDir(), "", m.Models(), writer, own, only...)
}

// agentsFile writes every agent for the run name, with their skills when preload, and returns the file, "" without any
// agent; own is the agent chat's agent, if any.
func (m *Sessions) agentsFile(name string, preload bool, own string) (string, error) {
	skills := ""
	if preload {
		skills = filepath.Join(m.paths.Root, ".claude", keySkills)
	}

	js, err := agentsJSON(m.agentsDir(), skills, m.Models(), sandboxset.Writer(name), own)
	if err != nil || js == "" {
		return "", err
	}

	return m.writeLaunch(name, ".agents.json", js)
}

// agentsJSON is the --agents value for the agents under dir (those in only when set) with their skills from skills unless
// ""; "" without agents. A file with bad frontmatter is logged and skipped, so one slip cannot block every launch.
func agentsJSON(dir, skills string, models *Models, writer, own string, only ...string) (string, error) {
	files, _ := filepath.Glob(filepath.Join(dir, "*.md"))
	out := map[string]map[string]any{}

	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".md")
		if len(only) > 0 && !slices.Contains(only, name) {
			continue
		}

		def, err := agentDef(f)
		if err != nil {
			slog.Warn("agent skipped", "err", err)

			continue
		}

		if name == own {
			out[name] = chatOwnDef(def, filepath.Join(filepath.Dir(dir), keySkills))

			continue
		}

		preloadSkills(def, skills)

		if a := models.AgentProfile(name).Model; a.Model != "" {
			def["model"] = a.Model
			if a.Effort != "" {
				def["effort"] = a.Effort
			}
		}

		if name == writer {
			allowWrites(def)
		}

		out[name] = def
	}

	if len(out) == 0 {
		return "", nil
	}

	b, err := json.Marshal(out)
	if err != nil {
		return "", fmt.Errorf("agents json: %w", err)
	}

	return string(b), nil
}

// chatOwnDef is def for its own agent chat: skills preloaded from skills, no tools or model, which the chat's
// --disallowedTools, settings and --model bound.
func chatOwnDef(def map[string]any, skills string) map[string]any {
	preloadSkills(def, skills)

	for _, k := range []string{keyTools, keyDisallowed, "model", "effort"} {
		delete(def, k)
	}

	return def
}

// allowWrites adds Edit and Write to def's tools when it lists any and takes them off its disallowed tools.
func allowWrites(def map[string]any) {
	write := writeTools()

	if tools, ok := def[keyTools].([]string); ok {
		for _, w := range write {
			if !slices.Contains(tools, w) {
				tools = append(tools, w)
			}
		}

		def[keyTools] = tools
	}

	if off, ok := def[keyDisallowed].([]string); ok {
		def[keyDisallowed] = slices.DeleteFunc(off, func(t string) bool { return slices.Contains(write, t) })
	}
}

// preloadSkills takes the skills key off def and appends the listed bodies under dir to its prompt: Claude Code preloads
// `skills:` into subagents only, and steps run with slash commands off.
func preloadSkills(def map[string]any, dir string) {
	names := listValue(def[keySkills])
	delete(def, keySkills)

	if dir == "" {
		return
	}

	var prompt strings.Builder

	own, _ := def["prompt"].(string)
	prompt.WriteString(own)

	for _, name := range names {
		_, body, err := frontmatter(filepath.Join(dir, name, "SKILL.md"))
		if err != nil {
			slog.Warn("skill skipped", "err", err)

			continue
		}

		prompt.WriteString("\n")
		prompt.Write(body)
	}

	def["prompt"] = prompt.String()
}

// listValue is a frontmatter list, written as a YAML list or comma-separated.
func listValue(v any) []string {
	var items []string

	switch v := v.(type) {
	case string:
		items = strings.Split(v, ",")
	case []any:
		for _, item := range v {
			s, _ := item.(string)
			items = append(items, s)
		}
	}

	var out []string

	for _, s := range items {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}

	return out
}

// frontmatter reads file into its frontmatter keys and the body after them.
func frontmatter(file string) (keys map[string]any, body []byte, err error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", errFrontmatter, err)
	}

	rest, ok := bytes.CutPrefix(b, []byte("---\n"))
	if !ok {
		return nil, nil, fmt.Errorf("%w: %s: no opening ---", errFrontmatter, file)
	}

	head, body, ok := bytes.Cut(rest, []byte("\n---\n"))
	if !ok {
		return nil, nil, fmt.Errorf("%w: %s: no closing ---", errFrontmatter, file)
	}

	keys = map[string]any{}
	if err := yaml.Unmarshal(head, &keys); err != nil {
		return nil, nil, fmt.Errorf("%w: %s: %w", errFrontmatter, file, err)
	}

	return keys, body, nil
}

func agentDef(file string) (map[string]any, error) {
	def, body, err := frontmatter(file)
	if err != nil {
		return nil, fmt.Errorf("agent: %w", err)
	}

	delete(def, "name")

	for _, k := range []string{keyTools, keyDisallowed} {
		if v, ok := def[k].(string); ok {
			def[k] = listValue(v)
		}
	}

	def["prompt"] = string(body)

	return def, nil
}
