package forge

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVerdictOn_RefusesWhatCannotBeUsed(t *testing.T) {
	c := candidate{Body: "see #7", AllowedDrops: []string{"thanks", dropHandoff}, Events: []judged{{ID: "e1", Body: "moved to #8"}, {ID: "e2", Body: "#70"}},
		References: map[string]state{"#7": {Status: statusLanded}, "#8": {Status: statusOpen}}}
	for _, tc := range []struct {
		name   string
		answer object
		ok     bool
	}{
		{"keep", keepVerdict(byMaintainer, "a", "b"), true},
		{"keep for nobody", keepVerdict("alice", "a", "b"), false},
		{"keep for nothing", keepVerdict(byMaintainer, "a", " "), false},
		{"keep without a reason", keepVerdict(byMaintainer, " ", "b"), false},
		{"a reason of two lines", keepVerdict(byMaintainer, "a\nb", "b"), false},
		{"uncertain", object{"verdict": "uncertain", "reason": "a", "unsettled": "b"}, true},
		{"uncertain of nothing", object{"verdict": "uncertain", "reason": "a"}, false},
		{"drop", dropVerdict("thanks", "e1"), true},
		{"drop for an entry that is not there", dropVerdict("thanks", "e9"), false},
		{"drop on a basis that is not allowed", dropVerdict("no_request", "e1"), false},
		{"handoff to what landed", dropVerdict(dropHandoff, openingID), true},
		{"handoff to what is open", dropVerdict(dropHandoff, "e1"), false},
		{"handoff to a longer number", dropVerdict(dropHandoff, "e2"), false},
		{"merge", object{"verdict": "merge"}, false},
	} {
		data, err := json.Marshal(tc.answer)
		require.NoError(t, err)
		_, err = verdictOn(c, data)
		assert.Equal(t, tc.ok, err == nil, tc.name)
	}
	_, err := verdictOn(c, json.RawMessage(`"keep"`))
	require.Error(t, err)
}

func TestVerdict_NextIsNotSaidTwice(t *testing.T) {
	assert.Equal(t, "You: review it", verdict{Verdict: "keep", OwedBy: byMaintainer, Reason: "a new PR", Action: "review it"}.next())
	assert.Equal(t, "Contributor: test it", verdict{Verdict: "keep", OwedBy: byContributor, Reason: "waits", Action: "test it"}.next())
	assert.Empty(t, verdict{Verdict: "keep", OwedBy: byMaintainer, Reason: "Review it now", Action: "review it"}.next())
	assert.Empty(t, verdict{Verdict: "uncertain", Reason: "a", Action: "b"}.next())
}

func TestVerdict_AnOpenItemNobodyActsOnIsToBeClosed(t *testing.T) {
	drop := verdict{Verdict: "drop", Reason: "thanks", DropBasis: "thanks", Evidence: "e2"}
	waits := verdict{Verdict: "keep", OwedBy: byContributor, Action: "answer", Reason: "waiting on contributor: answer"}
	talk := thread(discussionNews, "me", "alice")
	talk.Kind = kindDiscussion
	pr := thread(authorUpdates, "me", "alice")
	pr.Kind = kindPR
	assigned := thread(assignedIssues, "codecov")
	assigned.Author = "me"
	for _, tc := range []struct {
		name   string
		c      candidate
		said   verdict
		closes bool
	}{
		{"issue", thread(issueUpdates, "me", "alice"), drop, true},
		{"PR", pr, drop, true},
		{"discussion", talk, drop, false},
		{"own plan nobody wrote on", thread(ownIssues), drop, false},
		{"own issue assigned to him with a bot on it", assigned, drop, false},
		{"he wrote last", thread(assignedIssues, "alice", "me"), drop, false},
		{"somebody owes something", thread(issueUpdates, "me", "alice"), waits, false},
	} {
		want := tc.said
		if tc.closes {
			want = verdict{Verdict: "keep", OwedBy: byMaintainer, Action: toClose, Reason: "nobody has the next step: " + toClose}
		}
		assert.Equal(t, want, tc.said.orClose(tc.c), tc.name)
	}
}
