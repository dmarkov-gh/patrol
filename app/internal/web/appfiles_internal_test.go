package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"patrol/internal/repotest"
)

func TestAppFilesOpenWithoutCookie(t *testing.T) {
	t.Parallel()

	s := tailnetSeeded(t)
	get := func(method, path string) *httptest.ResponseRecorder {
		return onTailnet(s, phone(t, method, path, nil))
	}

	index, err := os.ReadFile(repotest.Path("ui", "index.html"))
	if err != nil {
		t.Fatal(err)
	}

	links := regexp.MustCompile(`href="(`+appPrefix+`[^"]+)"`).FindAllStringSubmatch(string(index), -1)

	paths := make([]string, 0, 2*len(links))
	for _, m := range links {
		paths = append(paths, m[1])
	}

	var manifest struct {
		Icons []struct {
			Src string `json:"src"`
		} `json:"icons"`
	}

	if err := json.Unmarshal(get(http.MethodGet, appPrefix+"manifest.webmanifest").Body.Bytes(), &manifest); err != nil {
		t.Fatal(err)
	}

	for _, i := range manifest.Icons {
		paths = append(paths, appPrefix+i.Src)
	}

	// The manifest and touch links, and the manifest's two icons.
	if len(paths) != 4 {
		t.Fatalf("app files %v", paths)
	}

	worker := get(http.MethodGet, appPrefix+"sw.js").Header()
	if !strings.HasPrefix(worker.Get("Content-Type"), "text/javascript") || worker.Get("Service-Worker-Allowed") != "/patrol" {
		t.Errorf("sw.js headers %v", worker)
	}

	for _, p := range append(paths, appPrefix+"sw.js") {
		w := get(http.MethodGet, p)
		if body := w.Body.String(); w.Code != http.StatusOK || strings.Contains(body, tailnetHost) || strings.Contains(body, phoneLogin) {
			t.Errorf("%s: %d, or it names the host or login", p, w.Code)
		}

		if strings.HasSuffix(p, ".webmanifest") && w.Header().Get("Content-Type") != "application/manifest+json" {
			t.Errorf("%s: type %q", p, w.Header().Get("Content-Type"))
		}
	}

	wildcard := regexp.MustCompile(`\{[^}]+\}`)

	for _, rt := range s.routes() {
		method, path, _ := strings.Cut(rt.pattern, " ")
		if tailnetOpen[rt.pattern] || rt.pattern == commandRoute {
			continue
		}

		if w := get(method, wildcard.ReplaceAllString(path, "1")); w.Code != http.StatusForbidden {
			t.Errorf("%s: %d without a cookie", rt.pattern, w.Code)
		}
	}
}
