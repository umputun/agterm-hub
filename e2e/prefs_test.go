//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mxschmitt/playwright-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	minutes = "#set-file-minutes"
	inner   = ".prefs .inner summary"
	noDraft = "[...document.querySelectorAll('.prefs .text')].every((b) => !b.innerText.includes('Not saved'))"
)

// settings opens the settings screen at one of its groups.
func (p *page) settings(group string) {
	p.t.Helper()
	p.press("Control+,")
	p.click(".prefs nav button >> text=" + group)
}

func TestPrefs_AFieldIsSavedAndTakenBackWhileItsWordsAreNew(t *testing.T) {
	h := newHub(t)
	p := h.open()
	p.settings("Tasks")
	p.fill(minutes, "7")
	p.press("Enter")
	p.waitFor(".setting .back")
	assert.True(t, p.is("document.activeElement.id === 'set-file-minutes'"))
	p.fill(minutes, "9")
	p.click(".setting .back")
	p.until("document.querySelector('.setting .back') === null")
	assert.Equal(t, "5", p.str("document.querySelector('"+minutes+"').value"))
	p.quiet()
	assert.Equal(t, 5, h.config.Settings().FileMinutes)
	assert.Len(t, h.front.posts("/api/setting"), 2)

	p.settings("Reviews")
	release := h.front.hold("/api/setting")
	p.click("#set-summaries")
	p.click("#set-summaries")
	release()
	p.until("document.querySelector('#set-summaries').getAttribute('aria-checked') === 'false'")
	p.quiet()
	assert.Equal(t, h.config.Settings().Summaries, p.is("document.querySelector('#set-summaries').getAttribute('aria-checked') === 'true'"))
}

func TestPrefs_AListOpensWithOneEntryOnEachLine(t *testing.T) {
	h := newHub(t, setup{settings: map[string]string{"github-repos": "owner/app, owner/web"}})
	p := h.open()
	const repos, lines, unfold = "#set-github-repos", "textarea#set-github-repos", ".setting:has(#set-github-repos) .unfold"
	p.settings("GitHub and GitLab")
	p.click(unfold)
	p.waitFor(lines)
	assert.Equal(t, "owner/app\nowner/web", p.str("document.querySelector('"+lines+"').value"))
	p.fill(lines, "owner/app\n\n  owner/web\nother/cli\n")
	p.press("Meta+Enter")
	p.untilHere("the list is saved", func() bool { return len(h.config.Settings().GithubRepos) == 3 })
	assert.Equal(t, []string{"owner/app", "owner/web", "other/cli"}, h.config.Settings().GithubRepos)

	p.quiet() // the field is drawn anew with the answer
	p.fill(lines, "owner/app\nno repo")
	p.press("Escape")
	p.waitFor(".setting .err")
	assert.True(t, p.is("!!document.querySelector('"+lines+"')"), "what is wrong stays open")
	p.fill(lines, "owner/app\nowner/cli")
	p.press("Escape")
	p.waitFor("input" + repos)
	assert.Equal(t, "owner/app, owner/cli", p.str("document.querySelector('"+repos+"').value"))
	assert.True(t, p.is("document.getElementById('prefs').open && document.activeElement.id === 'set-github-repos'"))
	assert.Equal(t, []string{"owner/app", "owner/cli"}, h.config.Settings().GithubRepos)

	p.click(unfold)
	p.waitFor(lines)
	p.settings("Prompts for the agents")
	p.click(inner)
	p.click(".prefs .text >> text=supervisor.md")
	p.waitFor(".editing textarea")
	assert.True(t, p.is("((a) => a.scrollTop === 0 && a.offsetWidth > a.clientWidth)(document.querySelector('.editing textarea'))"), "a long text opens at its start, with a bar")
	p.press("Escape")

	p.settings("Projects")
	p.click(".setting:has(#set-project-folders) .unfold")
	p.waitFor("textarea#set-project-folders")
	assert.True(t, p.is(`((a, b) => a.bottom <= b.top)(document.querySelector('textarea#set-project-folders').getBoundingClientRect(),
  document.querySelector('.setting:has(#set-project-folders) .tool:not(.unfold)').getBoundingClientRect())`), "the button for a folder stands under the lines")
	p.settings("GitHub and GitLab")
	p.waitFor(lines)
	p.fill(lines, "no repo")
	p.press("Escape")
	p.waitFor(".setting .err")
	p.press("Escape")
	p.until("!document.getElementById('prefs').open")
	assert.Equal(t, []string{"owner/app", "owner/cli"}, h.config.Settings().GithubRepos)
}

func TestPrefs_AnEscapeOfAnInputMethodLeavesNothing(t *testing.T) {
	h := newHub(t)
	p := h.open()
	p.settings("Tasks")
	p.focus(minutes)
	p.eval("() => { document.activeElement.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', keyCode: 229, bubbles: true, cancelable: true })); }")
	p.quiet()
	assert.True(t, p.is("document.getElementById('prefs').open"))
	p.press("Escape")
	p.until("!document.getElementById('prefs').open")
}

