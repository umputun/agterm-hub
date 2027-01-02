package transcript

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
)

const base = 1_800_000_000

var testLabels = Labels{
	User:    "Typed on the page:",
	Forward: []string{"Typed in the list of tasks and passed on. It answers no question:\n", "An earlier wording:"},
	Brief:   "Added by the hub:",
	Notice:  "A note of the server:",
	Other:   []string{"hub:", "The supervisor asks:"},
}

var testReported = regexp.MustCompile(`\bagterm-hub (stage|plan|need|finish)\b`)

type fields map[string]any

func stampAt(second float64) string {
	return time.UnixMicro(int64((base + second) * 1e6)).UTC().Format("2006-01-02T15:04:05.000000Z")
}

func rowAt(second float64, kind string, more fields) fields {
	res := fields{"type": kind, "timestamp": stampAt(second)}
	maps.Copy(res, more)
	return res
}

func userAt(second float64, content any) fields {
	return rowAt(second, "user", fields{"message": fields{"role": "user", "content": content}})
}

func claudeAt(second float64, blocks ...any) fields {
	return rowAt(second, "assistant", fields{"message": fields{"role": "assistant", "content": blocks}})
}

func saidAt(second float64, text string) fields { return claudeAt(second, textBlock(text)) }

func endedAt(second float64) fields {
	return rowAt(second, "system", fields{"subtype": "turn_duration", "durationMs": 1000})
}

func resultAt(second float64, id string, failed bool) fields {
	return userAt(second, []any{fields{"type": "tool_result", "tool_use_id": id, "content": "x", "is_error": failed}})
}

func textBlock(text string) fields { return fields{"type": "text", "text": text} }

func callBlock(id, name string, in fields) fields {
	return fields{"type": "tool_use", "id": id, "name": name, "input": in}
}

func askBlock(question string) fields {
	return callBlock("q", "AskUserQuestion", fields{"questions": []any{fields{"question": question, "options": []any{fields{"label": "Yes"}}}}})
}

func attachedAt(second float64, parts ...string) fields {
	return rowAt(second, "attachment", fields{"attachment": fields{"type": "hook_additional_context", "content": parts}})
}

func queuedAt(second float64, kind string, prompt any) fields {
	return rowAt(second, "attachment", fields{"attachment": fields{"type": "queued_command", "commandMode": "prompt", "origin": fields{"kind": kind}, "prompt": prompt}})
}

func wokenBy(mail string) string {
	return "<task-notification>\n<system-reminder>\nStop hook blocking error from command \"Stop\": " + mail + "\n</system-reminder></task-notification>"
}

func jsonl(t *testing.T, rows ...fields) string {
	t.Helper()
	var sb strings.Builder
	for _, r := range rows {
		data, err := json.Marshal(r)
		require.NoError(t, err)
		sb.Write(data)
		sb.WriteByte('\n')
	}
	return sb.String()
}

func writeTo(t *testing.T, path, text string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
	require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
}

func appendTo(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f.WriteString(text)
	require.NoError(t, err)
	require.NoError(t, f.Close())
}

func newReader(near, far int64) *Reader {
	r := New(testLabels, testReported)
	r.near, r.far = near, far
	return r
}

func turnIn(t *testing.T, r *Reader, path string, look Look) agents.Turn {
	t.Helper()
	res, err := r.Turn(path, look)
	require.NoError(t, err)
	return res
}

func steps(count int) []fields {
	res := make([]fields, 0, count)
	for i := range count {
		res = append(res, saidAt(1+float64(i)/100, "step "+strings.Repeat("x", 400)))
	}
	return res
}

