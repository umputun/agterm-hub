package board

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/store"
)

func TestWindow_AFinishedTaskTellsHowItRan(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		var asked []string
		var spans []agents.Span
		b.coder.FactsFunc = func(_ context.Context, conversations []string, in []agents.Span) (agents.Facts, bool, error) {
			asked, spans = conversations, in
			return agents.Facts{Answered: []string{"q1"}, Rounds: 2, PRs: []string{"https://github.com/a/b/pull/9/files", "javascript:alert(1)"},
				Models: []string{"claude-opus-5-6"}, Efforts: []string{"high"}, Accounts: []string{"claude2"}, Tokens: 7}, true, nil
		}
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

func TestWindow_ATaskWhoseFactsCannotBeReadHoldsUpNoOther(t *testing.T) {
	inWindow(t, func(b *bench) {
		one, two := b.task("fix the lexer"), b.task("fix the parser")
		calls := 0
		b.coder.FactsFunc = func(_ context.Context, conversations []string, _ []agents.Span) (agents.Facts, bool, error) {
			calls++
			if conversations[0] == two.Conversation {
				return agents.Facts{}, false, errors.New("broken")
			}
			return agents.Facts{}, false, nil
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
