//go:build e2e

package e2e

import (
	"encoding/json"
	"maps"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
)

// release stands in for what the server knows of a new version.
type release struct {
	mu    sync.Mutex
	news  map[string]any
	begun bool
	pages map[string]bool
}

// release has the page find a new version, with changes to what the server says of it.
func (h *hub) release(changes map[string]any) *release {
	r := &release{pages: map[string]bool{}, news: map[string]any{"version": "1.3.0", "now": "1.2.0", "notes": "- one\n<b>two</b>", "command": "", "step": "", "failed": "", "next": "",
		"edited": []string{}, "texts": []string{}}}
	r.set(changes)
	h.front.stand("/api/update", func(w http.ResponseWriter, q *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if q.Method == http.MethodPost {
			r.news["step"] = "installing"
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		r.begun = q.URL.Query().Get("begun") == "1"
		r.pages[q.URL.Query().Get("page")] = true
		_ = json.NewEncoder(w).Encode(r.news)
	})
	return r
}

func (r *release) set(changes map[string]any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	maps.Copy(r.news, changes)
}

func (r *release) isBegun() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.begun
}

func TestUpdates_OnePressInstallsTheNewVersion(t *testing.T) {
	h := newHub(t)
	r := h.release(nil)
	p := h.open(look{width: 1408, height: 820})
	p.types("half a text")
	p.click("#to-settings")
	assert.Contains(t, p.text("#update .notes"), "<b>two</b>", "it is a text and no part of the page")
	p.click("#update .send")
	p.waitFor("#update .busy")
	assert.Len(t, h.front.posts("/api/update"), 1)
	r.set(map[string]any{"step": "installed"})
	p.until("document.querySelector('#update').innerText.includes('starts by itself')")
	p.press("Escape")
	p.until("!document.querySelector('#update').matches(':popover-open')")
	assert.Equal(t, "half a text", p.box())
	p.press("Control+i")
	p.waitFor("#update")
	r.set(map[string]any{"version": "", "step": ""})
	p.until("!document.querySelector('#to-settings.tells')")
	assert.False(t, p.is("document.querySelector('#update').matches(':popover-open')"))
	p.click("#to-settings")
	p.waitFor(".prefs")
}

// the box behind the panel took what he typed, and Enter sent it
func TestUpdates_KeysForThePanelDoNothingBehindIt(t *testing.T) {
	h := newHub(t)
	r := h.release(map[string]any{"step": "installed"})
	h.work("S1", "one", "app")
	p := h.open()
	p.openTask("one")
	p.types("half a text")
	p.press("Control+i")
	p.click("#update .notes")
	assert.Equal(t, "update", p.str("document.activeElement.id"))
	r.set(map[string]any{"notes": "- two"})
	p.until("document.querySelector('#update .notes').innerText === '- two'")
	for _, key := range []string{"x", "Enter", "Control+u", "Control+c", "Control+x", "Control+f"} {
		p.press(key)
	}
	p.rounds()
	assert.True(t, p.is("document.querySelector('#update').matches(':popover-open') && !document.querySelector('#stopping').open"))
	assert.Equal(t, "half a text", p.box())
	assert.Empty(t, h.front.posts("/api/send"))
	p.press("Control+Comma")
	p.waitFor(".prefs")
	assert.False(t, p.is("document.querySelector('#update').matches(':popover-open')"))
}

func TestUpdates_EachPageSaysForItselfWhatIsBegun(t *testing.T) {
	h := newHub(t)
	r := h.release(nil)
	h.open().rounds()
	h.open().rounds()
	r.mu.Lock()
	defer r.mu.Unlock()
	assert.Len(t, r.pages, 2)
}

