package forge

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// bucket is why an item is on the list before anybody judged it.
type bucket string

const (
	reviewRequests  bucket = "review_requests"
	unreviewedPRs   bucket = "unreviewed_prs"
	reviewedCommits bucket = "post_review_commits"
	authorUpdates   bucket = "author_updates"
	approvedOpen    bucket = "approved_open"
	ownPRs          bucket = "own_prs"
	assignedIssues  bucket = "assigned_issues"
	ownIssues       bucket = "own_issues"
	unreviewed      bucket = "unreviewed_issues"
	issueUpdates    bucket = "issue_updates"
	newDiscussions  bucket = "unreviewed_discussions"
	discussionNews  bucket = "discussion_updates"
	waitingPRs      bucket = "waiting"
)

const (
	reasonOwn     = "opened by you, still open"
	reasonNew     = "no answer from you yet"
	reasonComment = "new comment after your latest interaction"
)

// place is where an item stands by what is known without reading it: who wrote when, reviews, assignees.
type place struct {
	item
	Bucket  bucket
	Reason  string
	Covered bool // an open PR of the user answers it, so nobody has to judge it
}

func (p place) waits() bool { return p.Covered || p.Bucket == waitingPRs }

// candidate is whether a judge has to say if it needs the user. An assigned issue nobody wrote on has nothing to weigh.
func (p place) candidate() bool {
	return !p.waits() && p.Bucket != reviewRequests && (p.Bucket != assignedIssues || len(p.Said) > 0)
}

// classify places the open items of a repo, and leaves out those that ask nothing of the user.
func classify(open []item, repo, viewer string) []place {
	var res []place
	for _, one := range open {
		p := place{item: one}
		switch one.Kind {
		case kindPR:
			p.Bucket, p.Reason = placePR(one, viewer)
		case kindIssue:
			p.Bucket, p.Reason = placeIssue(one, viewer)
		default:
			p.Bucket, p.Reason = placeDiscussion(one, viewer)
		}
		if p.Bucket != "" {
			res = append(res, p)
		}
	}
	cover(res, open, repo, viewer)
	return res
}

func placePR(pr item, viewer string) (where bucket, reason string) {
	own := pr.Author == viewer
	if own && pr.Draft {
		return "", ""
	}
	if pr.Draft {
		return waitingPRs, "draft PR"
	}
	if own {
		return ownPRs, reasonOwn
	}
	last := lastBy(pr, func(author string) bool { return author == viewer })
	if last == "" && pr.ReviewRequested {
		return reviewRequests, "review requested"
	}
	if last == "" {
		return unreviewedPRs, reasonNew
	}
	pushed := ""
	for _, one := range pr.Commits {
		pushed = max(pushed, one.At)
	}
	review := ""
	for _, one := range pr.Said {
		if one.Kind == saidReview && one.Author == viewer {
			review = one.State
		}
	}
	switch {
	case pushed > last:
		return reviewedCommits, "new commit after your latest interaction"
	case lastBy(pr, func(author string) bool { return author == pr.Author }) > last:
		return authorUpdates, "author update after your latest interaction"
	case review == "APPROVED":
		return approvedOpen, "approved but still open"
	case review == "CHANGES_REQUESTED":
		return waitingPRs, "waiting for contributor after changes requested"
	}
	return waitingPRs, "waiting for contributor after your latest interaction"
}

func placeIssue(issue item, viewer string) (where bucket, reason string) {
	if issue.Assigned {
		return assignedIssues, "assigned to you"
	}
	if issue.Author == viewer {
		return ownIssues, reasonOwn
	}
	last := lastBy(issue, func(author string) bool { return author == viewer })
	if last == "" {
		return unreviewed, reasonNew
	}
	if lastBy(issue, func(author string) bool { return author != viewer }) > last {
		return issueUpdates, reasonComment
	}
	return "", ""
}

