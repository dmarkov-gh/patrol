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

// A phone's new issue and comment go through the page's own handlers, marked as the phone's, with the page's checks.
func TestPhonePosts(t *testing.T) {
	t.Parallel()

	rig := phoneSeeded(t)
	long := strings.Repeat("ж", maxSay/2)

	for _, c := range []struct {
		path, said, action, target string
		form                       url.Values
		issue                      int64
	}{
		{issueNewPath, fmt.Sprintf("phone issue bug %q 0 0", long), actNewIssue, "issue:9", url.Values{"kind": {"bug"}, "text": {" " + long + "\n"}}, 9},
		{phoneCommentPath, fmt.Sprintf("phone comment 7 %q 0 0", long), actComment, "issue:7", url.Values{"text": {" " + long + "\n"}}, 0},
	} {
		rig.wantUnsigned(t, c.path, c.form)

		w := rig.post(t, phoneToken, c.path, c.form)

		if w.Code != http.StatusOK || len(rig.desk.said) != 1 || rig.desk.said[0] != c.said {
			t.Errorf("%s: %d %q, desk %d calls", c.path, w.Code, w.Body.String(), len(rig.desk.said))
		}

		if c.issue != 0 {
			var a IssueReply
			if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil || !a.OK || a.Issue != c.issue {
				t.Errorf("%s: answer %+v, %v", c.path, a, err)
			}
		}

		rig.desk.said = nil

		rig.wantNoText(t, "жж")
		rig.wantAct(t, c.action, c.target, answerOK)
	}

	const secret = "keep this out"

	for name, c := range map[string]struct {
		post phonePost
		code int
	}{
		"a long issue":        {phonePost{issueNewPath, url.Values{"kind": {"bug"}, "text": {long + "ж"}}}, http.StatusBadRequest},
		"an empty issue":      {phonePost{issueNewPath, url.Values{"kind": {"bug"}, "text": {" \n"}}}, http.StatusBadRequest},
		"a bad kind":          {phonePost{issueNewPath, url.Values{"kind": {"epic"}, "text": {secret}}}, http.StatusBadRequest},
		"a long comment":      {phonePost{phoneCommentPath, url.Values{"text": {long + "ж"}}}, http.StatusBadRequest},
		"no issue":            {phonePost{"/patrol/api/issue/x/comment", url.Values{"text": {secret}}}, http.StatusBadRequest},
		"a settled issue":     {phonePost{fmt.Sprintf("/patrol/api/issue/%d/comment", settledIssue), url.Values{"text": {secret}}}, http.StatusConflict},
		"a broken text's end": {phonePost{phoneCommentPath, url.Values{"text": {secret + "\xff"}}}, http.StatusBadRequest},
	} {
		w := rig.post(t, phoneToken, c.post.path, c.post.form)
		if w.Code != c.code || len(rig.desk.said) > 0 || strings.Contains(w.Body.String(), secret) {
			t.Errorf("%s: %d %q, desk %q, want %d without the text", name, w.Code, w.Body.String(), rig.desk.said, c.code)
		}

		rig.wantNoText(t, secret)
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
