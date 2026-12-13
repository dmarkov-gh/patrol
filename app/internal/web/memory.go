package web

import (
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"patrol/internal/agents"
	"patrol/internal/sandboxset"
)

// memoryName is a tracked file of an agent's folder: a top-level or `plans/` markdown file, no dot-leading name.
var memoryName = regexp.MustCompile(`^(plans/)?[A-Za-z0-9][A-Za-z0-9._-]*\.md$`)

// AgentMemory is the source of the agent memory routes; paths are relative to the agent's folder.
type AgentMemory interface {
	MemoryList(agent string) []string
	MemoryText(agent, path string) ([]byte, error)
}

// OnMemory sets the source of the memory routes in place of the disk under OnTeam's root.
func (s *Server) OnMemory(m AgentMemory) { s.memory = m }

func (s *Server) memorySource() AgentMemory {
	if s.memory != nil {
		return s.memory
	}

	if s.root != "" {
		return diskMemory(s.root)
	}

	return nil
}

// memoryOf is the source and the registry agent named in the path.
func (s *Server) memoryOf(r *http.Request) (AgentMemory, string, bool) {
	src, name := s.memorySource(), r.PathValue("name")

	return src, name, src != nil && agents.Of(name).Name != ""
}

// diskMemory reads the agent folders under a repo root.
type diskMemory string

// memoryFiles are the regular files of dir in root that memoryName admits, named under prefix.
func memoryFiles(root *os.Root, dir, prefix string) []string {
	entries, err := fs.ReadDir(root.FS(), dir)
	if err != nil {
		return nil
	}

	var out []string

	for _, e := range entries {
		if e.Type().IsRegular() && memoryName.MatchString(prefix+e.Name()) {
			out = append(out, prefix+e.Name())
		}
	}

	return out
}

// plainPath is true when every component of p in root is a real directory and p itself a regular file, no symlink.
func plainPath(root *os.Root, p string) bool {
	parts := strings.Split(p, "/")
	for i := range parts {
		fi, err := root.Lstat(strings.Join(parts[:i+1], "/"))
		if err != nil || (i < len(parts)-1) != fi.IsDir() || (i == len(parts)-1 && !fi.Mode().IsRegular()) {
			return false
		}
	}

	return true
}

// MemoryList is the sorted names of an agent's tracked files; none when it has no folder.
func (m diskMemory) MemoryList(agent string) []string {
	root, err := m.open(agent)
	if err != nil {
		return nil
	}
	defer root.Close()

	files := memoryFiles(root, ".", "")

	if fi, err := root.Lstat("plans"); err == nil && fi.IsDir() {
		files = append(files, memoryFiles(root, "plans", "plans/")...)
	}

	slices.Sort(files)

	return files
}

// MemoryText is one file of an agent's folder; a symlink on the way fails.
func (m diskMemory) MemoryText(agent, path string) ([]byte, error) {
	root, err := m.open(agent)
	if err != nil {
		return nil, err
	}
	defer root.Close()

	if !plainPath(root, path) {
		return nil, fmt.Errorf("agent memory %s: %w", path, fs.ErrNotExist)
	}

	text, err := root.ReadFile(filepath.FromSlash(path))
	if err != nil {
		return nil, fmt.Errorf("agent memory: %w", err)
	}

	return text, nil
}

func (m diskMemory) open(agent string) (*os.Root, error) {
	root, err := os.OpenRoot(filepath.Join(string(m), filepath.FromSlash(sandboxset.AgentDir(agent))))
	if err != nil {
		return nil, fmt.Errorf("agent memory: %w", err)
	}

	return root, nil
}

// memoryList answers the sorted names of an agent's tracked files; [] when it has none.
func (s *Server) memoryList(w http.ResponseWriter, r *http.Request) {
	src, name, ok := s.memoryOf(r)
	if !ok {
		http.NotFound(w, r)

		return
	}

	files := append([]string{}, src.MemoryList(name)...)

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, files)
}

// memoryText serves one tracked file of an agent's folder.
func (s *Server) memoryText(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")

	src, name, ok := s.memoryOf(r)
	if !ok || !memoryName.MatchString(p) {
		http.NotFound(w, r)

		return
	}

	text, err := src.MemoryText(name, p)
	if err != nil {
		http.NotFound(w, r)

		return
	}

	writeStored(w, mimeText, text)
}
