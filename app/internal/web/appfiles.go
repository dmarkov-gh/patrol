package web

import (
	"bytes"
	"embed"
	"net/http"
	"strings"
	"time"
)

const appPrefix = "/patrol/assets/app/"

// Served without a cookie: no file here may name a host, a user or the site.
//
//go:embed appfiles
var appFiles embed.FS

func (s *Server) appFile(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, appPrefix)

	b, err := appFiles.ReadFile("appfiles/" + name)
	if err != nil {
		http.NotFound(w, r)

		return
	}

	// The names carry no content hash.
	w.Header().Set("Cache-Control", "no-cache")

	// A worker's scope stops at its own folder unless the response widens it.
	if name == "sw.js" {
		w.Header().Set("Service-Worker-Allowed", "/patrol")
	}

	if strings.HasSuffix(name, ".webmanifest") {
		w.Header().Set("Content-Type", "application/manifest+json")
	}

	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(b))
}
