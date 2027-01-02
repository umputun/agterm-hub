package transcript

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDecode_ValueOfAnotherTypeLosesOnlyItself(t *testing.T) {
	for name, line := range map[string]string{
		"a text for a message":   `{"message":"odd","type":"user"}`,
		"a list for a flag":      `{"isMeta":[1],"type":"user"}`,
		"numbers in blocks":      `{"message":{"content":[1,{"type":7}]},"type":"user"}`,
		"an object for a time":   `{"timestamp":{"at":1},"input":3,"type":"user"}`,
		"a word that is no time": `{"timestamp":"soon","type":"user"}`,
	} {
		t.Run(name, func(t *testing.T) {
			var r row
			require.True(t, decode([]byte(line), &r))
			assert.Equal(t, "user", r.Type)
			assert.Zero(t, r.Timestamp)
		})
	}
	for _, line := range []string{"", " ", "[]", `{"type":"us`, "null"} {
		assert.False(t, decode([]byte(line), &row{}), line)
	}
}

func TestStamp(t *testing.T) {
	for text, want := range map[string]float64{`"2026-11-12T08:00:00Z"`: 1794470400, `"2026-11-12T08:00:00.123456Z"`: 1794470400.123456,
		`"2026-11-12T10:00:00+02:00"`: 1794470400, `12.5`: 12.5, `null`: 0} {
		var got stamp
		require.NoError(t, json.Unmarshal([]byte(text), &got))
		assert.InDelta(t, want, float64(got), 1e-6, text)
	}
}

func TestInput_CallKeepsACommandWholeAndCutsTheRest(t *testing.T) {
	long := strings.Repeat("ü", valueMax+1000)
	data, err := json.Marshal(fields{"command": long, "content": long, "edits": []any{fields{"old": long, "all": true}}})
	require.NoError(t, err)
	got := input(data).call("a", "Write")
	short := long[:2*valueMax]
	assert.Equal(t, map[string]any{"command": long, "content": short, "edits": []any{map[string]any{"old": short, "all": true}}}, got.Input)
	assert.Equal(t, long, got.command())

	assert.Len(t, input(data).call("a", toolAsk).Input["content"], len(long))
	assert.Equal(t, &call{ID: "a", Name: "x", Input: map[string]any{}}, input(nil).call("a", "x"))
}
