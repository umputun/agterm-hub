//go:build e2e

package e2e

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
)

const menuDown = "\x1b[B"

var promptDashes = strings.Repeat("╌", 60) + "\n"

const askEdit = rule + ` Edit file
 a.txt
 1 -x
 1 +y
 Do you want to make this edit to a.txt?
 ❯ 1. Yes
   2. Yes, and switch to accept edits for this session (shift+tab)
   3. No

 tab to amend · esc to cancel
`

var askPlan = "⏺ Updated plan\n\n" + rule + " Ready to code?\n Here is Claude's plan:\n\n" + promptDashes + " Rename a.go to b.go\n" + promptDashes + "\n" + rule +
	` Would you like to proceed?

 ❯ 1. Yes, and use auto mode
   2. Yes, manually approve edits
   3. Tell Claude what to change
      shift+tab to approve with this feedback

 ctrl+g to edit · esc to cancel
`

var askHook = rule + " Bash command\n Send the notes to the site, as approved\n\n" + promptDashes +
	` │ curl -X POST "https://example.com/owner/app/notes" -d
 │  @/tmp/notes/body.json
` + promptDashes + `
 │ Hook PreToolUse:Bash requires confirmation for this command:
 │ curl write — send with a body file, as its own command
 │ [settings]
 settings.json to update hooks

 Do you want to proceed?
 ❯ 1. Yes
   2. No

 tab to amend · esc to cancel
`

// askMenu is a menu without numbers, under a call that counts its seconds.
func askMenu(seconds, picked string) string {
	res := "⏺ Calling computer-use, running 4 shell commands · " + seconds + "…\n\n" + rule + `  Claude wants to use Notes

   │ Try the new sidebar in a separate copy of the app.

     ◉ Notes (full access)

   This approval lasts up to 24 hours.

     Deny, and tell Claude what to do differently
     Allow for this session (1 app)


  enter to confirm · esc to cancel
`
	return strings.Replace(res, "  "+picked, "❯ "+picked, 1)
}

// waitsWith has a session wait with a prompt for a call of a tool.
func (c *claude) waitsWith(screen, tool string, input row) {
	c.h.t.Helper()
	c.talk(prompt("go"), calls("RUN1", tool, input))
	c.shows(screen, true)
}

// hooked has task three wait with the prompt of a hook, which any key ends, and opens it.
func (p *page) hooked(screen string) {
	p.t.Helper()
	c := p.h.claude("S3")
	p.h.onKeys("S3", func(string) { c.shows(idleScreen, false) })
	c.waitsWith(screen, "Bash", row{"command": "ls"})
	p.openTask("three")
	p.until(formOn)
}

func TestPrompt_APermissionHasItsCommandAndNothingPicked(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	c := h.claude("S3")
	c.permits("touch /tmp/app/a.txt", "Make a file")
	c.shows(strings.Replace(permission("touch /tmp/app/a.txt", "Make a file"), "\n Do you want", "\n Runs in /tmp/app\n\n Do you want", 1), true)
	p.openTask("three")
	p.until(formOn)
	assert.Equal(t, []string{"touch /tmp/app/a.txt", "Runs in /tmp/app"}, []string{p.text("#ask pre"), p.text("#ask .runs")})
	p.press("Enter")
	p.click("#ask .send")
	assert.Contains(t, p.text("#ask"), pickFirst)
	p.quiet()
	assert.Empty(t, h.typed("S3"))
	p.click("#ask label >> nth=0")
	p.click("#ask .send")
	p.until(formOff)
	assert.Equal(t, []string{"1"}, h.typed("S3"))
}

func TestPrompt_ThatWentIsNotAnsweredAndSaysSo(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	c := h.claude("S3")
	c.permits("touch /tmp/app/a.txt", "Make a file")
	p.openTask("three")
	p.until(formOn)
	p.quiet()
	p.noNews(func() {
		c.shows(idleScreen, false)
		p.press("Alt+Digit1", "Enter")
		p.until(cardSaid + ".includes('no longer shows')")
		assert.True(t, p.is("!document.querySelector('#ask .send').disabled"))
	})
	assert.Empty(t, h.typed("S3"))
}

