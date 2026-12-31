package transcript

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func eventsOf(t *testing.T, rows ...fields) []event {
	t.Helper()
	m := newMarks(testLabels, testReported)
	res := []event{}
	for i, f := range rows {
		if e, says := m.event(parsed(t, f), int64(i)); says {
			res = append(res, e)
		}
	}
	return res
}

func offsets(events []event) []int64 {
	res := make([]int64, 0, len(events))
	for _, e := range events {
		res = append(res, e.off)
	}
	return res
}

func TestMarks_EventOfARowThatSaysNothing(t *testing.T) {
	m := newMarks(testLabels, testReported)
	_, says := m.event(parsed(t, fields{"type": "summary", "leafUuid": "x"}), 0)
	assert.False(t, says)
	got, says := m.event(parsed(t, rowAt(5, "mode", nil)), 7)
	assert.True(t, says)
	assert.Equal(t, event{off: 7, at: base + 5}, got)
}

func TestWithoutNotices(t *testing.T) {
	note := testLabels.Notice + " a task began"
	woken := userAt(10, wokenBy(note))
	run := func(command string) fields { return claudeAt(12, callBlock("t", "Bash", fields{"command": command})) }
	before := []fields{userAt(0, "go"), saidAt(1, "The review runs."), endedAt(2)}
	tests := []struct {
		name  string
		rows  []fields
		kept  []int64
		reply string
	}{
		{"a turn only a note started", []fields{woken, saidAt(11, "Noted."), endedAt(13)}, nil, "The review runs."},
		{"with two notes", []fields{userAt(10, wokenBy(note+"\n\n"+note)), saidAt(11, "Noted."), endedAt(13)}, nil, "The review runs."},
		{"with a look at a file", []fields{woken, run("git diff -- app/agterm-hub/main.go"), saidAt(12, "Noted."), endedAt(13)}, nil, "The review runs."},
		{"with a look at the history", []fields{woken, run("agterm-hub history"), endedAt(13)}, nil, "The review runs."},
		{"with another note during it", []fields{woken, attachedAt(11, note), saidAt(12, "Noted."), endedAt(13)}, nil, "The review runs."},
		{"still running, without its words", []fields{woken, saidAt(11, "Noted."), run("ls")}, []int64{3, 5}, "The review runs."},
		{"cut off", []fields{woken, saidAt(11, "Noted."), userAt(12, "[Request interrupted by user]")}, []int64{3, 5}, "The review runs."},
		{"asks at its end", []fields{woken, saidAt(11, "Shall I wait for it?"), endedAt(13)}, []int64{3, 4, 5}, "Shall I wait for it?"},
		{"with a text of the user", []fields{userAt(10, wokenBy(note+"\n\n"+testLabels.User+" fix it")), saidAt(11, "Done."), endedAt(13)}, []int64{3, 4, 5}, "Done."},
		{"with a peer later", []fields{woken, attachedAt(11, "← two findings"), saidAt(12, "Done."), endedAt(13)}, []int64{3, 4, 5, 6}, "Done."},
		{"with a report", []fields{woken, saidAt(11, "Done."), run("agterm-hub stage reviewing 'x'"), endedAt(13)}, []int64{3, 4, 5, 6}, "Done."},
		{"work after it", []fields{woken, saidAt(11, "Noted."), endedAt(12), userAt(13, "<task-notification>b</task-notification>"), saidAt(14, "It passed."), endedAt(15)},
			[]int64{6, 7, 8}, "It passed."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			all := eventsOf(t, append(append([]fields{}, before...), tt.rows...)...)
			got := withoutNotices(all)
			assert.Equal(t, append([]int64{0, 1, 2}, tt.kept...), offsets(got))
			assert.Equal(t, tt.reply, lastReply(got))
			assert.Len(t, all, len(before)+len(tt.rows))
		})
	}
}

func TestWithoutNotices_NoteDuringATurnTakesNothingAway(t *testing.T) {
	note := wokenBy(testLabels.Notice + " a task began")
	got := withoutNotices(eventsOf(t, userAt(0, "go"), saidAt(1, "Half way."), userAt(2, note), saidAt(3, "Done."), endedAt(4)))
	assert.Equal(t, []int64{0, 1, 2, 3, 4}, offsets(got))
}

func TestLastReply_OfATurnThatANewOneFollowedAtOnce(t *testing.T) {
	events := eventsOf(t, userAt(0, "one"), saidAt(1, "first"), saidAt(2, "done with one"), userAt(3, "two"), saidAt(4, "starting two"))
	require.Len(t, events, 5)
	assert.Equal(t, "done with one", lastReply(events))
}

// the text of an error became the last reply of its task
func TestLastReply_AnAPIErrorIsNone(t *testing.T) {
	failed := saidAt(3, "Login expired")
	failed["isApiErrorMessage"] = true
	call := claudeAt(4, callBlock("a", "Bash", fields{"command": "go test"}))
	for name, tt := range map[string]struct {
		rows []fields
		want string
	}{
		"another prompt after it":     {[]fields{userAt(2, "two"), failed, userAt(4, "again")}, "One is done"},
		"words before it":             {[]fields{userAt(2, "two"), saidAt(2, "I look"), failed, userAt(4, "again")}, "I look"},
		"a retry that ended silently": {[]fields{userAt(2, "two"), failed, call, resultAt(5, "a", false), endedAt(6)}, "One is done"},
		"a retry with words":          {[]fields{userAt(2, "two"), failed, call, resultAt(5, "a", false), saidAt(6, "Two is done"), endedAt(7)}, "Two is done"},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, lastReply(eventsOf(t, append([]fields{userAt(0, "one"), saidAt(1, "One is done"), endedAt(1)}, tt.rows...)...)))
		})
	}
}
