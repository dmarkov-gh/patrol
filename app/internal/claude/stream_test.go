package claude_test

import (
	"os"
	"path/filepath"
	"testing"

	"patrol/internal/area"
	"patrol/internal/launch"
)

// transcript repeats message a with a growing usage and spaces the result line after its colons.
const transcript = `{"type":"assistant","message":{"id":"a","usage":{"input_tokens":10,"output_tokens":5,` +
	`"cache_creation_input_tokens":100,"cache_read_input_tokens":90000}}}
{"type":"assistant","message":{"id":"a","usage":{"input_tokens":10,"output_tokens":50,` +
	`"cache_creation_input_tokens":100,"cache_read_input_tokens":90000}}}
{"type":"assistant","message":{"id":"b","usage":{"input_tokens":1,"output_tokens":2,` +
	`"cache_creation_input_tokens":3,"cache_read_input_tokens":90100}}}
{"type": "result", "structured_output": {"result": "clean"}, "usage": {"input_tokens": 11, "output_tokens": 52, ` +
	`"cache_creation_input_tokens": 103, "cache_read_input_tokens": 180100}}
`

func TestTokensOneSum(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "log.jsonl")
	if err := os.WriteFile(path, []byte(transcript), 0o600); err != nil {
		t.Fatal(err)
	}

	const want = 11 + 52 + 103

	stats := launch.Read(path).Tokens

	_, budget, ok := area.Result(path)
	if !ok || stats != want || budget != want {
		t.Fatalf("stats %d, budget %d (answer %v), want %d", stats, budget, ok, want)
	}
}
