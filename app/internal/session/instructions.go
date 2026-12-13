package session

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

const (
	appendPromptFlag         = "--append-system-prompt-file"
	appendSubagentPromptFlag = "--append-subagent-system-prompt-file"
	settingsFlag             = "--settings"
	excludesKey              = "claudeMdExcludes"

	claudeMd           = "CLAUDE.md"
	claudeDir          = ".claude"
	instructionsHeader = "The user's and the project's instructions follow. They override default behaviour; follow them exactly.\n"
)

var (
	codeText    = regexp.MustCompile("(?s)(\\A|\n)[ \t]*```.*?\n[ \t]*```|`[^`\n]*`")
	importToken = regexp.MustCompile(`(?m)(^|\s)@[\w.~/]`)
)

type instructions struct {
	text     strings.Builder
	excluded []string
	seenPath map[string]bool
	seenBody map[string]bool
}

// add appends file under label, or only excludes one whose path or body is taken; a file it cannot take whole stays.
func (in *instructions) add(file, label string, rule bool) {
	if slices.Contains(in.excluded, file) {
		return
	}

	b, err := os.ReadFile(file)
	if err != nil {
		return
	}

	if rule {
		var ok bool
		if b, ok = unconditional(b); !ok {
			return
		}
	}

	if importToken.Match(codeText.ReplaceAll(b, nil)) {
		return
	}

	resolved, err := filepath.EvalSymlinks(file)
	if err != nil {
		resolved = file
	}

	body := string(bytes.TrimSpace(b))

	if in.seenPath[resolved] || in.seenBody[body] {
		in.excluded = append(in.excluded, file)

		return
	}

	if in.seenPath == nil {
		in.seenPath, in.seenBody = map[string]bool{}, map[string]bool{}
	}

	in.seenPath[resolved], in.seenBody[body] = true, true

	fmt.Fprintf(&in.text, "\n## %s\n\n%s\n", label, body)
	in.excluded = append(in.excluded, file)
}

// unconditional is a rule's body; false for one with `paths` or frontmatter that does not parse.
func unconditional(b []byte) ([]byte, bool) {
	b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))

	rest, ok := bytes.CutPrefix(b, []byte("---\n"))
	if !ok {
		return b, true
	}

	head, body, ok := bytes.Cut(rest, []byte("\n---\n"))
	if !ok {
		return nil, false
	}

	meta := map[string]any{}
	if err := yaml.Unmarshal(head, &meta); err != nil {
		return nil, false
	}

	_, scoped := meta["paths"]

	return body, !scoped
}

func ruleFiles(dir string) []string {
	var out []string

	// An unreadable entry is not listed, so Claude Code still loads it.
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".md") {
			out = append(out, path)
		}

		return nil
	})

	return out
}

// stepInstructions is the text of the unconditional memory files Claude Code loads for cwd, and the files it holds;
// foreign leaves out cwd's own, an MR author's text.
func stepInstructions(configDir, cwd string, foreign bool) (text string, excluded []string, err error) {
	cwd, err = filepath.Abs(cwd)
	if err != nil {
		return "", nil, fmt.Errorf("instructions of %s: %w", cwd, err)
	}

	in := &instructions{}
	user := filepath.Join(configDir, claudeMd)
	in.add(user, "user "+claudeMd, false)

	dirs := []string{cwd}
	for d := cwd; filepath.Dir(d) != d; d = filepath.Dir(d) {
		dirs = append(dirs, filepath.Dir(d))
	}

	for _, dir := range slices.Backward(dirs) {
		if foreign && dir == cwd {
			continue
		}

		add := func(file string, rule bool) {
			label := file
			if dir == cwd {
				label = strings.TrimPrefix(file, cwd+string(filepath.Separator))
			}

			in.add(file, label, rule)
		}

		add(filepath.Join(dir, claudeMd), false)

		// Only the config dir is user memory; any other .claude, the home's included, is a project's.
		if own := filepath.Join(dir, claudeDir); own != configDir {
			add(filepath.Join(own, claudeMd), false)

			for _, f := range ruleFiles(filepath.Join(own, "rules")) {
				add(f, true)
			}
		}

		add(filepath.Join(dir, "CLAUDE.local.md"), false)
	}

	if len(in.excluded) == 0 {
		return "", nil, nil
	}

	return instructionsHeader + in.text.String(), in.excluded, nil
}

// agentRun is an area run or an expert ask, a step without an item.
func agentRun(s *Session) bool {
	parts := strings.Split(s.Name, ":")

	return s.Kind == KindStep && s.Item == "" && len(parts) == 3 && (parts[0] == areaPrefix || parts[0] == askPrefix)
}

// withInstructions moves an item step's, area run's and ask's shared instructions into the system prompt, where another
// launch reads them from the cache.
func (m *Sessions) withInstructions(s *Session, args []string) ([]string, error) {
	if m.paths == nil || s.Kind != KindStep || s.Item == "" && !agentRun(s) {
		return args, nil
	}

	dir := m.configDir(s)
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("instructions of %s: %w", s.Name, err)
		}

		dir = filepath.Join(home, claudeDir)
	}

	text, excluded, err := stepInstructions(dir, s.Cwd, s.Item == itemReview)
	if err != nil || text == "" {
		return args, err
	}

	args, err = m.withExcludes(s.Name, args, excluded)
	if err != nil {
		return nil, err
	}

	file, err := m.writeLaunch(s.Name, ".instructions.md", text)
	if err != nil {
		return nil, err
	}

	return append(args, appendPromptFlag, file, appendSubagentPromptFlag, file), nil
}

// withExcludes is a copy of args whose --settings also excludes files; a settings file is shared, so name gets its own.
func (m *Sessions) withExcludes(name string, args, files []string) ([]string, error) {
	args = slices.Clone(args)

	i := slices.Index(args, settingsFlag) + 1
	if i == 0 || i == len(args) {
		args = append(args, settingsFlag, "{}")
		i = len(args) - 1
	}

	inline := strings.HasPrefix(args[i], "{")
	doc := []byte(args[i])

	if !inline {
		b, err := os.ReadFile(args[i])
		if err != nil {
			return nil, fmt.Errorf("settings of %s: %w", name, err)
		}

		doc = b
	}

	out, err := excludeIn(doc, files)
	if err != nil {
		return nil, fmt.Errorf("settings of %s: %w", name, err)
	}

	if inline {
		args[i] = string(out)

		return args, nil
	}

	args[i], err = m.writeLaunch(name, ".settings.json", string(out))

	return args, err
}

// excludeIn is the settings document doc with files added to its claudeMdExcludes.
func excludeIn(doc []byte, files []string) ([]byte, error) {
	set := map[string]json.RawMessage{}
	if err := json.Unmarshal(doc, &set); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}

	var list []string

	if old, ok := set[excludesKey]; ok {
		if err := json.Unmarshal(old, &list); err != nil {
			return nil, fmt.Errorf("decode %s: %w", excludesKey, err)
		}
	}

	b, err := json.Marshal(append(list, files...))
	if err != nil {
		return nil, fmt.Errorf("encode %s: %w", excludesKey, err)
	}

	set[excludesKey] = b

	out, err := json.Marshal(set)
	if err != nil {
		return nil, fmt.Errorf("encode: %w", err)
	}

	return out, nil
}
