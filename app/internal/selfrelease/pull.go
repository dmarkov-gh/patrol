package selfrelease

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"patrol/internal/proc"
	"patrol/internal/tracker"
)

// PullCheck is the GitHub check state as the issue flow reads it.
func PullCheck(state string) string {
	switch state {
	case CheckPassed:
		return tracker.PullCheckPassed
	case CheckFailed:
		return tracker.PullCheckFailed
	}

	return state
}

const (
	pullBase = "main"
	// titleMax and personMax cap what a pull request's title and its author's name, login and email show and commit.
	titleMax  = 200
	personMax = 100
)

// ErrPull refuses a pull request patrol cannot take: closed, on another base, with another head than asked, or with no
// push right on origin.
var ErrPull = errors.New("pull request not takable")

var shaText = regexp.MustCompile(`^[0-9a-f]{40,64}$`)

// PullHead is an open pull request as GitHub holds it now, its texts cleaned and its author's commit identity.
type PullHead struct {
	Number                  int
	Title, URL, Login, Head string
	AuthorName, AuthorEmail string
}

// ReadPull reads pull request n of root's GitHub repository; a closed one or one on another base is an ErrPull.
func ReadPull(ctx context.Context, run Runner, root string, n int) (*PullHead, error) {
	path := fmt.Sprintf("repos/%s/pulls/%d", repoHolder, n)

	out, err := run(ctx, root, "api", path)
	if err != nil {
		return nil, err
	}

	var got struct {
		Title string `json:"title"`
		State string `json:"state"`
		URL   string `json:"html_url"`
		User  struct {
			Login string `json:"login"`
			ID    int64  `json:"id"`
		} `json:"user"`
		Base struct {
			Ref string `json:"ref"`
		} `json:"base"`
		Head struct {
			SHA string `json:"sha"`
		} `json:"head"`
	}

	if err = json.Unmarshal(out, &got); err != nil {
		return nil, fmt.Errorf("pull request %d: %w", n, err)
	}

	switch {
	case got.State != "open":
		return nil, fmt.Errorf("%w: it is closed on GitHub", ErrPull)
	case got.Base.Ref != pullBase:
		return nil, fmt.Errorf("%w: it goes into %s, not %s", ErrPull, cleanText(got.Base.Ref, personMax), pullBase)
	case !shaText.MatchString(got.Head.SHA):
		return nil, fmt.Errorf("%w: it has no head commit", ErrPull)
	}

	p := &PullHead{Number: n, Title: cleanText(got.Title, titleMax), URL: cleanText(got.URL, titleMax),
		Login: cleanText(got.User.Login, personMax), Head: got.Head.SHA}

	if p.AuthorName, p.AuthorEmail, err = pullAuthor(ctx, run, root, path, got.User.Login); err != nil {
		return nil, err
	}

	if p.AuthorName == "" || p.AuthorEmail == "" {
		p.AuthorName = cmp.Or(p.Login, "ghost")
		p.AuthorEmail = fmt.Sprintf("%d+%s@users.noreply.github.com", got.User.ID, p.AuthorName)
	}

	return p, nil
}

// pullAuthor is the name and email of the first commit GitHub attributes to login, "" with none.
func pullAuthor(ctx context.Context, run Runner, root, path, login string) (name, email string, err error) {
	out, err := run(ctx, root, "api", path+"/commits?per_page=100")
	if err != nil {
		return "", "", err
	}

	var commits []struct {
		Author *struct {
			Login string `json:"login"`
		} `json:"author"`
		Commit struct {
			Author struct {
				Name  string `json:"name"`
				Email string `json:"email"`
			} `json:"author"`
		} `json:"commit"`
	}

	if err = json.Unmarshal(out, &commits); err != nil {
		return "", "", fmt.Errorf("%s commits: %w", path, err)
	}

	for k := range commits {
		c := &commits[k]
		if c.Author != nil && login != "" && c.Author.Login == login {
			return cleanText(c.Commit.Author.Name, personMax), cleanText(c.Commit.Author.Email, personMax), nil
		}
	}

	return "", "", nil
}

// cleanText is s on one line without control, invisible and angle bracket characters, cut at limit runes.
func cleanText(s string, limit int) string {
	s = strings.Map(func(c rune) rune {
		switch {
		case unicode.IsSpace(c):
			return ' '
		case c == '<', c == '>', c == unicode.ReplacementChar, !unicode.IsPrint(c):
			return -1
		}

		return c
	}, s)

	out := []rune(strings.Join(strings.Fields(s), " "))

	return strings.TrimSpace(string(out[:min(len(out), limit)]))
}

func pullRefs(n int) (head, base string) {
	return fmt.Sprintf("refs/patrol/pulls/%d", n), fmt.Sprintf("refs/patrol/pull-bases/%d", n)
}

// FetchPull fetches pull request n and main of root's origin under refs/patrol/, checking nothing out, and returns
// their merge base; a fetched commit other than head is an ErrPull.
func FetchPull(ctx context.Context, root string, n int, head string) (base string, err error) {
	headRef, baseRef := pullRefs(n)

	if _, err = proc.Git(ctx, root, "-c", "transfer.fsckObjects=true", "-c", "fetch.fsckObjects=true", "fetch", "--quiet",
		"--no-tags", "--no-recurse-submodules", "--no-write-fetch-head", "origin",
		fmt.Sprintf("+refs/pull/%d/head:%s", n, headRef), "+refs/heads/"+pullBase+":"+baseRef); err != nil {
		return "", err
	}

	got, err := proc.Git(ctx, root, "rev-parse", "--verify", headRef+"^{commit}")
	if err != nil {
		return "", err
	}

	if got != head {
		return "", fmt.Errorf("%w: it moved to another head while it was fetched", ErrPull)
	}

	return proc.Git(ctx, root, "merge-base", baseRef, head)
}

// DropPullRefs deletes what FetchPull keeps of pull request n.
func DropPullRefs(ctx context.Context, root string, n int) error {
	headRef, baseRef := pullRefs(n)

	_, herr := proc.Git(ctx, root, "update-ref", "-d", headRef)
	_, berr := proc.Git(ctx, root, "update-ref", "-d", baseRef)

	return errors.Join(herr, berr)
}
