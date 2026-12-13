package journal

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
)

// DetailPrefix starts a line of detail under a failure; Fingerprint ignores such lines.
const DetailPrefix = "  ~ "

var digits = regexp.MustCompile(`\d+`)

// Fingerprint is the output without its detail lines and with numbers masked, so durations, counts and line numbers
// make no new failure.
func Fingerprint(out string) string {
	if strings.Contains(out, DetailPrefix) {
		var kept []string

		for line := range strings.SplitSeq(out, "\n") {
			if !strings.HasPrefix(line, DetailPrefix) {
				kept = append(kept, line)
			}
		}

		out = strings.Join(kept, "\n")
	}

	sum := sha256.Sum256(digits.ReplaceAll(bytes.TrimSpace([]byte(out)), []byte("#")))

	return hex.EncodeToString(sum[:8])
}
