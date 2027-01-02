package forge

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRuled_WhoWroteLastWaits(t *testing.T) {
	mine, hers, bot := judged{Author: "me"}, judged{Author: "alice"}, judged{Author: "codecov"}
	for _, tc := range []struct {
		name   string
		c      candidate
		owed   string
		reason string
	}{
		{"own PR", candidate{Kind: kindPR, Author: "me", Bucket: ownPRs}, byMaintainer, "why"},
		{"new issue", candidate{Kind: kindIssue, Author: "alice", Bucket: unreviewed}, byMaintainer, "why"},
		{"own issue", candidate{Kind: kindIssue, Author: "me", Bucket: ownIssues}, byContributor, "you wrote last"},
		{"own issue with an answer", candidate{Kind: kindIssue, Author: "me", Bucket: ownIssues, Events: []judged{hers, bot}}, byMaintainer, "alice wrote last"},
		{"assigned issue he answered", candidate{Kind: kindIssue, Author: "alice", Bucket: assignedIssues, Events: []judged{hers, mine}}, byContributor, "you wrote last"},
		{"news", candidate{Kind: kindIssue, Author: "alice", Bucket: issueUpdates, Events: []judged{mine, hers}}, byMaintainer, "why"},
	} {
		tc.c.Login = "me"
		got := ruled(tc.c, "why")
		assert.Equal(t, tc.owed, got.OwedBy, tc.name)
		assert.Equal(t, tc.reason, got.Reason, tc.name)
		assert.Empty(t, got.next(), tc.name)
	}
}