func TestReader_GrowingLogReadsAsFromItsStart(t *testing.T) {
	queued := func(second float64, text string) fields { return queuedAt(second, "human", text) }
	meta := func(r fields, more fields) fields { maps.Copy(r, more); return r }
	picture := fields{"type": "image", "source": fields{"type": "base64", "data": strings.Repeat("x", 5000)}}
	tests := []struct {
		name  string
		grows [][]fields
	}{
		{"calls and turns", [][]fields{
			{userAt(0, "fix it"), rowAt(1, "mode", nil)}, {saidAt(10, "Looking.")},
			{claudeAt(20, callBlock("q", "Bash", fields{"command": "ls " + strings.Repeat("x", 5000)}))},
			{userAt(30, []any{fields{"type": "tool_result", "tool_use_id": "q", "content": strings.Repeat("y", 5000)}}), saidAt(40, "Done.")},
			{endedAt(50)}, {userAt(60, "and this")}}},
		{"rows that are no prompt and mail in a turn", [][]fields{
			{userAt(0, "fix it")}, {meta(userAt(10, "Base directory for this skill: /x"), fields{"isMeta": true})},
			{meta(userAt(20, "This session is being continued"), fields{"isCompactSummary": true})}, {attachedAt(30, "← look at this")},
			{queued(40, "and the tests")}, {userAt(50, []any{picture, textBlock("see this")})},
			{meta(saidAt(60, "API Error"), fields{"isApiErrorMessage": true})}, {rowAt(70, "queue-operation", fields{"content": "x"})}, {endedAt(80)},
			{meta(userAt(90, "a report"), fields{"isMeta": true, "promptSource": "system"})}}},
	}
	for _, tt := range tests {
		for _, near := range []int64{nearBytes, 3000, 300} {
			t.Run(fmt.Sprintf("%s, %d bytes", tt.name, near), func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "log.jsonl")
				grown := newReader(near, farBytes)
				for i, rows := range tt.grows {
					appendTo(t, path, jsonl(t, rows...))
					want := turnIn(t, newReader(near, farBytes), path, Look{})
					assert.Equal(t, want, turnIn(t, grown, path, Look{}), "after part %d", i)
				}
			})
		}
	}
}

func TestReader_ReadsOnlyWhatWasAdded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.jsonl")
	text := jsonl(t, append([]fields{userAt(0, "fix it")}, steps(20)...)...)
	writeTo(t, path, text)
	r := newReader(nearBytes, farBytes)
	assert.Equal(t, "fix it", turnIn(t, r, path, Look{}).LastTyped().Text)

	// what was read already is made unreadable, all but the end that is compared
	writeTo(t, path, strings.Repeat("#", len(text)-1000)+text[len(text)-1000:]+jsonl(t, saidAt(9, "Done."), endedAt(10)))
	got := turnIn(t, r, path, Look{})
	assert.Equal(t, []any{agents.Ended, "fix it", "Done."}, []any{got.State, got.LastTyped().Text, got.Reply})
}

func TestReader_UnchangedLogIsNotOpened(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.jsonl")
	writeTo(t, path, jsonl(t, userAt(0, "fix it")))
	r := newReader(nearBytes, farBytes)
	want := turnIn(t, r, path, Look{})
	require.NoError(t, os.Chmod(path, 0))
	assert.Equal(t, want, turnIn(t, r, path, Look{}))
	_, err := r.Turn(path, Look{Asked: &Asked{ID: "q"}})
	require.ErrorIs(t, err, os.ErrPermission)
}

func TestReader_StartOfALongTurnIsFound(t *testing.T) {
	// the pictures of one turn pushed its start out of a fixed length, and it counted as over
	for name, tt := range map[string]struct {
		last []fields
		want agents.State
	}{"running": {nil, agents.Running}, "ended": {[]fields{endedAt(9)}, agents.Ended}, "interrupted": {[]fields{userAt(9, "[Request interrupted by user]")}, agents.Stopped}} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "log.jsonl")
			writeTo(t, path, jsonl(t, append(append([]fields{userAt(0, "fix it")}, steps(20)...), tt.last...)...))
			assert.Equal(t, tt.want, turnIn(t, newReader(1000, 2000), path, Look{}).State)
		})
	}
}

