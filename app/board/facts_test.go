package board

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/transcript"
)

const factsStart = 10000.0

func said(id int64, author, kind string, at float64, replyTo int64) store.Entry {
	return store.Entry{ID: id, Author: author, Kind: kind, Text: "x", State: store.StateSettled, ReplyTo: replyTo, Created: factsStart + at}
}

func paused(times ...[2]float64) []store.Pause {
	res := make([]store.Pause, len(times))
	for i, at := range times {
		res[i] = store.Pause{Since: factsStart + at[0], Until: factsStart + at[1]}
	}
	return res
}

func TestWindow_AFinishedTaskTellsHowItRan(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		var asked []string
		var spans []transcript.Span
		b.ReadFacts = func(_ context.Context, conversations []string, in []transcript.Span) (transcript.Facts, bool, error) {
			asked, spans = conversations, in
			return transcript.Facts{Answered: []string{"q1"}, Rounds: 2, PRs: []string{"https://github.com/a/b/pull/9/files", "javascript:alert(1)"},
				Models: []string{"claude-opus-5-6"}, Efforts: []string{"high"}, Folders: []string{"/home/user/.claude2", "/gone"}, Tokens: 7}, true, nil
		}
		b.Account = func(folder string) string { return map[string]string{"/home/user/.claude2": "claude2"}[folder] }
		time.Sleep(15 * time.Minute)
		b.says(task, "finish", "done")
		more, err := b.TellFacts(b.ctx())
		require.NoError(t, err)
		assert.False(t, more, "it is not told as done yet")
		b.ends(task, "done")
		b.after(5 * time.Second)
		b.round()
		more, err = b.TellFacts(b.ctx())
		require.NoError(t, err)
		assert.True(t, more)
		assert.Equal(t, []string{task.Conversation}, asked)
		require.Len(t, spans, 1)
		assert.InDelta(t, 900, spans[0].Until-spans[0].Since, 5)

		kept, err := b.Store.Facts(b.ctx(), task.ID)
		require.NoError(t, err)
		var told map[string]any
		require.NoError(t, json.Unmarshal([]byte(kept[b.taskAt(task.ID).Result]), &told))
		assert.InDelta(t, 900, told["work"], 5)
		delete(told, "work")
		delete(told, "began")
		assert.Equal(t, map[string]any{"origin": "", "added": false, "flew": 0.0, "auto": 0.0, "waited": 0.0, "yours": 1.0, "rounds": 2.0,
			"prs": []any{"https://github.com/a/b/pull/9"}, "models": []any{"claude-opus-5-6"}, "efforts": []any{"high"}, "accounts": []any{"claude2"}, "tokens": 7.0}, told)
		more, err = b.TellFacts(b.ctx())
		require.NoError(t, err)
		assert.False(t, more)
	})
}

func TestWindow_LoggedIn_HasNoListWithoutAValue(t *testing.T) {
	inWindow(t, func(b *bench) {
		data, err := json.Marshal(b.loggedIn(transcript.Facts{}, nil, nil))
		require.NoError(t, err)
		assert.NotContains(t, string(data), "null", "the page goes through each of them")
	})
}

func TestWindow_ATaskWhoseFactsCannotBeReadHoldsUpNoOther(t *testing.T) {
	inWindow(t, func(b *bench) {
		one, two := b.task("fix the lexer"), b.task("fix the parser")
		calls := 0
		b.ReadFacts = func(_ context.Context, conversations []string, _ []transcript.Span) (transcript.Facts, bool, error) {
			calls++
			if conversations[0] == two.Conversation {
				return transcript.Facts{}, false, errors.New("broken")
			}
			return transcript.Facts{}, false, nil
		}
		for _, task := range []store.Task{one, two} {
			b.says(task, "finish", "done")
			b.ends(task, "done")
		}
		b.after(5 * time.Second)
		b.round()
		for range 3 {
			_, err := b.TellFacts(b.ctx())
			require.NoError(t, err)
		}
		assert.Equal(t, 2, calls)
		kept, err := b.Store.Facts(b.ctx(), one.ID)
		require.NoError(t, err)
		assert.Len(t, kept, 1)
		assert.NotContains(t, kept[b.taskAt(one.ID).Result], "rounds", "no log was there")
		kept, err = b.Store.Facts(b.ctx(), two.ID)
		require.NoError(t, err)
		assert.Empty(t, kept)
	})
}

