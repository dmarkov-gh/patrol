package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"patrol/internal/journal"
	"patrol/internal/remote"
)

const phoneCommentPath = "/patrol/api/issue/7/comment"

// wantNoText fails when an event of the rig holds text.
func (rig *phoneRig) wantNoText(t *testing.T, text string) {
	t.Helper()

	for i := range rig.j.events {
		e := &rig.j.events[i]
		if strings.Contains(e.Text+string(e.Payload), text) {
			t.Errorf("event %s holds the text", e.Kind)
		}
	}
}

func TestPhonePosts(t *testing.T) {
	t.Parallel()

	rig := phoneSeeded(t)
	long := strings.Repeat("ж", phoneLong)

	for _, c := range []struct {
		path, said, action, target string
		form                       url.Values
		issue                      int64
	}{
		{issueNewPath, fmt.Sprintf("phone issue bug %q", long), actNewIssue, "issue:9", url.Values{"kind": {"bug"}, "text": {" " + long + "\n"}}, 9},
		{phoneCommentPath, fmt.Sprintf("phone comment 7 %q", long), actComment, "issue:7", url.Values{"text": {" " + long + "\n"}}, 0},
	} {
		rig.wantUnsigned(t, c.path, c.form)

		w := rig.post(t, phoneToken, c.path, c.form)

		var a IssueReply
		if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
			t.Fatal(err)
		}

		if w.Code != http.StatusOK || !a.OK || a.Issue != c.issue || len(rig.desk.said) != 1 || rig.desk.said[0] != c.said {
			t.Errorf("%s: %d %+v, desk %d calls", c.path, w.Code, a, len(rig.desk.said))
		}

		rig.desk.said = nil

		rig.wantNoText(t, "жж")
		rig.wantAct(t, c.action, c.target, answerOK)
	}

	const secret = "keep this out"

	for name, p := range map[string]phonePost{
		"a long issue":        {issueNewPath, url.Values{"kind": {"bug"}, "text": {long + "ж"}}},
		"an empty issue":      {issueNewPath, url.Values{"kind": {"bug"}, "text": {" \n"}}},
		"a bad kind":          {issueNewPath, url.Values{"kind": {"epic"}, "text": {secret}}},
		"no kind":             {issueNewPath, url.Values{"text": {secret}}},
		"a level":             {issueNewPath, url.Values{"kind": {"bug"}, "text": {secret}, "level": {"high"}}},
		"a shape":             {issueNewPath, url.Values{"kind": {"bug"}, "text": {secret}, "shape": {"{}"}}},
		"a priority":          {issueNewPath, url.Values{"kind": {"bug"}, "text": {secret}, "priority": {"1"}}},
		"two texts":           {issueNewPath, url.Values{"kind": {"bug"}, "text": {secret, "another"}}},
		"a long comment":      {phoneCommentPath, url.Values{"text": {long + "ж"}}},
		"an empty comment":    {phoneCommentPath, url.Values{"text": {""}}},
		"a comment's level":   {phoneCommentPath, url.Values{"text": {secret}, "level": {"high"}}},
		"no issue":            {"/patrol/api/issue/x/comment", url.Values{"text": {secret}}},
		"a settled issue":     {fmt.Sprintf("/patrol/api/issue/%d/comment", settledIssue), url.Values{"text": {secret}}},
		"a broken text's end": {phoneCommentPath, url.Values{"text": {secret + "\xff"}}},
	} {
		w := rig.post(t, phoneToken, p.path, p.form)
		if w.Code != http.StatusForbidden || len(rig.desk.said) > 0 || strings.Contains(w.Body.String(), secret) {
			t.Errorf("%s: %d %q, desk %q, want a refusal without the text", name, w.Code, w.Body.String(), rig.desk.said)
		}

		rig.wantNoText(t, secret)
		rig.wantRefused(t, remote.RefusedAction)
	}
}

func TestPhoneHourLimits(t *testing.T) {
	t.Parallel()

	for path, c := range map[string]struct {
		form url.Values
		most int
	}{
		issueNewPath:     {url.Values{"kind": {"bug"}, "text": {"one more"}}, phoneIssueMost},
		phoneCommentPath: {url.Values{"text": {"one more"}}, phoneCommentMost},
	} {
		rig := phoneSeeded(t)
		now := time.Now()

		rig.clock(func() time.Time { return now })

		post := func(token string, want int) {
			t.Helper()

			if w := rig.post(t, token, path, c.form); w.Code != want {
				t.Errorf("%s of %s: %d %q, want %d", path, token, w.Code, w.Body.String(), want)
			}
		}

		for k := range c.most {
			if k > 0 && k%phoneActs == 0 {
				now = now.Add(phoneWindow)
			}

			post(phoneToken, http.StatusOK)
		}

		now = now.Add(phoneWindow)
		rig.desk.said, rig.j.events = nil, []journal.Event{}

		post(phoneToken, http.StatusTooManyRequests)
		rig.wantRefused(t, remote.RefusedLimit)

		if len(rig.desk.said) > 0 {
			t.Errorf("%s over the hour's limit: desk %q", path, rig.desk.said)
		}

		post(otherToken, http.StatusOK)

		now = now.Add(phoneLongWindow)

		post(phoneToken, http.StatusOK)
	}
}