func placeDiscussion(discussion item, viewer string) (where bucket, reason string) {
	last := lastBy(discussion, func(author string) bool { return author == viewer })
	if last == "" && discussion.Author == viewer {
		last = discussion.CreatedAt
	}
	if last == "" {
		return newDiscussions, reasonNew
	}
	if lastBy(discussion, func(author string) bool { return author != viewer }) > last {
		return discussionNews, reasonComment
	}
	return "", ""
}

// lastBy is when one of these people wrote last, "" for never.
func lastBy(one item, who func(author string) bool) string {
	for _, s := range slices.Backward(one.Said) {
		if who(s.Author) {
			return s.At
		}
	}
	return ""
}

// covering is where a PR says which issue or discussion it answers, as "fixes #12", "closes: owner/app#12" or "resolves
// https://example.com/owner/app/issues/12". The groups are the repo and the number of the short form, then the repo, the
// kind and the number of a link. A bare mention does not count: it can name one only to contrast with it.
var covering = regexp.MustCompile(`(?i)\b(?:close[sd]?|fix(?:e[sd])?|resolve[sd]?|relate[sd] to|requested in)(?:\s*:\s*|\s+)` +
	`(?:([\w.-]+/[\w.-]+)?#(\d+)|https?://[^/\s]+/([^\s#]+?)/(?:-/)?(issues|discussions)/(\d+))\b`)

// negated is a text that ends with "not " or "n't ", so what covering found after it says the opposite: "does not fix #12".
var negated = regexp.MustCompile(`(?i)(?:\bnot |n't )$`)

// covers are the keys of the open issues and discussions the body of a PR says it answers.
func covers(body, repo string, open map[string]item) []string {
	var res []string
	for _, at := range covering.FindAllStringSubmatchIndex(body, -1) {
		if negated.MatchString(body[:at[0]]) {
			continue
		}
		part := func(n int) string {
			if at[2*n] < 0 {
				return ""
			}
			return body[at[2*n]:at[2*n+1]]
		}
		if named := cmp.Or(part(1), part(3)); named != "" && !strings.EqualFold(named, repo) {
			continue
		}
		// a bare number does not say which of the two it names
		kinds := []string{kindIssue, kindDiscussion}
		if part(4) != "" {
			kinds = []string{strings.TrimSuffix(strings.ToLower(part(4)), "s")}
		}
		for _, kind := range kinds {
			key := kind + ":" + cmp.Or(part(2), part(5))
			if _, ok := open[key]; ok && !slices.Contains(res, key) {
				res = append(res, key)
			}
		}
	}
	return res
}

// cover has the items wait that an open PR of the user answers, a draft too. One that somebody else wrote on after the
// newest such PR stays: that can ask something the PR does not answer.
func cover(places []place, open []item, repo, viewer string) {
	all := byKey(open)
	newest := map[string]int{}
	for _, pr := range open {
		if pr.Kind != kindPR || pr.Author != viewer {
			continue
		}
		for _, key := range covers(pr.Body, repo, all) {
			newest[key] = max(newest[key], pr.Number)
		}
	}
	for i, p := range places {
		number := newest[p.key()]
		if number == 0 || lastBy(p.item, func(author string) bool { return author != viewer }) > all[kindPR+":"+strconv.Itoa(number)].CreatedAt {
			continue
		}
		places[i].Covered, places[i].Reason = true, fmt.Sprintf("your PR #%d addresses it", number)
	}
}

func byKey(open []item) map[string]item {
	res := make(map[string]item, len(open))
	for _, one := range open {
		res[one.key()] = one
	}
	return res
}

// bots that write under a name nothing tells a bot by.
var bots = map[string]bool{
	"coveralls": true, "cloudflare-workers-and-pages": true, "coderabbitai": true, "copilot-pull-request-reviewer": true,
	"github-actions": true, "dependabot": true, "renovate": true, "codecov": true,
}

func isBot(author string) bool {
	author = strings.ToLower(author)
	return strings.HasSuffix(author, "[bot]") || strings.HasPrefix(author, "app/") || bots[author]
}

func sorted[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }
