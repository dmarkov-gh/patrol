package rollouts

import (
	"strings"
	"testing"
)

func TestRender(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("x", 300)

	for _, c := range []struct {
		name, line, want string
		done             bool
	}{
		{"text", `{"type":"assistant","message":{"content":[{"type":"text","text":" hi \n"}]}}`, "hi", false},
		{"tool", `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"kubectl  get\npods"}}]}}`, "> Bash kubectl get pods", false},
		{"truncated", `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read","input":{"file_path":"` + long + `"}}]}}`, "> Read " + strings.Repeat("x", maxLine) + "…", false},
		{"result", `{"type":"result","is_error":false,"result":"ok","total_cost_usd":0.5}`, "result ($0.50): ok", true},
		{"error", `{"type":"result","is_error":true,"result":"boom","total_cost_usd":0}`, "error ($0.00): boom", true},
		{"skipped", `{"type":"system","subtype":"init"}`, "", false},
		{"escapes", `{"type":"assistant","message":{"content":[{"type":"text","text":"a\u001b]52;c;eA==\u0007b\u009bc"}]}}`, "a]52;c;eA==bc", false},
		{"raw", "claude: not found", "claude: not found", false},
	} {
		got, done := Render(c.line)
		if got != c.want || done != c.done {
			t.Errorf("%s: got %q %v, want %q %v", c.name, got, done, c.want, c.done)
		}
	}
}
