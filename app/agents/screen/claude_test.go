package screen

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/umputun/agterm-hub/app/agents/screen/internal/screens"
)

func TestView_TimeLeft(t *testing.T) {
	cut := screens.Get("cut")
	for _, tt := range []struct {
		name, screen string
		want         time.Duration
		counts       bool
	}{
		{"minutes", cut, 106 * time.Second, true},
		{"wrapped elsewhere", replaced(t, cut, "in 1:46, to avoid", "in\n 1:43, to avoid"), 103 * time.Second, true},
		{"spelled out", replaced(t, cut, "1:46", "1m 0s"), time.Minute, true},
		{"seconds", replaced(t, cut, "1:46", "58s"), 58 * time.Second, true},
		{"none", screens.Get("wrapped"), 0, false},
		{"over an older question", cut + "\n Do you want to go?\n", 0, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, counts := view(tt.screen).timeLeft()
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.counts, counts)
		})
	}
}

func TestView_Uncounted(t *testing.T) {
	cut := screens.Get("cut")
	got := view(cut).uncounted()
	assert.Contains(t, got, " "+warning+"\n\n Do you want to proceed?")
	assert.Equal(t, got, view(replaced(t, cut, "1:46", "0:05")).uncounted())
	quoted := view(replaced(t, screens.Get("wrapped"), " │ python3", " ⚠ Claude Code will automatically block this request in 1:46, to avoid holding up an\n unattended session\n\n Do you want to proceed?\n │ python3"))
	assert.Equal(t, quoted, quoted.uncounted())
}

func TestView_Dialog(t *testing.T) {
	plan := screens.Get("whole_plan")
	got, whole := view(plan).dialog()
	assert.True(t, whole)
	assert.True(t, strings.HasPrefix(string(got), screens.Rule(100)+"\n Ready to code?"))

	tall := view(from(t, plan, " Ready to code?"))
	got, whole = tall.dialog()
	assert.False(t, whole)
	assert.Equal(t, tall, got)

	_, whole = view("no dialog").dialog()
	assert.False(t, whole)
}

func TestAgent_Waiting(t *testing.T) {
	screen := view("\n⏺ Running 4 commands\n" + screens.Get("cut"))
	assert.Equal(t, view(strings.Trim(string(screen), "\n")), Codex.waiting(screen))
	assert.NotContains(t, Claude.waiting(screen), "1:46")
	assert.NotContains(t, Claude.waiting("⏺ Running\n"+view(screens.Get("edit"))), "Running")
}

func TestMenuCard_KeepsTheSignsInItsWords(t *testing.T) {
	rule := screens.Rule(60)
	assert.Equal(t, &Card{Ask: "Title", Parts: []CardPart{{"text", "", "uses a │ b"}, {"text", "", "Claude says: says x │ y"}}},
		menuCard([]string{rule, "", " Title", "", " uses a │ b", "", " │ says x │ y"}))
	x := strings.Repeat("x", 55)
	assert.Equal(t, &Card{Ask: "Title", Parts: []CardPart{{"text", "", "Claude says: " + x}, {"text", "", "Next row"}}},
		menuCard([]string{rule, " Title", " │ " + x, " Next row"}))
}

func TestUnwrapped_KeepsRowsThatOnlyLookCut(t *testing.T) {
	for _, rows := range [][]string{{" ◉ Code Editor - Insiders (full access) with xx", " ◉ Notes (full access)"}, {"  Allow access to these applications on your Mac:x", "    Notes"}} {
		assert.Equal(t, rows, unwrapped(rows, 51))
	}
	assert.Equal(t, []string{" one two three"}, unwrapped([]string{" one two", " three"}, 12))
}
