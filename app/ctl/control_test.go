package ctl

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/jessevdk/go-flags"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/board"
)

func TestParseControl(t *testing.T) {
	tests := []struct {
		line string
		want Controlling
		err  string
	}{
		{"tasks", Controlling{Name: "tasks", Front: true}, ""},
		{"task 12", Controlling{Name: "task", Tasks: []int64{12}, Front: true}, ""},
		{"snooze 12 13 --for 4h", Controlling{Name: "snooze", Tasks: []int64{12, 13}, For: "4h", Front: true}, ""},
		{"task 012", Controlling{Name: "task", Tasks: []int64{12}, Front: true}, ""},
		{"stop 012 08", Controlling{Name: "stop", Tasks: []int64{12, 8}, Front: true}, ""},
		{"stop 12 13", Controlling{Name: "stop", Tasks: []int64{12, 13}, Front: true}, ""},
		{"show --no-front 12", Controlling{Name: "show", Tasks: []int64{12}}, ""},
		{"stop", Controlling{}, "the required argument `TASK (at least 1 argument)` was not provided"},
		{"stop all", Controlling{}, "all is no number of a task"},
		{"task 12 13", Controlling{}, "task does not take 13"},
		{"answer 12 --question 481", Controlling{}, "the text is missing, which is always the last argument"},
		{"answer --question 481 12", Controlling{}, "the text is missing, which is always the last argument"},
		{"snooze 12", Controlling{}, "the required flag `--for' was not specified"},
		{"snooze 12 --for 3h", Controlling{}, "Invalid value `3h' for option `--for'. Allowed values are: 1h, 4h, 8h, 1d, 2d or 1w"},
	}
	for _, tt := range tests {
		got, err := ParseControl(strings.Fields(tt.line))
		if tt.err != "" {
			require.EqualError(t, err, tt.err, tt.line)
			continue
		}
		require.NoError(t, err, tt.line)
		assert.Equal(t, tt.want, got, tt.line)
	}
}

func TestParseControl_ATextIsTheLastArgumentWhateverItLooksLike(t *testing.T) {
	for _, text := range []string{"fix it", "-x", "--help", "--title=b", "--", "TEXT", ""} {
		got, err := ParseControl([]string{"send", "12", text})
		require.NoError(t, err, text)
		assert.Equal(t, Controlling{Name: "send", Tasks: []int64{12}, Front: true, New: board.NewTask{Text: text}}, got)

		got, err = ParseControl([]string{"answer", "12", "--question", "481", text})
		require.NoError(t, err, text)
		assert.Equal(t, Controlling{Name: "answer", Tasks: []int64{12}, Front: true, Question: 481, New: board.NewTask{Text: text}}, got)

		want := Controlling{Name: "new", Front: true, New: board.NewTask{Project: "../app", Title: "a", Text: text}}
		got, err = ParseControl([]string{"new", "--project", "../app", "--title", "a", text})
		require.NoError(t, err, text)
		assert.Equal(t, want, got)
		want.New.Project = "/home/user/app"
		got, err = ParseControl(got.From("/home/user/site", nil))
		require.NoError(t, err, text)
		assert.Equal(t, want, got)
	}
	for _, args := range [][]string{{"send", "--help"}, {"new", "--help"}} {
		_, err := ParseControl(args)
		var help *flags.Error
		require.ErrorAs(t, err, &help)
		assert.Equal(t, flags.ErrHelp, help.Type)
	}
	for _, args := range [][]string{{"send", "12"}, {"answer", "12", "yes"}, {"answer", "12", "--question", "481"}, {"answer", "12", "--question", "x", "yes"}, {"send", "12", "13", "fix it"}, {"new", "--title", "a", "fix it"}, {"new", "--project", "/p", "--title", "a"}} {
		_, err := ParseControl(args)
		require.Error(t, err, "%v", args)
	}
}

func TestParseControl_EachCommandIsInTheDocsAndTheSkill(t *testing.T) {
	_, err := ParseControl([]string{"--help"})
	var help *flags.Error
	require.ErrorAs(t, err, &help)
	_, list, found := strings.Cut(help.Message, "Available commands:\n")
	require.True(t, found)
	names := regexp.MustCompile(`(?m)^ +([a-z]+) `).FindAllStringSubmatch(list, -1)
	require.NotEmpty(t, names)
	for _, page := range []string{"../../docs/commands.md", "../setup/files/SKILL.md"} {
		text, err := os.ReadFile(page)
		require.NoError(t, err)
		for _, name := range names {
			assert.Regexp(t, `ctl `+name[1]+`\b`, string(text), page)
		}
	}
}