func TestReader_StartOfALongTurnIsLookedForOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.jsonl")
	appendTo(t, path, jsonl(t, append([]fields{userAt(0, "fix it")}, steps(20)...)...))
	r := newReader(1000, 2000)
	assert.InDelta(t, base, turnIn(t, r, path, Look{}).Started, 0.001)
	first := r.logs[path].tail.start

	for _, tt := range []struct {
		row  fields
		want agents.State
	}{{saidAt(2, "one more"), agents.Running}, {saidAt(3, "and one"), agents.Running}, {endedAt(4), agents.Ended}} {
		appendTo(t, path, jsonl(t, tt.row))
		assert.Equal(t, tt.want, turnIn(t, r, path, Look{}).State)
		assert.Equal(t, first, r.logs[path].tail.start)
	}
	assert.Zero(t, turnIn(t, r, path, Look{}).Started, "a short look does not see the start")
	got := turnIn(t, r, path, Look{Typed: true})
	assert.InDelta(t, base, got.Started, 0.001)
	assert.Equal(t, "fix it", got.LastTyped().Text)

	for _, row := range []fields{userAt(5, "and this"), saidAt(6, "on it")} {
		appendTo(t, path, jsonl(t, row))
		turnIn(t, r, path, Look{})
	}
	assert.Less(t, len(r.logs[path].tail.events), 10)
}

func TestReader_TextFarBackIsFoundOnlyWhenAskedFor(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.jsonl")
	writeTo(t, path, jsonl(t, append(append([]fields{userAt(0, "yes")}, steps(20)...), saidAt(8, "Shall I tag it?"), endedAt(9))...))
	r := newReader(1000, farBytes)
	assert.Empty(t, turnIn(t, r, path, Look{}).Typed)
	assert.Equal(t, []agents.Text{{Text: "yes", At: base}}, turnIn(t, r, path, Look{Typed: true}).Typed)
	assert.Equal(t, "yes", turnIn(t, r, path, Look{}).LastTyped().Text, "a wider look is kept")
}

func TestReader_MissingLogHasNoTurn(t *testing.T) {
	r := newReader(nearBytes, farBytes)
	assert.Equal(t, agents.None, turnIn(t, r, filepath.Join(t.TempDir(), "none.jsonl"), Look{}).State)
	assert.Equal(t, agents.None, turnIn(t, r, "", Look{}).State)
	_, err := r.Turn(t.TempDir(), Look{})
	assert.Error(t, err)
}

func TestReader_UnusedLogIsLetGo(t *testing.T) {
	dir := t.TempDir()
	used, unused := filepath.Join(dir, "used.jsonl"), filepath.Join(dir, "unused.jsonl")
	writeTo(t, used, jsonl(t, userAt(0, "go")))
	writeTo(t, unused, jsonl(t, userAt(0, "go")))
	synctest.Test(t, func(t *testing.T) {
		r := newReader(nearBytes, farBytes)
		turnIn(t, r, unused, Look{})
		turnIn(t, r, used, Look{})
		time.Sleep(keepFor)
		turnIn(t, r, used, Look{})
		assert.Len(t, r.logs, 2)
		time.Sleep(time.Second)
		turnIn(t, r, used, Look{})
		assert.Len(t, r.logs, 1)
		assert.Contains(t, r.logs, used)
	})
}

func TestReader_ConcurrentReadsOfAGrowingLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.jsonl")
	writeTo(t, path, jsonl(t, userAt(0, "go")))
	r := newReader(1000, 2000)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 50 {
				got, err := r.Turn(path, Look{Typed: true})
				if assert.NoError(t, err) {
					assert.Equal(t, agents.Running, got.State)
					assert.Equal(t, "go", got.LastTyped().Text)
				}
			}
		})
	}
	for i := range 50 {
		appendTo(t, path, jsonl(t, saidAt(1+float64(i), strings.Repeat("x", 200))))
	}
	wg.Wait()
	assert.InDelta(t, base+50, turnIn(t, r, path, Look{}).SaidAt, 0.001)
}
