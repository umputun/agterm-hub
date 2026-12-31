//go:build e2e

package e2e

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/forge/program"
	"github.com/umputun/agterm-hub/app/hooks"
)

const (
	sentSign  = "document.getElementById('said').textContent === 'Sent'"
	cutNotice = "Only the end of the command is known here, 42 more lines are hidden. Open the session to inspect it"
)

// recordedScreen is a made-up screen of the tests that read them, by its name.
func (h *hub) recordedScreen(name string) string {
	h.t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "app", "screen", "internal", "screens", "text", name+".txt"))
	require.NoError(h.t, err)
	return string(data)
}

// withoutCountdown is a screen without the warning that its prompt blocks itself, whose time left would have to go on.
func (h *hub) withoutCountdown(screen string) string {
	h.t.Helper()
	before, _, found := strings.Cut(screen, " ⚠ Claude Code will")
	_, after, over := strings.Cut(screen, " unattended session\n")
	require.True(h.t, found && over)
	return before + after
}

// waitsOver has a Claude wait with a prompt that only its screen tells of. The first key takes it away.
func (c *claude) waitsOver(screen, tool string, more ...row) {
	c.h.t.Helper()
	rows := []row{prompt("go"), calls("CALL1", tool, row{"command": "ls", "file_path": "a.txt"})}
	c.talk(append(rows, more...)...)
	c.h.onKeys(c.session, func(string) { c.shows(idleScreen, false) })
	c.shows(screen, true)
}

// runsBeside is a call that runs while a command waits, so that the log cannot say which one that is.
func runsBeside() row { return calls("CALL2", "Read", row{"file_path": "b.txt"}) }

// openAtPrompt is the page with the task open that waits for the user.
func (h *hub) openAtPrompt(looks ...look) *page {
	h.t.Helper()
	p := h.open(looks...)
	p.until("!document.getElementById('attention').hidden")
	p.press("Tab")
	p.until("document.querySelector('#ask form') !== null")
	return p
}

func TestCommand_ALongOneKeepsToTheCardWithItsAnswersInReach(t *testing.T) {
	h := newHub(t)
	h.trio()
	rows := make([]string, 80)
	for n := range rows {
		rows[n] = fmt.Sprintf(" │ row %d %s", n, strings.Repeat("x", n%2*300))
	}
	screen := strings.Replace(h.recordedScreen("wrapped"), " │ python3", strings.Join(rows, "\n")+"\n │ python3", 1)
	h.claude("S3").waitsOver(screen, "Bash", runsBeside())
	p := h.openAtPrompt()
	p.eval("document.querySelector('#ask .whole').open = true")
	for _, width := range []int{420, 1100} {
		p.size(width, 760)
		assert.Equal(t, []bool{true, true, true, true, true}, get[[]bool](p, `(() => {
  const c = document.querySelector('#ask .carded'), ask = document.getElementById('ask'), root = document.documentElement;
  return [root.scrollWidth <= root.clientWidth, ask.scrollWidth <= ask.clientWidth, c.scrollWidth <= c.clientWidth, c.scrollHeight > c.clientHeight, c.clientHeight <= innerHeight * .34 + 1];
})()`), width)
	}
}

func TestCommand_APickStaysWhileThePromptCountsDown(t *testing.T) {
	// each second drew another form without the pick, and its key was refused
	h := newHub(t)
	h.trio()
	c := h.claude("S3")
	c.waitsOver(h.recordedScreen("cut"), "Bash", runsBeside())
	p := h.openAtPrompt()
	p.press("Alt+Digit1")
	p.eval("window.form = document.querySelector('#ask form')")
	left := time.Until(c.blocks)
	p.untilHere("a second is gone", func() bool { return left-time.Until(c.blocks) > time.Second })
	p.rounds()
	p.quiet()
	assert.True(t, p.is("window.form === document.querySelector('#ask form')"))
	assert.Equal(t, "0", p.str("document.querySelector('#ask input:checked')?.value"))
	p.press("Enter")
	p.until(sentSign + " && document.getElementById('said').nextElementSibling?.id === 'send'")
	assert.Equal(t, []string{"1"}, h.typed("S3"))
}

