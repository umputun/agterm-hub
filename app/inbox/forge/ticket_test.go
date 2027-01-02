package forge

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTicketText_Ruled(t *testing.T) {
	for _, tc := range []struct {
		events []ticketEntry
		want   ticket
	}{
		{nil, ticket{Action: actWork, Owes: "me", Next: "Assigned to you"}},
		{[]ticketEntry{{Kind: saidComment, Author: "kim"}, {Kind: "label", Author: "me"}, {Kind: saidComment, Author: "x[bot]"}}, ticket{Action: actRespond, Owes: "me", Next: "kim wrote last"}},
		{[]ticketEntry{{Kind: saidComment, Author: "kim"}, {Kind: saidComment, Author: "me"}}, ticket{Action: actWaiting, Next: "You wrote last"}},
	} {
		assert.Equal(t, tc.want, ticketText{Login: "me", Events: tc.events}.ruled())
	}
}

func TestSheet_Ticket(t *testing.T) {
	s := testSheet(t)
	text := ticketText{Login: "me", Author: "kim", Assignees: []string{"me", "bob"}, Events: []ticketEntry{{Author: "x[bot]"}}}
	questions, err := s.ticketQuestions(text)
	require.NoError(t, err)
	assert.Equal(t, []string{"bob", "kim", noneOfThem}, func() (names []string) {
		for _, one := range questions["who"].Criteria {
			names = append(names, one.Name)
		}
		return names
	}())
	unsure := ticket{Action: actUnknown, Owes: "me", Next: notSure}
	for _, tc := range []struct {
		name string
		said replies
		want ticket
	}{
		{"answer", replies{"position": choose("show"), "act_maintainer": choose("answer")}, ticket{Action: actRespond, Owes: "me", Next: "Answer"}},
		{"fix", replies{"position": choose("show"), "act_maintainer": choose("fix")}, ticket{Action: actWork, Owes: "me", Next: "Investigate or fix"}},
		{"nothing it knows", replies{"position": choose("show"), "act_maintainer": choose("other")}, unsure},
		{"waits", replies{"position": choose("wait"), "act_contributor": choose("verify"), "who": choose("kim")}, ticket{Action: actWaiting, Owes: "kim", Next: "Test or confirm"}},
		{"waits for somebody", replies{"position": choose("wait"), "act_contributor": choose("other"), "who": choose(noneOfThem)}, ticket{Action: actWaiting, Next: "Waiting for a colleague"}},
		{"done", replies{"position": choose("hide")}, ticket{Action: actDone}},
		{"unsure", replies{"position": reply{Choice: "hide", Confidence: 0.1}}, unsure},
	} {
		assert.Equal(t, tc.want, s.ticket(text, tc.said), tc.name)
	}
}

func TestJev_AnswersAboutATicket(t *testing.T) {
	key := filepath.Join(t.TempDir(), "key")
	writeFile(t, key, "secret")
	payload, err := json.Marshal(ticketText{Login: "me", Author: "kim", References: []ticketEntry{{Source: "group/app#6", Author: "kim", Body: "x"}}})
	require.NoError(t, err)
	client := service(t, replies{"position": choose("wait"), "who": choose("kim"), "act_contributor": choose("answer")})
	said, err := jev{client: client, keyFile: key, sheet: testSheet(t), gitlab: true}.ask(t.Context(), payload)
	require.NoError(t, err)
	require.NoError(t, validTicket(said))
	assert.JSONEq(t, `{"summary":"","action":"waiting","owes":"kim","next":"Answer"}`, string(said))
	require.Error(t, validTicket(json.RawMessage(`{"action":"merge"}`)))
}