func TestPrompt_OutOfSightIsShownBeforeItIsAnswered(t *testing.T) {
	h := newHub(t)
	h.trio()
	h.talksLong("S3")
	p := h.open()
	p.openTask("three")
	p.quiet()
	p.scrollsToTheStart()
	h.claude("S3").permits("touch /tmp/app/a.txt", "Make a file")
	p.until(formOn)
	p.eval("document.querySelector('#ask input').checked = true")
	p.press("Enter")
	p.until("document.querySelector('#ask .send').getBoundingClientRect().bottom <= document.getElementById('talk').getBoundingClientRect().bottom + 1")
	p.quiet()
	assert.Empty(t, h.typed("S3"))
	p.press("Enter")
	p.until(formOff)
	assert.Equal(t, []string{"1"}, h.typed("S3"))
}

func TestPrompt_IsAnsweredWithItsKeysAndTheNextOneStartsUnpicked(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	c := h.claude("S3")
	h.onKeys("S3", func(string) { c.shows(askPlan, true) })
	c.waitsWith(askEdit, "Edit", row{"file_path": "a.txt"})
	p.until("!document.getElementById('attention').hidden")
	p.press("Tab")
	p.until("document.querySelector('#ask legend')?.textContent === 'Do you want to make this edit to a.txt?'")
	assert.Equal(t, "⌥1Yes", p.texts("#ask .choice")[0])
	p.press("Alt+Digit2", "Enter")
	p.until("document.querySelector('#ask legend')?.textContent === 'Would you like to proceed?'")
	assert.Equal(t, []string{"2"}, h.typed("S3"))
	assert.Empty(t, get[[]string](p, ticked))
}

func TestPrompt_APickInAMenuOutlivesTheSecondsOverIt(t *testing.T) {
	// each second made another prompt of it, which lost the pick and refused the key
	h := newHub(t)
	p, _, _, _ := h.three()
	c := h.claude("S3")
	c.talk(prompt("go"))
	menu := func(seconds, picked string) {
		c.shows(askMenu(seconds, picked), true)
		h.app.ChangeSession("S3", func(s *agtermtest.Session) { s.Status = "active" })
	}
	h.onKeys("S3", func(keys string) {
		if keys == menuDown {
			menu("2m 59s", "Allow")
			return
		}
		c.shows(idleScreen, false)
	})
	menu("2m 57s", "Deny")
	p.until("!document.getElementById('attention').hidden")
	p.press("Tab")
	p.until("document.querySelector('#ask legend')?.textContent === 'Claude wants to use Notes'")
	assert.Zero(t, p.count("#ask .screen"))
	assert.Equal(t, []string{"Deny, and tell Claude what to do differently", "Allow for this session (1 app)", "Esc, cancel"}, p.texts("#ask .choice > span"))
	assert.Equal(t, []string{"three"}, p.texts(".task.needs h3"))
	assert.Empty(t, get[[]string](p, ticked))
	p.press("Alt+Digit2")
	menu("2m 59s", "Deny")
	p.rounds()
	assert.Equal(t, []string{"q01"}, get[[]string](p, ticked))
	p.press("Enter")
	p.until("document.getElementById('said').textContent === 'Sent'")
	assert.Equal(t, []string{menuDown, "\r"}, h.typed("S3"))
}

func TestPrompt_ADraftInTheBoxIsNeverMarkedAsSent(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.openTask("three")
	p.types("and then this")
	p.quiet()
	p.hooked(askHook)
	p.click("#ask .choice")
	p.click("#ask form .send")
	p.until(formOff)
	p.quiet()
	assert.Len(t, h.front.posts("/api/press"), 1)
	assert.Equal(t, []string{"and then this", ""}, []string{p.box(), p.said()})
}

func TestPrompt_SentFromATaskThatWasLeftSaysNothingAtAnother(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.hooked(askHook)
	release := h.front.hold("/api/press")
	defer release()
	p.press("Alt+Digit1", "Enter")
	p.untilHere("the key is on its way", func() bool { return h.front.holding("/api/press") > 0 })
	p.openTask("two")
	release()
	p.quiet()
	assert.Equal(t, []string{"1"}, h.typed("S3"))
	assert.Equal(t, []string{"two", ""}, []string{p.title(), p.said()})
}

func TestPrompt_ItsTextIsNeverHTML(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.hooked(strings.NewReplacer("as approved", "<img src=x onerror=window.hit=1>", "body.json", "<b>x</b>", "curl write", "<i>why</i>",
		"2. No", "2. No <u>way</u>  /a  b").Replace(askHook))
	assert.Zero(t, p.count("#ask :is(img, b, u, fieldset i)"))
	assert.True(t, p.is("window.hit === undefined"))
	text := p.text("#ask")
	for _, part := range []string{"<img src=x onerror=window.hit=1>", "<b>x</b>", "<i>why</i>", "No <u>way</u>  /a  b"} {
		assert.Contains(t, text, part)
	}
}
