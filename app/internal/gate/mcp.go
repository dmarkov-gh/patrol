package gate

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
)

const (
	jiraMCP      = "__jira_"
	fieldProject = "project"
)

var mcpID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// MCPCommand is the text a call row keeps of an MCP call: the tool name and its listed id fields, never other input.
func MCPCommand(tool string, input json.RawMessage) string {
	var in map[string]any
	if json.Unmarshal(input, &in) != nil {
		return tool
	}

	if tool == "mcp__browser__tabs" {
		if u := hostPath(in["url"]); u != "" {
			return tool + " url=" + u
		}

		return tool
	}

	_, verb, ok := strings.Cut(tool, jiraMCP)
	if !ok {
		return tool
	}

	switch verb {
	case "get_issue", "get_create_fields", "create_issue", "update_issue", "add_comment", "transition_to_status",
		"transition_issue", "append_description", "assign_issue", "get_children":
	default:
		return tool
	}

	out := []string{tool}

	for _, field := range []string{"issueKey", "key", fieldProject, "projectKey", "parent.key", "fields.parent.key"} {
		var v any = in

		for name := range strings.SplitSeq(field, ".") {
			m, _ := v.(map[string]any)
			v = m[name]
		}

		if s, isText := v.(string); isText && mcpID.MatchString(s) {
			out = append(out, field+"="+s)
		}
	}

	return strings.Join(out, " ")
}

// hostPath is the host and path of a URL; empty when v is no URL with a host.
func hostPath(v any) string {
	s, _ := v.(string)

	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return ""
	}

	return u.Host + u.EscapedPath()
}
