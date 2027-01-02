package transcript

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
)

func newTail(t *testing.T) *tail {
	t.Helper()
	return &tail{path: filepath.Join(t.TempDir(), "log.jsonl"), marks: newMarks(testLabels, testReported)}
}

func (t *tail) turn(tb testing.TB, limit, held int64) agents.Turn {
	tb.Helper()
	events, cut, err := t.read(limit, held)
	require.NoError(tb, err)
	return turnOf(withoutNotices(events), cut, nil)
}

func TestTail_HalfWrittenLineIsReadAgain(t *testing.T) {
	log := newTail(t)
	appendTo(t, log.path, jsonl(t, userAt(0, "fix it")))
	line := jsonl(t, saidAt(1, "Looking for it."))
	appendTo(t, log.path, line[:30])
	assert.Empty(t, log.turn(t, nearBytes, farBytes).Said)
	appendTo(t, log.path, line[30:len(line)-1])
	for range 2 {
		assert.Equal(t, "Looking for it.", log.turn(t, nearBytes, farBytes).Said)
		assert.Len(t, log.events, 1)
	}
	appendTo(t, log.path, "\n"+jsonl(t, endedAt(2)))
	got := log.turn(t, nearBytes, farBytes)
	assert.Equal(t, []any{agents.Ended, "Looking for it."}, []any{got.State, got.Said})
	assert.Len(t, log.events, 3)
}

func TestTail_ReplacedLogIsReadAnew(t *testing.T) {
	first := userAt(0, "fix it")
	for name, tt := range map[string]struct {
		rows []fields
		want string
	}{
		"longer":  {[]fields{first, saidAt(1, "Found something else, and it takes longer to say."), endedAt(2)}, "Found something else, and it takes longer to say."},
		"shorter": {[]fields{first, saidAt(1, "No."), endedAt(2)}, "No."},
	} {
		t.Run(name, func(t *testing.T) {
			log := newTail(t)
			writeTo(t, log.path, jsonl(t, first, saidAt(1, "Looking."), saidAt(1, strings.Repeat("x", 600))))
			log.turn(t, nearBytes, farBytes)
			writeTo(t, log.path, jsonl(t, tt.rows...))
			got := log.turn(t, nearBytes, farBytes)
			assert.Equal(t, []any{agents.Ended, tt.want}, []any{got.State, got.Said})
			assert.Len(t, log.events, 3)
		})
	}
}

func TestTail_EmptiedLogIsReadAnew(t *testing.T) {
	log := newTail(t)
	writeTo(t, log.path, jsonl(t, userAt(0, "fix it"), saidAt(1, "Looking.")))
	log.turn(t, nearBytes, farBytes)
	writeTo(t, log.path, "")
	assert.Equal(t, agents.None, log.turn(t, nearBytes, farBytes).State)
	writeTo(t, log.path, jsonl(t, userAt(3, "and this"), saidAt(4, "Done."), endedAt(5)))
	assert.Equal(t, "and this", log.turn(t, nearBytes, farBytes).LastTyped().Text)
	assert.Len(t, log.events, 3)
}

func TestTail_WhatIsTooFarBackIsLetGo(t *testing.T) {
	log := newTail(t)
	rows := append([]fields{userAt(0, "fix it"), rowAt(0, "pr-link", fields{"prUrl": "https://example.com/owner/app/pull/5"})}, steps(50)...)
	writeTo(t, log.path, jsonl(t, rows...))
	log.turn(t, farBytes, farBytes)
	assert.Len(t, log.events, 52)
	log.turn(t, 300, 3000)
	assert.Less(t, len(log.events), 10)
	assert.Equal(t, []string{"https://example.com/owner/app/pull/5"}, log.links())
	assert.Equal(t, "fix it", log.turn(t, farBytes, farBytes).LastTyped().Text)
}

func TestTail_LogAsLongAsTheTailKeepsItsFirstRow(t *testing.T) {
	log := newTail(t)
	text := jsonl(t, userAt(0, "fix it"), saidAt(1, "Looking."))
	writeTo(t, log.path, text)
	events, cut, err := log.read(int64(len(text)), int64(len(text)))
	require.NoError(t, err)
	assert.False(t, cut)
	assert.Len(t, events, 2)

	events, cut, err = log.read(int64(len(text))-1, farBytes)
	require.NoError(t, err)
	assert.True(t, cut)
	assert.Len(t, events, 1)
}

func TestTail_CutLogIsKnownFromTheFirstTimeInIt(t *testing.T) {
	rows := []fields{userAt(0, "fix it"), saidAt(1, strings.Repeat("x", 500)), rowAt(20, "mode", nil), saidAt(30, "Looking."), endedAt(40)}
	for first, want := range map[int]float64{2: base + 20, 3: base + 30} {
		log := newTail(t)
		writeTo(t, log.path, jsonl(t, rows...))
		got := log.turn(t, int64(len(jsonl(t, rows[first:]...)))+5, farBytes)
		assert.InDelta(t, want, got.Since, 0.001)
	}
}

func TestTail_LinksOfPRs(t *testing.T) {
	log := newTail(t)
	link := func(url any) fields { return rowAt(1, "pr-link", fields{"prUrl": url}) }
	writeTo(t, log.path, jsonl(t, link("https://github.com/owner/app/pull/9"), link("https://github.com/owner/app/pull/9#note"),
		link("https://github.com/owner/app/pull/10"), link(7), saidAt(2, "https://github.com/owner/app/pull/11")))
	log.turn(t, nearBytes, farBytes)
	assert.Equal(t, []string{"https://github.com/owner/app/pull/10", "https://github.com/owner/app/pull/9"}, log.links())
}

func TestTail_LinesThatAreNoObjectAreLeftOut(t *testing.T) {
	log := newTail(t)
	writeTo(t, log.path, "[1]\n\n{broken\n\"x\"\n"+jsonl(t, userAt(0, "fix it")))
	assert.Equal(t, agents.Running, log.turn(t, nearBytes, farBytes).State)
	assert.Len(t, log.events, 1)
}
