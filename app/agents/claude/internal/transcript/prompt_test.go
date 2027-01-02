package transcript

import (
	"encoding/json"
	"maps"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func parsed(t *testing.T, f fields) *row {
	t.Helper()
	data, err := json.Marshal(f)
	require.NoError(t, err)
	var r row
	require.True(t, decode(data, &r))
	return &r
}

func TestMarks_Prompt(t *testing.T) {
	user, forward := testLabels.User, testLabels.Forward[0]
	with := func(f, more fields) fields { maps.Copy(f, more); return f }
	image, report := fields{"type": "image"}, fields{"isMeta": true, "promptSource": "system"}
	tests := []struct {
		name string
		row  fields
		want prompt
	}{
		{"typed", userAt(0, "fix it"), prompt{starts: true, text: "fix it", typed: true}},
		{"with a reminder", userAt(0, "keep <system-reminder>drop</system-reminder>this"), prompt{starts: true, text: "keep this", typed: true}},
		{"a reminder alone", userAt(0, "<system-reminder>drop</system-reminder>"), prompt{}},
		{"with a picture", userAt(0, []any{textBlock("see this"), image, textBlock("and that")}), prompt{starts: true, text: "see this and that", typed: true}},
		{"a skill that was loaded", userAt(0, []any{textBlock("Base directory")}), prompt{}},
		{"a result", userAt(0, []any{fields{"type": "tool_result", "tool_use_id": "a"}, textBlock("x")}), prompt{}},
		{"a built-in command", userAt(0, "<command-name>/model</command-name>\n<command-message>model</command-message>"), prompt{}},
		{"what a built-in command printed", userAt(0, "<local-command-stdout>Set model</local-command-stdout>"), prompt{}},
		{"a skill", userAt(0, "<command-message>commit</command-message>"), prompt{starts: true, text: "<command-message>commit</command-message>", typed: true}},
		{"a shell command", userAt(0, "<bash-input>git status</bash-input>"), prompt{starts: true, text: "<bash-input>git status</bash-input>"}},
		{"an interrupt", userAt(0, "[Request interrupted by user]"), prompt{}},
		{"an interrupt in blocks", userAt(0, []any{textBlock("[Request interrupted by user]"), image}), prompt{}},
		{"a notification", userAt(0, "<task-notification>done</task-notification>"), prompt{starts: true}},
		{"a report of an agent", with(userAt(0, "the report"), report), prompt{starts: true}},
		{"the body of a skill", with(userAt(0, "text"), fields{"isMeta": true}), prompt{}},
		{"a summary", with(with(userAt(0, "text"), report), fields{"isCompactSummary": true}), prompt{}},
		{"a note about a message", with(userAt(0, "text"), fields{"queueTranscriptOnly": true}), prompt{}},
		{"a meta row of no user", rowAt(0, "system", report), prompt{}},
		{"what Claude said", saidAt(0, "text"), prompt{}},

		{"typed during a turn", queuedAt(0, "human", " go on "), prompt{text: "go on", typed: true}},
		{"typed during a turn with a picture", queuedAt(0, "human", []any{textBlock("go on"), image, textBlock("there")}), prompt{text: "go on\nthere", typed: true}},
		{"from a peer during a turn", queuedAt(0, "peer", "← more"), prompt{text: "← more"}},
		{"from nobody during a turn", queuedAt(0, "system", "go on"), prompt{}},
		{"a notification during a turn", rowAt(0, "attachment", fields{"attachment": fields{"type": "queued_command", "commandMode": "task-notification",
			"origin": fields{"kind": "human"}, "prompt": "go on"}}), prompt{}},

		{"mail of a peer", userAt(0, wokenBy("← it is done")), prompt{starts: true, text: "← it is done"}},
		{"another hook", userAt(0, wokenBy("run the tests")), prompt{starts: true}},
		{"from the page", userAt(0, wokenBy("← done\n\n"+user+" drop it\n\n"+user+" fix it\n\n"+testLabels.Brief+"\n> with care")),
			prompt{starts: true, text: "fix it", typed: true, page: true}},
		{"passed on", userAt(0, wokenBy("← done\n\n"+forward+"> shorten it\n> "+user+" yes")), prompt{starts: true, text: "shorten it\n" + user + " yes", page: true}},
		{"from the page during a turn", attachedAt(0, "a note", user+" use blue\n\nand keep the border"), prompt{text: "use blue\n\nand keep the border", typed: true, page: true}},
		{"an answer before one passed on", attachedAt(0, user+" yes\n\n"+forward+"> shorten it"), prompt{text: "shorten it", typed: true, page: true}},
		{"an answer after one passed on", attachedAt(0, forward+"> shorten it\n\n"+user+" yes"), prompt{text: "yes", typed: true, page: true}},
		{"one passed on in an earlier wording", attachedAt(0, testLabels.Forward[1]+" It is a remark.\n> shorten it"), prompt{text: "shorten it", page: true}},
		{"the newest in either wording", attachedAt(0, testLabels.Forward[1]+"\n> old\n\n"+testLabels.Forward[0]+"> new"), prompt{text: "new", page: true}},
		{"other mail after one passed on", attachedAt(0, forward+"> shorten it\n\nhub: go\n\n"+testLabels.Brief+"\n> more"), prompt{text: "shorten it", page: true}},
		{"mail of a peer during a turn", attachedAt(0, "← done"), prompt{}},
		{"a note that quotes the page", attachedAt(0, "a note that quotes "+user+" x"), prompt{}},
	}
	m := newMarks(testLabels, nil)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { assert.Equal(t, tt.want, m.prompt(parsed(t, tt.row))) })
	}
}

