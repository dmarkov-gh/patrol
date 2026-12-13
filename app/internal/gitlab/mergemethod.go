package gitlab

import (
	"context"
	"net/url"
	"strings"
)

// ProjectOfRemote is the project path of an origin URL on the client's host, false for another host or a local path. It reads
// scp-like `git@host:group/project.git`, `ssh://` with a port and `https://`.
func (c *Client) ProjectOfRemote(remote string) (project string, ok bool) {
	remote = strings.TrimSpace(remote)

	var h, p string

	if strings.Contains(remote, "://") {
		u, err := url.Parse(remote)
		if err != nil {
			return "", false
		}

		h, p = u.Hostname(), u.Path
	} else if at, rest, found := strings.Cut(remote, ":"); found && !strings.HasPrefix(remote, "/") {
		h, p = at[strings.LastIndex(at, "@")+1:], rest
	}

	p = strings.TrimSuffix(strings.Trim(p, "/"), ".git")
	if p == "" || !strings.EqualFold(h, c.Host()) {
		return "", false
	}

	return p, true
}

// MergeMethod is the project's merge method: merge, rebase_merge or ff.
func (c *Client) MergeMethod(ctx context.Context, project string) (string, error) {
	var out struct {
		MergeMethod string `json:"merge_method"`
	}

	err := c.get(ctx, "projects/"+url.PathEscape(project), &out)

	return out.MergeMethod, err
}
