package screen

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/umputun/agterm-hub/app/agents/screen/internal/screens"
)

func keysOf(choices []choice) []string {
	if choices == nil {
		return nil
	}
	res := make([]string, 0, len(choices))
	for _, c := range choices {
		res = append(res, c.key)
	}
	return res
}

func TestView_Choices(t *testing.T) {
	trust, edit, plan, agy := screens.Get("trust"), screens.Get("edit"), screens.Get("plan"), screens.Get("agy")
	threeAndEsc, byArrows := []string{"1", "2", "3", esc}, []string{down, up, enter, esc}
	var ten strings.Builder
	ten.WriteString("❯ 1. a\n")
	for n := 2; n <= 10; n++ {
		fmt.Fprintf(&ten, "  %d. a\n", n)
	}
	narrow := "   ❯ Deny, and tell Claude what to do\n     differently\n     Allow for this session (1 app)\n\n enter to confirm · esc to cancel"

	for _, tt := range []struct {
		name   string
		screen string
		caret  int
		want   []string
	}{
		{"trust", trust, 1, []string{toMark, toMark, esc}},
		{"a menu with descriptions", screens.Get("described"), 1, byArrows},
		{"two rows of one name", replaced(t, trust, "Yes, I trust this folder", "No, exit"), 1, byArrows},
		{"a menu whose options wrap", screens.Rule(48) + "\n Claude wants to use Notes\n\n" + narrow, 3, byArrows},
		{"a menu whose width is out of sight", narrow, 3, byArrows},
		{"edit", edit, 1, threeAndEsc},
		{"a plan with a list in it", plan, 3, threeAndEsc},
		{"codex", screens.Get("codex"), 1, threeAndEsc},
		{"agy", agy, 0, threeAndEsc},
		{"the text field of agy", replaced(t, agy, "> 1", "  1", "  3. Write-in...\n", "> 3. Write-in...\n  Your answer:\n"), 2, nil},
		{"a row that became a field", replaced(t, edit, "❯ 1. Yes", "❯ 1. Yes, and tell Claude what to do next", "tab to amend · ", ""), 11, nil},
		{"the feedback field of a plan", replaced(t, plan, "❯ 1", "  1", "  3. Tell", "❯ 3. Tell"), 17, nil},
		{"the input box", screens.Get("composer"), 2, nil},
		{"the input box, caret at its mark", screens.Get("composer"), 0, nil},
		{"no way out is named", replaced(t, edit, "esc to cancel", ""), 1, nil},
		{"a menu that names no Enter", replaced(t, trust, "enter to confirm · ", ""), 1, nil},
		{"nothing", "", 0, nil},
		{"ten rows", ten.String() + "esc to cancel", 0, nil},
		{"boxes to tick", screens.Toppings{}.Screen(), 2, []string{"1", "2", "3", "4", right, esc}},
		{"the row under boxes", screens.Toppings{Single: true, Submit: true}.Screen(), 2, byArrows},
		{"a mark above the rows", "❯ 1. mine\nthen\n  1. a\n  2. b\nesc to cancel", 0, nil},
		{"numbers that skip one", "❯ 1. a\n  3. b\nesc to cancel", 0, nil},
	} {
		t.Run(tt.name, func(t *testing.T) { assert.Equal(t, tt.want, keysOf(view(tt.screen).choices(tt.caret))) })
	}

	got := view(edit).choices(1)
	assert.Equal(t, choice{"Yes, and switch to accept edits for this session (shift+tab)", "2"}, got[1])
	assert.Equal(t, choice{"Esc, cancel", esc}, got[3])
	assert.Equal(t, choice{"Esc, skip", esc}, view(agy).choices(0)[3])
}

func TestView_ChoicesLeaveOutNumbersOfADescription(t *testing.T) {
	screen := replaced(t, screens.Get("size"), "  ❯ 1. Small\n       Small", "    1. Delete the original\n       1. Keep a backup", "    2. Medium", "  ❯ 2. Medium")
	assert.Equal(t, []choice{{"Delete the original", "1"}, {"Medium", "2"}}, view(screen).choices(2)[:2])
}

func TestView_Marks(t *testing.T) {
	assert.Equal(t, "Allow foo > bar", view(" ❯ Allow foo > bar").markedRow())
	assert.Empty(t, view("no mark").markedRow())
	assert.Equal(t, view("   a\n   b > c"), view(" ❯ a\n   b > c").unmarked())
	assert.Equal(t, view("  Bash(x)\n   a ⏺ b"), view("⏺ Bash(x)\n   a ⏺ b").steady())
}

func TestView_Foot(t *testing.T) {
	assert.Contains(t, view(screens.Get("edit")).foot(), "esc to cancel")
	assert.Empty(t, view(screens.Get("composer")).foot())
	assert.NotEmpty(t, view("esc to interrupt · esc to cancel").foot())
	assert.Empty(t, view("Describe it").foot())
}
