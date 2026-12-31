//go:build e2e

package e2e

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/forge/program"
)

const looksFirst = "!!document.querySelector('.list-ends p')?.textContent.startsWith('Looking')"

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
