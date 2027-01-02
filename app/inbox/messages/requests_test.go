package messages

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSorter_TakesOnlyWhatTheRulesAllow(t *testing.T) {
	c := chat{
		posts: []post{{ID: "old", At: 9}, {ID: "own", At: 9, News: true, Mine: true}, {ID: "new", At: 9, News: true}, {ID: "gone", At: 9, News: true, Deleted: true}, {ID: "one", At: 9}, {ID: "ancient"}},
		open:  []request{{Number: 4, posts: []string{"one"}}},
		owned: map[string]bool{"old": false, "one": true},
	}
	tests := []struct {
		name    string
		answer  string
		numbers []int64
		news    []bool
		err     string
	}{
		{name: "a new one", answer: wants(0, "work", "Fix it", "new", "old"), numbers: []int64{0}, news: []bool{false}},
		{name: "two of one message", answer: wants(0, "work", "Fix it", "new") + "," + wants(0, "respond", "Say when", "new"), numbers: []int64{0, 0}, news: []bool{false, false}},
		{name: "a new one of a settled message", answer: wants(0, "work", "Fix it", "old")},
		{name: "a new one of the message of an open one", answer: wants(0, "work", "Fix it", "one")},
		{name: "a new one by the user", answer: wants(0, "work", "Fix it", "own")},
		{name: "a new one of a deleted message", answer: wants(0, "work", "Fix it", "gone")},
		{name: "a new one of an old message that came along", answer: wants(0, "work", "Fix it", "ancient")},
		{name: "a new one that is done", answer: wants(0, "done", "Fix it", "new")},
		{name: "others add to an open one", answer: wants(4, "work", "Fix it", "new"), numbers: []int64{4}, news: []bool{true}},
		{name: "the user adds to an open one", answer: wants(4, "work", "Fix it", "own"), numbers: []int64{4}, news: []bool{false}},
		{name: "nothing", answer: ""},
		{name: "an unknown message", answer: wants(0, "work", "Fix it", "p9"), err: "it names a message it was not given"},
		{name: "an unknown number", answer: wants(5, "work", "Fix it", "new"), err: "it names a request that is not open, or one twice"},
		{name: "a number twice", answer: wants(4, "work", "Fix it", "new") + "," + wants(4, "work", "Fix it", "new"), err: "it names a request that is not open, or one twice"},
		{name: "an unknown action", answer: wants(0, "sleep", "Fix it", "new"), err: "it has an unknown action"},
		{name: "no title", answer: wants(0, "work", "", "new"), err: "a new request has no title"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := (&sorter{since: 5}).apply(c, json.RawMessage(`{"requests":[`+tt.answer+`]}`))
			if tt.err != "" {
				require.EqualError(t, err, tt.err)
				return
			}
			require.NoError(t, err)
			var numbers []int64
			var news []bool
			for _, one := range got {
				numbers, news = append(numbers, one.number), append(news, one.news)
			}
			assert.Equal(t, tt.numbers, numbers)
			assert.Equal(t, tt.news, news)
		})
	}
	for _, answer := range []string{"[]", "{}", "sorry"} {
		_, err := (&sorter{}).apply(c, json.RawMessage(answer))
		require.Error(t, err)
	}
}