func TestPrefs_ARefusedValueIsSeenBeforeTheDialogCloses(t *testing.T) {
	h := newHub(t)
	p := h.open()
	for _, press := range []func(){func() { p.press("Escape") }, func() { p.click(".prefs .close") }, func() { p.click(".prefs nav button >> text=Reviews") }} {
		p.settings("Tasks")
		p.fill(minutes, "soon")
		press()
		p.waitFor(".setting .err")
		assert.Contains(t, p.text(".setting .err"), "has to be a number")
		press()
		p.until("!document.querySelector('.setting .err')?.checkVisibility()")
		if p.is("document.getElementById('prefs').open") {
			p.press("Escape")
		}
		p.until("!document.getElementById('prefs').open")
	}
	p.settings("Tasks")
	p.fill(minutes, "8")
	p.press("Escape")
	p.until("!document.getElementById('prefs').open")
	assert.Equal(t, 8, h.config.Settings().FileMinutes)
}

func TestPrefs_ASecondRefusedValueIsSeenToo(t *testing.T) {
	h := newHub(t)
	p := h.open()
	p.settings("Tasks")
	p.fill(minutes, "soon")
	p.press("Enter")
	p.until("document.querySelectorAll('.setting .err').length === 1")
	p.fill("#set-chat-agents", "many")
	p.press("Escape")
	p.until("document.querySelectorAll('.setting .err').length === 2")
	p.quiet()
	assert.True(t, p.is("document.getElementById('prefs').open"))
	p.press("Escape")
	p.until("!document.getElementById('prefs').open")
}

func TestPrefs_ATextThatCannotBeReadIsNotSavedOver(t *testing.T) {
	h := newHub(t)
	path := filepath.Join(h.config.Dir(), "texts", "past.md")
	require.NoError(t, h.config.SetText("texts/past.md", new("mine")))
	require.NoError(t, os.Chmod(path, 0))
	p := h.open()
	p.settings("Prompts for the agents")
	p.click(".prefs .text >> text=past.md")
	p.waitFor(".prefs textarea")
	assert.Contains(t, p.text(".prefs .below .err"), "permission denied")
	assert.NotContains(t, p.texts(".prefs .below .tool"), "Save⌘↵")
	p.press("Meta+Enter")
	p.quiet()
	assert.Empty(t, h.front.posts("/api/settings-text"))
	p.click(".prefs .below .tool >> text=Use the built-in prompt")
	p.until("document.querySelector('.prefs textarea') === null")
	assert.NoFileExists(t, path)
}

func TestPrefs_ATextThatIsLeftWhileItIsSavedIsSaved(t *testing.T) {
	h := newHub(t)
	p := h.open()
	p.settings("Prompts for the agents")
	p.click(inner)
	p.click(".prefs .text >> text=past.md")
	p.waitFor(".prefs textarea")
	p.fill(".prefs textarea", "mine")
	release := h.front.hold("/api/settings-text")
	p.press("Meta+Enter")
	p.click(".prefs .below .tool >> text=Back")
	p.waitFor(".prefs .text")
	assert.False(t, p.is(noDraft))
	release()
	p.until(noDraft)
	text, err := h.config.Text("texts/past.md")
	require.NoError(t, err)
	assert.Equal(t, "mine", text)
	assert.Contains(t, p.text(".prefs .text:has-text('past.md')"), "Yours")
}

func TestPrefs_ATextOpensFromTheSettingsItBelongsToAndLeadsBackThere(t *testing.T) {
	h := newHub(t)
	p := h.open()
	const review = ".prefs .setting [data-name='texts/review-item.md']"
	p.settings("GitHub and GitLab")
	p.fill("#set-forge-minutes", "soon")
	p.click(review)
	p.waitFor(".setting .err")
	assert.False(t, p.sees(".prefs .editing textarea"), "a refused value is seen first")
	p.fill("#set-forge-minutes", "8")
	p.click(review)
	p.waitFor(".prefs .editing textarea")
	p.fill(".prefs .editing textarea", "/my-review {{.Link}}")
	p.press("Meta+Enter")
	p.waitFor("#set-forge-minutes")
	assert.Equal(t, 8, h.config.Settings().ForgeMinutes)
	assert.Equal(t, "YoursEdit prompt", p.str("document.activeElement.parentElement.textContent"))
	text, err := h.config.Text("texts/review-item.md")
	require.NoError(t, err)
	assert.Equal(t, "/my-review {{.Link}}", text)
}

func TestPrefs_ATextSavedLateLeavesWhatIsTypedInASetting(t *testing.T) {
	h := newHub(t)
	p := h.open()
	p.settings("GitHub and GitLab")
	p.click(".prefs .setting [data-name='texts/review-item.md']")
	p.waitFor(".prefs .editing textarea")
	p.fill(".prefs .editing textarea", "/my-review {{.Link}}")
	release := h.front.hold("/api/settings-text")
	p.press("Meta+Enter", "Escape")
	p.waitFor("#set-forge-minutes")
	p.fill("#set-forge-minutes", "8")
	release()
	p.until("document.querySelector(\".prefs [data-name='texts/review-item.md']\").parentElement.textContent === 'YoursEdit prompt'")
	assert.Equal(t, []string{"8", "set-forge-minutes"}, []string{p.str("document.querySelector('#set-forge-minutes').value"), p.str("document.activeElement.id")})
}