func TestCommand_OneWithoutItsStartLeadsToItsSessionAlsoWhenTheCardChangesUnderThePress(t *testing.T) {
	h := newHub(t)
	h.trio()
	c := h.claude("S3")
	c.waitsOver(h.recordedScreen("cut"), "Bash", runsBeside())
	p := h.openAtPrompt()
	assert.Equal(t, cutNotice, p.text("#ask .cut"))
	assert.Contains(t, p.text("#ask .warning"), "Claude Code will automatically block this request")
	assert.True(t, p.is("((n) => n.scrollHeight <= n.clientHeight && n.clientHeight > 30)(document.querySelector('#ask .warning'))"), "nothing of the warning is cut off")
	p.press("Alt+Digit1")
	require.NoError(t, p.Locator("#ask .row >> text=Answer in its session").Hover())
	require.NoError(t, p.Mouse().Down())
	c.shows(strings.Replace(h.recordedScreen("cut"), " ↑ 42 more lines\n", "", 1), true)
	p.rounds()
	require.NoError(t, p.Mouse().Up())
	p.untilHere("its session is over the hub", func() bool { return h.panel() == idOf("S3") })
	p.until("!document.querySelector('#ask .cut')")
	assert.NotContains(t, p.text("#ask"), "Answer in its session")
	assert.Empty(t, h.typed("S3"))
}

func TestCommand_ALongOneSaysWhatItDoesAndOpensWithAPress(t *testing.T) {
	const does = "Deletes the docs folder <b>in app</b>, compares the open pull requests with the list of the last run, writes what changed to a file in the temporary folder, and posts nothing to any site while it does so."
	const first = "document.querySelector('#ask .does')?.textContent"
	h := newHub(t)
	h.trio()
	var lines []string
	for n := range 37 {
		lines = append(lines, fmt.Sprintf("echo %d <b>x</b>", n))
	}
	lines = append(lines, strings.Split(strings.Repeat("E\n", 10)+"python3 look.py", "\n")...)
	told := make(chan struct{})
	h.programs.answer("claude ", func(program.Command) ([]byte, error) {
		<-told
		return []byte(asJSON(row{"result": does})), nil
	})
	c := h.claude("S3")
	c.waitsOver(strings.Replace(h.withoutCountdown(h.recordedScreen("cut")), " │ E\n", strings.Repeat(" │ E\n", 10), 1), "Bash", runsBeside())
	p := h.openAtPrompt(look{width: 390})
	assert.Equal(t, cutNotice, p.text("#ask .cut"))
	assert.Equal(t, "The end of the command, 11 lines", p.text("#ask .whole summary"))

	c.hook(hooks.Permission, row{"tool_name": "Bash", "tool_input": row{"command": strings.Join(lines, "\n")}})
	p.until("document.querySelector('#ask .does.coming') !== null")
	assert.Equal(t, "The whole command, 48 lines", p.text("#ask .whole summary"))
	assert.Zero(t, p.count("#ask .cut"))
	const top = "document.querySelector('#ask .choice').getBoundingClientRect().top - document.querySelector('#ask form').getBoundingClientRect().top"
	p.press("Alt+Digit1")
	before := p.num(top)
	close(told)
	p.until(first + " === " + quoted(does))
	assert.InDelta(t, before, p.num(top), 0, "the answers stay in place")
	assert.Equal(t, "0", p.str("document.querySelector('#ask input:checked').value"))
	assert.Zero(t, p.count("#ask b"))
	assert.False(t, p.sees("#ask .whole pre"))

	p.press("ArrowUp", "ArrowUp", "ArrowUp", "ArrowUp", "Enter")
	p.until("document.querySelector('#ask .whole').open")
	assert.True(t, strings.HasPrefix(p.text("#ask .whole pre"), "echo 0 <b>x</b>"))
	assert.Empty(t, h.typed("S3"))
	p.press("ArrowDown", "Enter", "Enter")
	p.until(sentSign)
	assert.Equal(t, []string{"1"}, h.typed("S3"))
}

func TestCommand_ALongOneWithoutASummarySaysSo(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	h.programs.answer("claude ", func(program.Command) ([]byte, error) { return nil, errors.New("no answer") })
	h.claude("S1").waitsOver(strings.Replace(h.recordedScreen("wrapped"), " │ python3", strings.Repeat(" │ echo\n", 12)+" │ python3", 1), "Bash", runsBeside())
	p := h.openAtPrompt()
	p.until("document.querySelector('#ask .does')?.textContent.startsWith('There is no summary')")
}

func TestCommand_ACutPromptOfAToolStaysTheScreen(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	h.claude("S1").waitsOver(h.recordedScreen("cut_tool"), "mcp__notes__add", runsBeside())
	p := h.openAtPrompt()
	assert.Equal(t, []string{"Start of the prompt hidden", "Do you want to proceed?"}, []string{p.text("#ask .cut"), p.text("#ask legend")})
	assert.Contains(t, p.text("#ask .screen"), "word157")
	assert.Contains(t, p.text("#ask"), "Answer in its session")
}
