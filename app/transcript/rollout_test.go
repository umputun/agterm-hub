package transcript

import (
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"testing"
)

func TestReadFacts_CodexCountsOnlyWorkInTheSpan(t *testing.T) {
	const id = "00000000-1234-7000-8000-123456789abc"
	home := filepath.Join(t.TempDir(), "account [1]")
	path := filepath.Join(home, "archived_sessions", "rollout-date-"+id+".jsonl")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	rows := `{"timestamp":1,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"output_tokens":50}}}}
{"timestamp":2,"type":"turn_context","payload":{"model":"model-a","effort":"high"}}
{"timestamp":3,"type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"tool1","command":["/bin/zsh","-lc","revmux --task xyz --run 2"]}}}
{"timestamp":3.5,"type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"tool2","command":["gh","pr","create"],"exit_code":0,"aggregated_output":"https://example.com/owner/app/pull/31"}}}
{"timestamp":4,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"output_tokens":63}}}}
{"timestamp":5,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"output_tokens":63}}}}
{"timestamp":6,"type":"event_msg","payload":{"type":"task_complete"}}
{"timestamp":7,"type":"turn_context","payload":{"model":"model-b"}}
`
	require.NoError(t, os.WriteFile(path, []byte(rows), 0o600))
	got, ok := Find([]string{home}, id)
	require.True(t, ok)
	assert.Equal(t, path, got)
	w := Work{Folders: []string{home}, Conversations: []string{id}, Spans: []Span{{2, 5}}}
	stats, there, err := ReadFacts(t.Context(), w)
	require.NoError(t, err)
	require.True(t, there)
	assert.Equal(t, []string{"model-a"}, stats.Models)
	assert.Equal(t, "Codex", stats.Agent)
	assert.Equal(t, []string{"high"}, stats.Efforts)
	assert.Equal(t, 13, stats.Tokens)
	assert.Equal(t, 1, stats.Rounds)
	assert.Equal(t, []string{"https://example.com/owner/app/pull/31"}, stats.PRs)
	turn, err := New(Labels{}, nil).Turn(path, Look{})
	require.NoError(t, err)
	assert.Equal(t, stats.PRs, turn.PRs)
	w.Spans = []Span{{6, 6}}
	_, there, err = ReadFacts(t.Context(), w)
	require.NoError(t, err)
	assert.False(t, there)
}