func TestPrefs_ATextTheUserChangedIsOutOfTheFold(t *testing.T) {
	h := newHub(t)
	require.NoError(t, h.config.SetText("texts/past.md", new("mine")))
	p := h.open()
	p.settings("Prompts for the agents")
	assert.True(t, p.sees(".prefs .text:has-text('past.md')"))
	assert.False(t, p.sees(".prefs .text:has-text('supervisor.md')"))
	p.click(inner)
	p.click(".prefs .text >> text=supervisor.md")
	p.waitFor(".prefs .editing textarea")
	p.press("Escape")
	p.waitFor(".prefs .text")
	assert.Contains(t, p.str("document.activeElement.innerText"), "supervisor.md")
}

func TestPrefs_ATextThatComesLateDoesNotOpen(t *testing.T) {
	h := newHub(t)
	p := h.open()
	p.settings("Prompts for the agents")
	p.click(inner)
	release := h.front.hold("/api/settings-text")
	p.click(".prefs .text >> text=past.md")
	p.click(".prefs nav button >> text=Agents")
	p.waitFor("#set-codex")
	release()
	p.quiet()
	assert.True(t, p.is("!!document.querySelector('#set-codex') && !document.querySelector('.prefs textarea')"))
}

func TestPrefs_ALoadThatFailsHasTheWholeWidth(t *testing.T) {
	h := newHub(t)
	p := h.open()
	require.NoError(t, os.MkdirAll(h.config.Dir(), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(h.config.Dir(), "config"), []byte("nonsense = 1\n"), 0o600))
	p.press("Control+,")
	p.waitFor(".prefs .err")
	assert.Greater(t, p.num("document.querySelector('.prefs .side').getBoundingClientRect().width"), 800.0)
	p.press("Escape")
	p.until("!document.getElementById('prefs').open")
}

// Only WebKit itself tells which headers it sends with a request of another page.
func TestServer_APageOfAnotherAddressChangesNothing(t *testing.T) {
	h := newHub(t)
	p := h.open()
	at := strings.Replace(h.server, "/?", "/api/setting?", 1)
	send := "([at, value]) => fetch(at, { method: 'POST', body: JSON.stringify({ name: 'file-minutes', value }) }).then((r) => r.status, () => 0)"
	assert.EqualValues(t, 0, p.eval(send, []any{at, "9"}))
	assert.Len(t, p.wrong(), 1, "the browser tells of the refused request")
	assert.Equal(t, 5, h.config.Settings().FileMinutes)
	own := strings.Replace(h.address(), "/?", "/api/setting?", 1)
	assert.EqualValues(t, 200, p.eval(send, []any{own, "9"}))
	assert.Equal(t, 9, h.config.Settings().FileMinutes)
}

func TestServer_AScriptThatIsNotThePagesOwnDoesNotRun(t *testing.T) {
	h := newHub(t)
	p := h.open()
	p.eval(`() => {
		const script = document.createElement('script');
		script.textContent = 'window.foreign = true';
		document.body.append(script);
		document.body.insertAdjacentHTML('beforeend', '<img src="data:," onerror="window.foreign = true">');
	}`)
	p.quiet()
	assert.False(t, p.is("window.foreign"))
}

func TestPrefs_AButtonTurnedOnShowsAtOnceAndABegunAnswerStays(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.decides()
	p.click("#ask fieldset:nth-of-type(3) .fold")
	p.click("#ask fieldset:nth-of-type(3) .choice")
	p.types("v2")
	assert.Equal(t, []int{3, 0}, []int{p.count(".task .jump"), p.count(".files")})
	p.settings("Tasks")
	p.click("#set-files-button")
	p.until("document.querySelectorAll('.task .files').length === 3 && document.querySelector('#about .files') !== null")
	assert.True(t, h.config.Settings().FilesButton)
	p.press("Escape")
	p.until("!document.getElementById('prefs').open")
	p.quiet()
	assert.True(t, p.is("[...document.querySelectorAll('#ask input[type=text]')].some((n) => n.value === 'v2')"))

	p.settings("Tasks")
	p.click(".setting:has(#set-files-button) .back")
	p.until("document.querySelector('.files') === null")
	assert.False(t, h.config.Settings().FilesButton)
}

func TestPrefs_CodexRunsTasksWithoutChangingTheSupervisor(t *testing.T) {
	h := newHub(t)
	p := h.open()
	p.settings("Agents")
	_, err := p.Locator("#set-task-executor").SelectOption(playwright.SelectOptionValues{Values: &[]string{"codex"}})
	require.NoError(t, err)
	p.untilHere("executor saved", func() bool { return h.config.Settings().TaskExecutor == "codex" })
	assert.Equal(t, "opus", h.config.Settings().SupervisorModel)
}
