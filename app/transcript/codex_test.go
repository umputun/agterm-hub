package transcript

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReader_CodexTurns(t *testing.T) {
	const id = "00000000-1234-7000-8000-123456789abc"
	assert.Equal(t, id, CodexThread("/logs/rollout-date-"+id+".jsonl"))
	assert.Empty(t, CodexThread("/logs/"+id+".jsonl"))
	r := New(Labels{}, nil)
	path := t.TempDir() + "/rollout-date-" + id + ".jsonl"
	read := func(rows string) Turn {
		t.Helper()
		require.NoError(t, os.WriteFile(path, []byte(rows), 0o600))
		turn, err := r.Turn(path, Look{})
		require.NoError(t, err)
		return turn
	}
	const start = `{"type":"event_msg","timestamp":1,"payload":{"type":"task_started"}}
{"type":"event_msg","timestamp":2,"payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"text":"check the page"}]}}}
`
	assert.Equal(t, Running, read(start).State)
	failed := read(start + `{"type":"event_msg","timestamp":3,"payload":{"type":"task_complete","error":{"message":"  limit reached\nmore details"}}}` + "\n")
	assert.Equal(t, Stopped, failed.State)
	assert.Equal(t, "limit reached", failed.Failure)
	turn := read(start + `{"type":"event_msg","timestamp":3,"payload":{"type":"task_complete","last_agent_message":"fixed"}}` + "\n")
	assert.Equal(t, Ended, turn.State)
	assert.Equal(t, "fixed", turn.Reply)
	assert.Equal(t, "fixed", turn.Said)
	assert.Equal(t, "check the page", turn.LastTyped().Text)
	const stopped = `{"type":"event_msg","timestamp":4,"payload":{"type":"turn_aborted"}}
`
	assert.Equal(t, Stopped, read(start+stopped).State)
	later := read(start + stopped + `{"type":"event_msg","timestamp":5,"payload":{"type":"task_started"}}
{"type":"event_msg","timestamp":6,"payload":{"type":"task_complete","last_agent_message":"other"}}
`)
	assert.Equal(t, Ended, later.State)
	assert.InDelta(t, 4.0, later.LastStop, 0.001)
}

func TestReader_CodexNoticesLeaveTheLastReply(t *testing.T) {
	dir := t.TempDir()
	folder := dir + "/sessions/2026/07/18"
	require.NoError(t, os.MkdirAll(folder, 0o700))
	const id = "00000000-1234-7000-8000-123456789abc"
	path := folder + "/rollout-date-" + id + ".jsonl"
	rows := `{"type":"event_msg","timestamp":1,"payload":{"type":"task_started"}}
{"type":"event_msg","timestamp":2,"payload":{"type":"task_complete","last_agent_message":"the answer"}}
{"type":"event_msg","timestamp":3,"payload":{"type":"task_started"}}
{"type":"response_item","timestamp":4,"payload":{"type":"message","role":"developer","content":[{"text":"` + CodexNotice + `\nnew note"}]}}
{"type":"event_msg","timestamp":5,"payload":{"type":"task_complete","last_agent_message":"noted"}}
`
	require.NoError(t, os.WriteFile(path, []byte(rows), 0o600))
	found, ok := Find([]string{dir}, id)
	require.True(t, ok)
	assert.Equal(t, path, found)
	turn, err := New(Labels{}, nil).Turn(found, Look{})
	require.NoError(t, err)
	assert.Equal(t, "the answer", turn.Reply)
	assert.InDelta(t, 2.0, turn.Ended, 0.001)
	for _, report := range []string{"finish", "need"} {
		withWork := strings.Replace(rows, `{"type":"event_msg","timestamp":5`, `{"type":"event_msg","timestamp":4,"payload":{"type":"item_completed","item":{"type":"CommandExecution","command":["/bin/zsh","-lc","agterm-hub `+report+` 'details'"]}}}
{"type":"event_msg","timestamp":5`, 1)
		require.NoError(t, os.WriteFile(path, []byte(withWork), 0o600))
		turn, err = New(Labels{}, regexp.MustCompile(`agterm-hub (finish|need)\b`)).Turn(path, Look{})
		require.NoError(t, err)
		assert.InDelta(t, 5.0, turn.Ended, 0.001)
		assert.Equal(t, "noted", turn.Reply)
	}
}

