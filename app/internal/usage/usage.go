package usage

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type (
	// Usage is the context per patrol session that scripts/statusline saved.
	Usage struct {
		Ctx map[string]int `json:"ctx"`
		// Limits are the windows the newest statusline of each claude config dir saved, "" for the default dir.
		Limits map[string]Limits `json:"-"`
	}

	file struct {
		Name   string          `json:"name"`
		Ctx    *float64        `json:"ctx"`
		Dir    string          `json:"dir"`
		Limits json.RawMessage `json:"limits"`
	}
)

func escaper() *strings.Replacer {
	return strings.NewReplacer("/", "_", ":", "_")
}

// File is the base name scripts/statusline saves a session's context under.
func File(name string) string { return escaper().Replace(name) + ".json" }

// Scan reads the context and limits the statusline saved under dir, deleting a file unchanged for keep.
func Scan(dir string, now time.Time, keep time.Duration) Usage {
	out := Usage{Ctx: map[string]int{}, Limits: map[string]Limits{}}
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))

	for _, f := range files {
		info, err := os.Stat(f)
		if err != nil {
			continue
		}

		if now.Sub(info.ModTime()) > keep {
			_ = os.Remove(f)

			continue
		}

		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}

		var u file
		if json.Unmarshal(data, &u) != nil {
			continue
		}

		if u.Name != "" && u.Ctx != nil {
			out.Ctx[u.Name] = int(math.Floor(*u.Ctx))
		}

		seen := info.ModTime().Unix()
		if ws := FromStatusline(u.Limits); len(ws) > 0 && seen >= out.Limits[u.Dir].Seen {
			out.Limits[u.Dir] = Limits{Windows: ws, Seen: seen}
		}
	}

	return out
}