func TestUpdates_AnAnswerThatIsBegunHoldsTheNewVersionBack(t *testing.T) {
	h := newHub(t)
	r := h.release(map[string]any{"next": "1.3.0"})
	h.work("S1", "one", "app")
	h.work("S2", "two", "web")
	h.claude("S1").asks("", choice("Which look?", "Dark", "Light"))
	p := h.open()
	p.openTask("one")
	p.waitFor("#ask .choice")
	assert.False(t, r.isBegun())
	p.press("Alt+2")
	p.untilHere("the server knows", r.isBegun)
	p.openTask("two")
	p.rounds()
	assert.True(t, r.isBegun(), "it still waits in the card")
	p.openTask("one")
	p.click("#ask .send")
	p.untilHere("the server knows that it was sent", func() bool { return !r.isBegun() })
}

func TestUpdates_WhatIsOnlyInTheBoxHoldsTheNewVersionBack(t *testing.T) {
	h := newHub(t)
	r := h.release(map[string]any{"next": "1.3.0"})
	h.work("S1", "one", "app")
	h.work("S2", "two", "web")
	h.claude("S1").run("need", "Which look?", "Dark", "Light")
	p := h.open()
	p.openTask("one")
	p.waitFor(".choice")
	assert.False(t, r.isBegun())
	p.press("Alt+2")
	p.untilHere("the server knows of the pick", r.isBegun)
	h.claude("S1").run("need", "Which size?", "Small", "Large")
	p.untilHere("the pick is for a question that is gone", func() bool { return !r.isBegun() })
	p.press("Alt+2")
	p.untilHere("the server knows of the next pick", r.isBegun)
	p.press("Enter")
	p.untilHere("the server knows that it was sent", func() bool { return !r.isBegun() })
	p.types("half a te")
	p.untilHere("the server knows that he types", r.isBegun)
	p.quiet()
	p.standsAt(time.Now().Add(2 * time.Minute))
	p.untilHere("it is saved", func() bool { return !r.isBegun() })
	h.front.stand(draftAt, broken)
	p.types("half a text")
	p.openTask("two")
	p.standsAt(time.Now().Add(4 * time.Minute))
	p.rounds()
	p.press("Control+i")
	p.rounds()
	assert.True(t, r.isBegun(), "only the page has it, in the box of another task")
}

func TestUpdates_WhatIsOnTheReviewAlreadyHoldsNothingBack(t *testing.T) {
	h := newHub(t)
	r := h.release(map[string]any{"next": "1.3.0"})
	h.work("S1", "one", "app")
	id := h.review("S1", agtermtest.Review{Cards: releaseCards()})
	p := h.open()
	p.openTask("one")
	p.waitFor("#ask .choice")
	p.press("Alt+2")
	p.untilHere("the server knows", r.isBegun)
	p.menu(".task")
	p.choose("Put the review aside")
	p.untilHere("the server knows that it is put aside", func() bool { return !r.isBegun() })
	p.rounds()
	p.press("Alt+1")
	p.untilHere("what he picks later is not in the review", r.isBegun)
	p.menu(".task")
	p.choose("Open review")
	p.untilHere("the review is over the hub", func() bool { return h.overHub() == id })
	p.untilHere("it went along", func() bool { return !r.isBegun() })
}

func TestUpdates_TheUserSeesWhatChangedInABuiltInText(t *testing.T) {
	h := newHub(t)
	const name = "texts/read-all.md"
	mine := "mine"
	require.NoError(t, h.config.SetText(name, &mine))
	h.release(map[string]any{"version": "", "texts": []string{name}})
	h.front.edits("/api/settings", func(reply map[string]any) {
		reply["drifts"] = map[string]any{name: map[string]any{"name": name, "since": 1_800_000_000, "diff": "- old\n+ new"}}
	})
	p := h.open()
	p.click("#to-settings")
	p.click("#update .own")
	p.waitFor(".prefs .drift .add")
	assert.Equal(t, "mine", p.str("document.querySelector('.prefs textarea').value"))
	p.press("Meta+Enter")
	p.until("!document.querySelector('.prefs textarea')")
	assert.Len(t, h.front.posts("/api/settings-text"), 1)
}