func TestReader_CodexStopBeforeTheTail(t *testing.T) {
	path := t.TempDir() + "/rollout-date-00000000-1234-7000-8000-000000000001.jsonl"
	rows := `{"type":"event_msg","timestamp":2,"payload":{"type":"turn_aborted"}}
{"type":"event_msg","timestamp":3,"payload":{"type":"task_started"}}
{"type":"response_item","timestamp":4,"payload":{"type":"message","role":"assistant","content":[{"text":"` + strings.Repeat("x", 600000) + `"}]}}
{"type":"event_msg","timestamp":5,"payload":{"type":"task_complete","last_agent_message":"done"}}
`
	require.NoError(t, os.WriteFile(path, []byte(rows), 0o600))
	turn, err := New(Labels{}, nil).Turn(path, Look{})
	require.NoError(t, err)
	assert.InDelta(t, 2.0, turn.LastStop, 0.01)
}

func TestReader_CodexSignalNeedsMailToReplaceAReply(t *testing.T) {
	const before = `{"type":"event_msg","timestamp":1,"payload":{"type":"task_started"}}
{"type":"event_msg","timestamp":2,"payload":{"type":"task_complete","last_agent_message":"the answer"}}
{"type":"event_msg","timestamp":3,"payload":{"type":"task_started"}}
{"type":"event_msg","timestamp":4,"payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"text":"` + CodexSignal + `"}]}}}
`
	const mail = `{"type":"response_item","timestamp":5,"payload":{"type":"message","role":"developer","content":[{"text":"` + CodexMail + `\ndo more"}]}}
`
	const after = `{"type":"event_msg","timestamp":6,"payload":{"type":"task_complete","last_agent_message":"later"}}
`
	for _, tc := range []struct {
		extra, want string
		empty       bool
	}{{"", "the answer", true}, {mail, "later", false}, {strings.Replace(mail, CodexMail, `Warning: truncated output (original token count: 17000)\nTotal output lines: 1100\n\n`+CodexMail, 1), "later", false}} {
		path := t.TempDir() + "/rollout-date-00000000-1234-7000-8000-123456789abc.jsonl"
		require.NoError(t, os.WriteFile(path, []byte(before+tc.extra+after), 0o600))
		got, err := New(Labels{}, nil).Turn(path, Look{})
		require.NoError(t, err)
		assert.Equal(t, tc.empty, got.WakeEnded > 0)
		assert.Equal(t, tc.want, got.Reply)
		assert.Empty(t, got.Typed)
		if tc.empty {
			assert.InDelta(t, 1., got.Started, 0.001)
			assert.InDelta(t, 2., got.Ended, 0.001)
			assert.InDelta(t, 3., got.WakeStarted, 0.001)
			assert.InDelta(t, 6., got.WakeEnded, 0.001)
		} else {
			assert.InDelta(t, 3., got.Started, 0.001)
			assert.InDelta(t, 6., got.Ended, 0.001)
		}
	}
}

func TestReader_InterruptedSignalLeavesThePreviousTurn(t *testing.T) {
	for _, end := range []string{`{"type":"turn_aborted"}`, `{"type":"error","message":"denied"}`, `{"type":"task_complete","error":{"message":"denied"}}`} {
		path := t.TempDir() + "/rollout-date-00000000-1234-7000-8000-123456789abc.jsonl"
		rows := `{"type":"event_msg","timestamp":1,"payload":{"type":"task_started"}}
{"type":"event_msg","timestamp":2,"payload":{"type":"task_complete","last_agent_message":"still here"}}
{"type":"event_msg","timestamp":3,"payload":{"type":"task_started"}}
{"type":"event_msg","timestamp":4,"payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"text":"` + CodexSignal + `"}]}}}
{"type":"event_msg","timestamp":5,"payload":` + end + `}
`
		require.NoError(t, os.WriteFile(path, []byte(rows), 0o600))
		turn, err := New(Labels{}, nil).Turn(path, Look{})
		require.NoError(t, err)
		assert.Equal(t, Ended, turn.State)
		assert.Equal(t, "still here", turn.Said)
		assert.InDelta(t, 5., turn.LastStop, 0.001)
		assert.InDelta(t, 3., turn.WakeStarted, 0.001)
		assert.InDelta(t, 5., turn.WakeEnded, 0.001)
	}
}