func TestFactsOf_OnlyAPauseThatWaitedForTheUserCountsAsWaiting(t *testing.T) {
	task := store.Task{Created: factsStart}
	lines := []store.Entry{said(1, "user", "text", 0, 0), said(2, "session", "need", 100, 0), said(3, "user", "text", 200, 2), said(4, "session", "result", 300, 0),
		said(5, "user", "text", 500, 0), said(6, "session", "stage", 510, 0), said(7, "session", "result", 700, 0), said(8, "user", "text", 900, 2)}
	pauses := paused([2]float64{100, 200}, [2]float64{300, 500}, [2]float64{600, 650}, [2]float64{700, 900})
	res := factsOf(task, lines[6], lines, pauses)
	assert.InDelta(t, 150, *res.Waited, 0.01)
	assert.InDelta(t, 350, res.Work, 0.01)
	assert.Nil(t, factsOf(store.Task{Created: factsStart, Flew: -1}, lines[6], lines, pauses).Waited, "it is from before waits were kept")

	stopped := []store.Entry{lines[0], lines[1], said(3, "server", store.KindPaused, 120, 0), said(4, "server", store.KindContinued, 190, 0),
		said(5, "user", "text", 200, 2), said(6, "session", "result", 300, 0)}
	pauses = paused([2]float64{100, 120}, [2]float64{120, 190})
	res = factsOf(task, stopped[5], stopped, pauses)
	assert.InDelta(t, 20, *res.Waited, 0.01)
	assert.InDelta(t, 210, res.Work, 0.01)
	assert.Equal(t, 1, repliesIn(stopped, pauses), "answered as the task went on")

	first, renewed, last := lines[:4:4], said(6, "server", store.KindRenewed, 505, 0), lines[6]
	tests := []struct {
		name   string
		lines  []store.Entry
		pauses []store.Pause
		want   float64
	}{
		{"a dialog as the first thing after it goes on", append(first, renewed, last), paused([2]float64{300, 505}, [2]float64{550, 650}), 100},
		{"a stage that was settled after the result", append(first, said(5, "claude", "stage", 250, 0), last), paused([2]float64{300, 500}), 0},
		{"a pause that goes on over the result", first, paused([2]float64{100, 900}), 200},
		{"a question as the first word after a result", append(first, said(5, "session", "need", 400, 0), last), paused([2]float64{300, 600}), 200},
		{"a result before the wait was seen to end", append(first, renewed, last), paused([2]float64{290, 505}), 10},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res := factsOf(task, tc.lines[len(tc.lines)-1], tc.lines, tc.pauses)
			assert.InDelta(t, tc.want, *res.Waited, 0.01)
		})
	}
}

func TestSpansOf_LeavesOutWhatTheSessionDidForOthers(t *testing.T) {
	first := []store.Entry{said(1, "user", "text", 0, 0), said(4, "session", "result", 300, 0)}
	last := said(7, "session", "result", 700, 0)
	span := func(since, until float64) transcript.Span {
		return transcript.Span{Since: factsStart + since, Until: factsStart + until}
	}
	tests := []struct {
		name    string
		between []store.Entry
		want    []transcript.Span
	}{
		{"a stage begins the next part", []store.Entry{said(5, "user", "text", 500, 0), said(6, "session", "stage", 510, 0)}, []transcript.Span{span(0, 300), span(510, 700)}},
		{"a new session does", []store.Entry{said(5, "user", "text", 350, 0), said(6, "server", store.KindRenewed, 505, 0)}, []transcript.Span{span(0, 300), span(505, 700)}},
		{"nothing said before the next result", nil, []transcript.Span{span(0, 300), span(300, 700)}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			lines := append(append(first[:2:2], tc.between...), last)
			assert.Equal(t, tc.want, spansOf(store.Task{Created: factsStart}, last, lines))
		})
	}
}

func TestRepliesIn_OnlyTheFirstTextAfterAQuestionIsAnAnswer(t *testing.T) {
	need, text := said(1, "session", "need", 100, 0), said(3, "user", "text", 500, 1)
	pilot := said(2, "server", store.KindPilot, 110, 1)
	assert.Equal(t, 1, repliesIn([]store.Entry{need, said(2, "user", "text", 110, 1), text}, nil))
	assert.Equal(t, 0, repliesIn([]store.Entry{need, pilot, text}, nil), "autopilot was first")
	assert.Equal(t, 0, repliesIn([]store.Entry{need, said(2, store.AuthorProgram, "text", 110, 1), text}, nil), "a program was first")
	assert.Equal(t, 0, repliesIn([]store.Entry{need, text}, paused([2]float64{100, 300})), "it was answered in the session")
	assert.Equal(t, 1, repliesIn([]store.Entry{need, text}, paused([2]float64{100, 499.5})))
}
