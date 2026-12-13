package web

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"

	"patrol/internal/roster"
)

// promptPath is a file the Team page may show: CLAUDE.md, the worker brief, an agent or a skill.
var promptPath = regexp.MustCompile(`^(CLAUDE\.md|\.claude/(worker/brief|agents/[a-z0-9-]+|skills/[a-z0-9-]+/SKILL)\.md)$`)

// OnTeam puts the team on the board and serves its prompt files from the repo at root.
func (s *Server) OnTeam(root string, team []roster.Dept) { s.root, s.team = root, team }

func (s *Server) promptText(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	if s.root == "" || !promptPath.MatchString(p) {
		http.NotFound(w, r)

		return
	}

	root, err := os.OpenRoot(s.root)
	if err != nil {
		http.NotFound(w, r)

		return
	}
	defer root.Close()

	text, err := root.ReadFile(filepath.FromSlash(p))
	if err != nil {
		http.NotFound(w, r)

		return
	}

	writeStored(w, mimeText, text)
}
