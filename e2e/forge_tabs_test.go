//go:build e2e

package e2e

import (
	"os"
	"sync"
	"testing"
	"time"

	"github.com/mxschmitt/playwright-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/forge/program"
)

const looksFirst = "!!document.querySelector('.list-ends p')?.textContent.startsWith('Looking')"

func signedOut(program.Command) ([]byte, error) {
	return nil, &program.ExitError{Code: 1, Errors: "You are not logged into any GitHub hosts. To log in, run: gh auth login"}
}

// atBoth has the window at both forges, whose lists are empty.
func (h *hub) atBoth() {
	h.t.Helper()
	h.session(agtermtest.Session{ID: "L1", Name: "site", Cwd: h.checkout("site", gitlabHost)})
	h.atForge()
}

func TestForgeTabs_NothingIsReadBeforeTheUserOpensOne(t *testing.T) {
	h := newHub(t, setup{unopened: true, looks: time.Millisecond, settings: map[string]string{"judge-private": "rules"}})
	h.atBoth()
	reads := func(at string) int { return len(h.programs.ran(at)) }
	const github, gitlab = "gh api", "glab api"
	p := h.open()
	p.untilHere("the server looked at what is due", func() bool { return reads("glab auth status") > 0 })
	p.quiet()
	assert.Equal(t, []int{0, 0}, []int{reads(github), reads(gitlab)})

	wait := make(chan struct{})
	answer := sync.OnceFunc(func() { close(wait) })
	t.Cleanup(answer)
	h.programs.answer(github, func(program.Command) ([]byte, error) { <-wait; return nil, &program.ExitError{Code: 1} })
	p.click("#to-github")
	p.untilHere("GitHub is read", func() bool { return reads(github) == 1 })
	p.until("document.querySelector('.list-ends p')?.textContent === " + quoted("Looking here for the first time, which can take a while. "+
		"Judged by Claude (haiku), private repos by plain rules, see the setting “Judge for public repos”."))
	p.until("[...document.querySelectorAll('button')].some((b) => b.textContent === 'Checking…' && b.title === " +
		quoted("Check again now. Judged by Claude (haiku), private repos by plain rules") + ")")
	h.found(item{number: 5, title: "read already"})
	p.until("document.querySelectorAll('#item-list .item').length === 1 && " + looksFirst)
	answer()
	p.until("!(" + looksFirst + ")")
	assert.Zero(t, reads(gitlab))

	before := reads(github)
	h.restart()
	p.untilHere("GitHub is read again with no press", func() bool { return reads(github) > before })
	assert.Zero(t, reads(gitlab))
}

func TestForgeTabs_AListThatComesUpByItselfIsReadToo(t *testing.T) {
	h := newHub(t, setup{unopened: true, looks: time.Millisecond})
	h.atBoth()
	p := h.open()
	p.click("#to-github")
	p.until("!document.getElementById('items').hidden")
	h.app.Close("OWN")
	p.until("document.getElementById('to-github').hidden")
	p.untilHere("GitLab is read", func() bool { return len(h.programs.ran("glab api")) > 0 })
}

func TestForgeTabs_OneComesOnceItsToolWorks(t *testing.T) {
	h := newHub(t)
	h.atForge()
	h.found(item{number: 5, title: "a new one"})
	h.programs.answer("gh auth status", signedOut)
	h.restart()
	p := h.open()
	p.quiet()
	assert.False(t, p.sees("#to-github"))
	assert.True(t, p.sees("#to-chat"))
	h.programs.answer("gh auth status", says(""))
	h.restart()
	p.reload()
	p.click("#to-github")
	p.until("document.querySelectorAll('#item-list .item').length === 1")
}

func TestForgeTabs_OneGoesWithItsTool(t *testing.T) {
	h := newHub(t, setup{looks: time.Millisecond})
	h.programs.answer("gh auth status", signedOut)
	p := h.open()
	h.atForge()
	p.untilHere("nobody is logged in", func() bool { return len(h.programs.ran("gh auth status")) == 1 })
	p.until("document.getElementById('to-github').hidden")
	assert.True(t, p.sees("#tasks"))
}

func TestForgeTabs_NamedReposNeedNoSession(t *testing.T) {
	h := newHub(t, setup{settings: map[string]string{"github-repos": "owner/app"}})
	h.found(item{number: 5, title: "a new one"})
	p := h.open()
	assert.False(t, p.sees("#to-gitlab"))
	p.click("#to-github")
	p.until("document.querySelectorAll('#item-list .item').length === 1")
}

func TestForgeTabs_JevIsAChoiceOnlyWithItsKey(t *testing.T) {
	h := newHub(t)
	p := h.open()
	p.settings("GitHub and GitLab")
	offers := func() []string { return p.texts("#set-judge option") }
	assert.Equal(t, []string{"claude", "codex", "agy", "rules"}, offers())
	key := h.state("jev-key")
	require.NoError(t, os.WriteFile(key, []byte("k"), 0o600))
	p.fill("#set-jev-key-file", key)
	p.press("Enter")
	p.until("document.querySelectorAll('#set-judge option').length === 5")
	_, err := p.Locator("#set-judge").SelectOption(playwright.SelectOptionValues{Values: &[]string{"jev"}})
	require.NoError(t, err)
	p.untilHere("jev is the judge", func() bool { return h.config.Settings().Judge == "jev" })
	p.fill("#set-jev-key-file", "")
	p.press("Enter")
	p.until("document.querySelectorAll('#set-judge-private option').length === 5")
	assert.Equal(t, []string{"claude", "codex", "agy", "jev", "rules"}, offers())
}
