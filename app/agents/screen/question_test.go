package screen

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/umputun/agterm-hub/app/agents/screen/internal/screens"
)

func TestAgent_Asked(t *testing.T) {
	edit, plan, menu, agy, codex := screens.Get("edit"), screens.Get("plan"), screens.Get("menu"), screens.Get("agy"), screens.Get("codex")
	cut := screens.Get("cut_tool")
	const toEdit = "Do you want to make this edit to a.txt?"
	for _, tt := range []struct {
		name   string
		agent  Agent
		screen string
		want   string
	}{
		{"an edit", Claude, edit, toEdit},
		{"a plan", Claude, plan, planAsks},
		{"a cut tool", Claude, cut, permissionAsks},
		{"agy", Agy, agy, "Tea or coffee?"},
		{"agy over two rows", Agy, replaced(t, agy, "Tea or coffee?\n\n>", "Tea or\n  coffee?\n\n>"), "Tea or coffee?"},
		{"an edit of codex", Codex, screens.Get("codex_edit"), "Would you like to make the following edits?"},
		{"a command that ends as a question", Codex, replaced(t, codex, "touch made.txt\n", "curl 'http://example.com/a?'\n"), codexRuns},
		{"over two rows", Claude, replaced(t, edit, "edit to a.txt?", "edit to\n a.txt?"), toEdit},
		{"an address in it", Claude, replaced(t, edit, "a.txt?", "a?b=1?"), "Do you want to make this edit to a?b=1?"},
		{"a menu", Claude, menu, "Do you want to turn on auto mode?"},
		{"a menu with its second row marked", Claude, replaced(t, menu, "❯ Yes\n   No", "  Yes\n ❯ No"), "Do you want to turn on auto mode?"},
		{"input to a terminal", Codex, replaced(t, codex, codexRuns, "Would you like to send input to terminal 3?"), "Would you like to send input to terminal 3?"},
		{"network access", Codex, replaced(t, codex, codexRuns, `Do you want to approve network access to "example.com"?`), `Do you want to approve network access to "example.com"?`},
		{"a question in a command of codex", Codex, replaced(t, codex, "touch made.txt\n", "echo '\n  Do you want to go?\n'\n"), codexRuns},
		{"the second row marked", Claude, replaced(t, plan, "❯ 1. Yes, and use auto mode", "  1. Would you like to go?", "  2.", "❯ 2."), planAsks},

		{"no end", Claude, replaced(t, edit, "a.txt?\n", "a.txt\n"), ""},
		{"words of a session", Claude, "Is it ready?\n\n❯ Yes\n  No\n\nenter to confirm · esc to cancel", ""},
		{"boxes to tick", Claude, screens.Toppings{}.Screen(), ""},
		{"words over the dialog", Claude, "Do you want to merge?\n" + screens.Review("Large", "Basil"), ""},
		{"a command of a cut prompt", Claude, replaced(t, cut, "   │ one", "Do you want to go?", " Do you want to proceed?\n", ""), ""},
		{"a question of agy on another screen", Claude, agy, ""},
		{"words over another question of codex", Codex, replaced(t, codex, codexRuns, "Would you like to publish the package now?\n\n  Implement this plan?"), ""},
		{"an empty menu row", Claude, "Do you want to go?\n❯ \n\nenter to confirm · esc to cancel", ""},
		{"an older question of agy", Agy, strings.Replace(agy, "Question 1/1: Tea or coffee?\n", "Question 1/1: Tea or coffee?\n\n Allow this command?\n", 1), ""},
		{"words over a question of another shape", Claude, "Do you want to merge?\n\n" + replaced(t, edit, toEdit, "Is this edit to a.txt fine?"), ""},
	} {
		t.Run(tt.name, func(t *testing.T) { assert.Equal(t, tt.want, tt.agent.asked(view(tt.screen))) })
	}
}

func TestTurn_LoggedOnTakesTheLongestQuestion(t *testing.T) {
	const short, long = "Pick a size", "It is for the team. Pick a size"
	for _, texts := range [][]string{{short, long}, {long, short}} {
		turn := Turn{Questions: []Question{{Text: texts[0]}, {Text: texts[1]}}}
		assert.Equal(t, long, turn.loggedOn(view(strings.ReplaceAll(screens.Get("size"), short, long))))
		assert.Equal(t, short, turn.loggedOn(view(screens.Get("size"))))
	}
}

func TestTurn_LoggedOn(t *testing.T) {
	size := screens.Get("size")
	top := from(t, size, "  ❯ 1. Small")
	one := Turn{Questions: []Question{sizeAsked}}
	assert.Equal(t, "Pick a size", one.loggedOn(view(top)), "taller than its pane")
	assert.Empty(t, Turn{Questions: []Question{sizeAsked, toppingsAsked}}.loggedOn(view(top)))
	assert.Empty(t, one.loggedOn(view(screens.Fruit())))
	assert.Empty(t, one.loggedOn(view(screens.Get("cut_tool"))))
	assert.Empty(t, Turn{}.loggedOn(view(top)))
}

func TestTurn_CallOn(t *testing.T) {
	plan, helper, shell := Call{ID: "p", About: "It wrote a plan.", Asks: planAsks}, Call{ID: "a", About: "A helper asks this."}, Call{ID: "b", Command: "make"}
	on := func(calls ...Call) Turn { return Turn{Calls: calls} }
	assert.Equal(t, "It wrote a plan.", on(plan).callOn(planAsks))
	assert.Empty(t, on(plan).callOn(permissionAsks))
	assert.Equal(t, "A helper asks this.", on(helper).callOn(permissionAsks))
	assert.Empty(t, on(shell).callOn(permissionAsks))
	assert.Empty(t, on(shell, helper).callOn(permissionAsks))
	asks := on(helper)
	asks.AskID = "q"
	assert.Empty(t, asks.callOn(""), "the last step of a question is of no other call")
}
