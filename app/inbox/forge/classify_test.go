package forge

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func pr(author string, more ...func(i *item)) item {
	res := item{Kind: kindPR, Number: 5, Author: author, CreatedAt: day1}
	for _, one := range more {
		one(&res)
	}
	return res
}

func saying(all ...said) func(i *item) { return func(i *item) { i.Said = append(i.Said, all...) } }

func TestClassify_EachItemHasAPlace(t *testing.T) {
	draft := func(i *item) { i.Draft = true }
	assigned := func(i *item) { i.Assigned = true }
	issue := func(i *item) { i.Kind = kindIssue }
	discussion := func(i *item) { i.Kind = kindDiscussion }
	mine, hers := said{Kind: saidComment, Author: "me", At: day2}, said{Kind: saidComment, Author: "alice", At: day3}
	approved := said{Kind: saidReview, Author: "me", At: day2, State: "APPROVED"}
	refused := said{Kind: saidReview, Author: "me", At: day2, State: "CHANGES_REQUESTED"}
	for _, tc := range []struct {
		name   string
		one    item
		want   bucket
		reason string
	}{
		{"own draft", pr("me", draft), "", ""},
		{"draft", pr("alice", draft), waitingPRs, "draft PR"},
		{"own", pr("me"), ownPRs, reasonOwn},
		{"review requested", pr("alice", func(i *item) { i.ReviewRequested = true }), reviewRequests, "review requested"},
		{"new", pr("alice", saying(hers)), unreviewedPRs, reasonNew},
		{"pushed after the review", pr("alice", saying(refused), func(i *item) { i.Commits = []commit{{At: day3}} }), reviewedCommits, "new commit after your latest interaction"},
		{"answered by its author", pr("alice", saying(refused, hers)), authorUpdates, "author update after your latest interaction"},
		{"approved", pr("alice", saying(approved)), approvedOpen, "approved but still open"},
		{"changes requested", pr("alice", saying(refused)), waitingPRs, "waiting for contributor after changes requested"},
		{"commented", pr("alice", saying(mine)), waitingPRs, "waiting for contributor after your latest interaction"},
		{"assigned issue", pr("alice", issue, assigned), assignedIssues, "assigned to you"},
		{"own issue", pr("me", issue), ownIssues, reasonOwn},
		{"new issue", pr("alice", issue), unreviewed, reasonNew},
		{"answered issue", pr("alice", issue, saying(mine)), "", ""},
		{"issue with news", pr("alice", issue, saying(mine, hers)), issueUpdates, reasonComment},
		{"new discussion", pr("alice", discussion), newDiscussions, reasonNew},
		{"own discussion", pr("me", discussion), "", ""},
		{"own discussion with an answer", pr("me", discussion, saying(hers)), discussionNews, reasonComment},
	} {
		places := classify([]item{tc.one}, "owner/app", "me")
		if tc.want == "" {
			assert.Empty(t, places, tc.name)
			continue
		}
		assert.Len(t, places, 1, tc.name)
		assert.Equal(t, tc.want, places[0].Bucket, tc.name)
		assert.Equal(t, tc.reason, places[0].Reason, tc.name)
	}
}

func TestClassify_AnItemThatAPRAnswersWaits(t *testing.T) {
	for body, want := range map[string]bool{
		"Fixes #7": true, "closes: owner/app#7": true, "Related to https://github.com/owner/app/issues/7": true, "requested in #7": true,
		"see #7": false, "does not fix #7": false, "doesn't fix #7": false, "fixes other/app#7": false, "fixes #70": false,
		"fixes https://github.com/owner/app/discussions/7": false,
	} {
		own := pr("me", func(i *item) { i.Body, i.Draft, i.CreatedAt = body, true, day2 })
		issue := item{Kind: kindIssue, Number: 7, Author: "alice", CreatedAt: day1}
		places := classify([]item{own, issue}, "owner/app", "me")
		assert.Equal(t, want, places[0].waits(), body)
		if want {
			assert.Equal(t, "your PR #5 addresses it", places[0].Reason, body)
			assert.False(t, places[0].candidate(), body)
		}
		issue.Said = []said{{Kind: saidComment, Author: "alice", At: day3}}
		assert.False(t, classify([]item{own, issue}, "owner/app", "me")[0].waits(), body)
	}
}

func TestIsBot(t *testing.T) {
	for name, want := range map[string]bool{"x[bot]": true, "app/renovate": true, "Copilot-Pull-Request-Reviewer": true, "Codecov": true, "alice": false, "robot": false} {
		assert.Equal(t, want, isBot(name), name)
	}
}