func TestMarks_LineOfAnotherSessionIsNotTyped(t *testing.T) {
	paste := func(text string) string {
		return "<pasted_content id=\"a1\">\n" + text + "\n</pasted_content id=\"a1\">"
	}
	m := newMarks(testLabels, nil)
	for text, typed := range map[string]bool{
		"From\u00a0app:\u00a0merged": false, "From another agent session: merged": false, "From app: merged": true,
		paste("From\u00a0app:\u00a0merged"): false, paste("From app: merged"): true, paste("From\u00a0app:\u00a0merged") + "\nis it done?": true,
	} {
		for _, f := range []fields{userAt(0, text), queuedAt(0, "human", text)} {
			got := m.prompt(parsed(t, f))
			assert.Equal(t, []any{text, typed}, []any{got.text, got.typed}, f["type"])
		}
	}
}

func TestMarks_WithoutLabelsNothingIsFromTheHub(t *testing.T) {
	m := newMarks(Labels{}, nil)
	assert.Equal(t, prompt{starts: true}, m.prompt(parsed(t, userAt(0, wokenBy("fix it")))))
	assert.Equal(t, prompt{}, m.prompt(parsed(t, attachedAt(0, "fix it"))))
	some, all := m.notices(wokenBy("fix it"))
	assert.Equal(t, []bool{false, false}, []bool{some, all})
	assert.False(t, m.work(parsed(t, attachedAt(0, "fix it")), prompt{}))
}

func TestMarks_Work(t *testing.T) {
	told := "<task-notification>done</task-notification>"
	attach := func(kind string, prompt any) fields {
		return rowAt(0, "attachment", fields{"attachment": fields{"type": kind, "commandMode": "task-notification", "prompt": prompt}})
	}
	m := newMarks(testLabels, nil)
	for name, tt := range map[string]struct {
		row  fields
		want bool
	}{
		"the end of background work":         {attach("queued_command", told), true},
		"the same in blocks":                 {attach("queued_command", []any{textBlock("hi"), textBlock("\n" + told)}), true},
		"another attachment":                 {attach("file", told), false},
		"printed by a command":               {userAt(0, []any{fields{"type": "tool_result", "content": told, "text": told}}), false},
		"queued":                             {rowAt(0, "queue-operation", fields{"content": told}), false},
		"a note of the server":               {attachedAt(0, testLabels.Notice+" a task began"), false},
		"another hook":                       {attachedAt(0, "remember the tests"), false},
		"a peer":                             {attachedAt(0, "← two findings"), true},
		"a peer after a note":                {attachedAt(0, testLabels.Notice+" x\n\n→ two findings"), true},
		"a broadcast":                        {attachedAt(0, "one.claude → all: who owns the schema"), true},
		"a job of the hub":                   {attachedAt(0, "hub: finish it"), true},
		"a question of the supervisor":       {attachedAt(0, "The supervisor asks: how far?"), true},
		"a text of the user from the page":   {attachedAt(0, testLabels.User+" go on"), true},
		"a content that is no list of texts": {rowAt(0, "attachment", fields{"attachment": fields{"type": "x", "content": []any{1, fields{}}}}), false},
	} {
		t.Run(name, func(t *testing.T) {
			r := parsed(t, tt.row)
			assert.Equal(t, tt.want, m.work(r, m.prompt(r)))
		})
	}
}

func TestStripNoise(t *testing.T) {
	for text, want := range map[string]string{
		"keep <system-reminder>drop this</system-reminder> and this": "keep  and this",
		"a<local-command-caveat>b</local-command-caveat>":            "a",
		"keep <system-reminder>runs off the end":                     "keep",
	} {
		assert.Equal(t, want, stripNoise(text))
	}
}
