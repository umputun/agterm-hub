package forge

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadSheet_RefusesAFileThatLacksSomething(t *testing.T) {
	text, err := builtIn(textJev)
	require.NoError(t, err)
	for _, change := range [][2]string{
		{"  resolved:\n", "  resolves:\n"}, {"      cannot_tell: >-", "      not_known: >-"}, {"  yes: 0.5", "  yes: 0"}, {"limits:", "limit:"}, {"type: noul", "type: maybe"},
	} {
		require.Contains(t, text, change[0])
		_, err = readSheet(strings.Replace(text, change[0], change[1], 1))
		require.Error(t, err, change[0])
	}
}

func TestCriteria_KeepTheirOrder(t *testing.T) {
	data, err := json.Marshal(criteria{{"b", "1"}, {"a", "2"}})
	require.NoError(t, err)
	assert.Less(t, bytes.Index(data, []byte(`"b":"1"`)), bytes.Index(data, []byte(`"a":"2"`)))
}

func TestSheet_QuestionsFollowTheItem(t *testing.T) {
	s := testSheet(t)
	ask := func(c candidate) map[string]question {
		res, err := s.questions(c)
		require.NoError(t, err)
		for id, one := range res {
			assert.NotContains(t, one.Instructions, "{{", id)
		}
		return res
	}
	c := thread(issueUpdates, "alice", "me", "codecov", "bob")
	got := ask(c)
	assert.Contains(t, got["effect"].Instructions, "`e4`")
	assert.NotContains(t, got, "kind_e3")
	assert.Contains(t, got, "handled_e2")
	assert.NotContains(t, got, "handled_e4")
	assert.False(t, got["basis"].Criteria.has(dropHandoff))
	assert.NotContains(t, got, "hold")

	own := ask(thread(ownPRs, "alice"))
	assert.Contains(t, own, "hold")
	assert.Contains(t, own["maint_promise"].Instructions, s.Notes["own_promise"])
	assert.Contains(t, own["kind_opening"].Instructions, s.Notes["own_opening"])
	assert.Contains(t, own["kind_e1"].Instructions, s.Notes["own_kind"])

	c = thread(unreviewed)
	c.OpenerRole = roleTeam
	c.Linked = []change{{Number: 9, ReviewState: "CHANGES_REQUESTED", Entries: []judged{{Author: "me", At: day3}}}}
	got = ask(c)
	assert.Contains(t, got, "separate_ask")
	assert.Contains(t, got["kind_opening"].Instructions, s.Notes["team_opening"])
	assert.Contains(t, got["handled_opening"].Instructions, "`pr9-1`")

	many := make([]string, s.Limits.Entries+1)
	for i := range many {
		many[i] = "alice"
	}
	got = ask(thread(unreviewed, many...))
	assert.Contains(t, got["older_open"].Instructions, "`e2`")
	assert.NotContains(t, got, "kind_e1")
}

func TestSheet_ViewMarksWhatIsCutAndSendsNoTitleOfAnotherRepo(t *testing.T) {
	s := testSheet(t)
	c := thread(unreviewed, "me", "codecov")
	c.Body = strings.Repeat("я", s.Limits.Opening+1)
	c.Commits = []commit{{At: day1}, {At: day3}}
	c.References = map[string]state{"#7": {Kind: kindPR, Status: statusLanded, Title: "ours"}, "other/inner#8": {Kind: kindIssue, Status: statusOpen, Title: "a secret"}}
	v := s.view(c)
	assert.Equal(t, strings.Repeat("я", s.Limits.Opening)+" [CUT OFF]", v.Thread.Opening)
	assert.Equal(t, map[string]string{"#7": "pr landed: ours", "other/inner#8": "issue open"}, v.References)
	assert.Equal(t, 1, v.Pushed)
	assert.True(t, v.Events[0].ByMaintainer)
	assert.True(t, v.Events[1].Automated)
}
