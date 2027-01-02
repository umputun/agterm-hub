package history

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/umputun/agterm-hub/app/store"
)

func TestNewestEvents(t *testing.T) {
	const now = 10 * eventsSeconds
	line := func(id int64, at float64, kind, stage, text string) store.Entry {
		return store.Entry{ID: id, Created: at, Kind: kind, Context: stage, Text: text}
	}
	tasks := []store.Task{{ID: 1, Seen: 100}, {ID: 2}}
	got := NewestEvents(tasks, map[int64][]store.Entry{
		1: {line(1, now-eventsSeconds-60, store.KindText, "", "fix it"), line(9, now-1, store.KindResult, "", "fixed")},
		2: {line(2, now-90, store.KindText, "", "and this"), line(3, now-80, store.KindStage, "planning", "reads"), line(4, now-70, store.KindSaid, "", "hm"),
			line(5, now-60, store.KindNeed, "[]", "Red?\n"+strings.Repeat("x", 1500)), line(6, now-50, store.KindResult, store.StageMoved, "another one has it")},
	}, now)
	assert.Equal(t, []Event{
		{ID: 2, Task: 2, Kind: "start", At: now - 90},
		{ID: 5, Task: 2, Kind: store.KindNeed, At: now - 60, Text: "Red? …", New: true},
		{ID: 6, Task: 2, Kind: store.StageMoved, At: now - 50, Text: "another one has it", New: true},
		{ID: 9, Task: 1, Kind: store.KindResult, At: now - 1, Text: "fixed"},
	}, got)
}

// a session that corrected its result had two lines of a completed task, while the counter over them said one
func TestNewestEvents_ACorrectedResultShowsOnce(t *testing.T) {
	const now = 10 * eventsSeconds
	for _, tt := range []struct {
		name    string
		between []store.Entry
		want    []int64
	}{
		{"nothing in between", nil, []int64{1, 9}},
		{"only what comes with the first one", []store.Entry{{Kind: store.KindDone}, {Kind: store.KindSaid}, {Kind: store.KindTurn}}, []int64{1, 9}},
		{"a text of the user", []store.Entry{{Kind: store.KindDone}, {Author: store.AuthorUser, Kind: store.KindText}}, []int64{1, 2, 9}},
		{"a stage", []store.Entry{{Kind: store.KindStage}}, []int64{1, 2, 9}},
		{"a question", []store.Entry{{Kind: store.KindNeed}}, []int64{1, 2, 3, 9}},
		{"a new session", []store.Entry{{Kind: store.KindRenewed}}, []int64{1, 2, 9}},
		{"a dialog that autopilot answered", []store.Entry{{Kind: store.KindPilot, State: store.StateSettled}}, []int64{1, 2, 9}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			lines := append(make([]store.Entry, 0, len(tt.between)+3), store.Entry{ID: 1, Kind: store.KindText}, store.Entry{ID: 2, Kind: store.KindResult})
			for i, e := range tt.between {
				e.ID = int64(3 + i)
				lines = append(lines, e)
			}
			lines = append(lines, store.Entry{ID: 9, Kind: store.KindResult})
			for i := range lines {
				lines[i].Created = now - 60 + float64(lines[i].ID)
			}
			events := NewestEvents([]store.Task{{ID: 1}}, map[int64][]store.Entry{1: lines}, now)
			got := make([]int64, 0, len(events))
			for _, e := range events {
				got = append(got, e.ID)
			}
			assert.Equal(t, tt.want, got)
		})
	}
}
