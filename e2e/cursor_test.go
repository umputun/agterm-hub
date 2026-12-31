//go:build e2e

package e2e

import (
	"context"
	"testing"

	"github.com/playwright-community/playwright-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/hooks"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	formOpen   = "document.querySelector('#ask .send') !== null"
	inTheBox   = "document.activeElement.id === 'box'"
	activeIs   = "(document.activeElement.id || document.activeElement.tagName)"
	tellsFocus = `const focus = HTMLElement.prototype.focus;
HTMLElement.prototype.focus = function (...how) { window.taken = true; focus.apply(this, how); };`
)

// begun leaves this page empty and opens another one, which runs a script before its own.
func (p *page) begun(script string) *page {
	p.t.Helper()
	p.empty()
	one, err := p.Context().NewPage()
	require.NoError(p.t, err)
	require.NoError(p.t, one.SetViewportSize(1100, 760))
	require.NoError(p.t, one.AddInitScript(playwright.Script{Content: &script}))
	res := &page{tab: &tab{Page: one, kind: p.kind, of: p.of}, t: p.t, h: p.h}
	res.load()
	return res
}

func (p *page) empty() {
	p.t.Helper()
	p.quiet()
	p.h.leaves(p)
	_, err := p.Goto("about:blank")
	require.NoError(p.t, err)
	_ = p.wrong() // webkit tells of a request that this cut off as an error
}

// hidesTheBox puts a form in the place of the box until over is called.
func (p *page) hidesTheBox(how, session string) (over func()) {
	p.t.Helper()
	h, c := p.h, p.h.claude(session)
	gone := func() {}
	switch how {
	case "a review":
		id := h.review(session, agtermtest.Review{Title: "Plan"})
		gone = func() { h.app.EndReview(id, true) }
	case "a permission":
		c.permits("make build", "Build it")
		gone = func() {
			c.shows(idleScreen, false)
			c.adds(returned("RUN1"))
		}
	case "a question":
		c.asks("Before I start", choice("Which size?", "Large", "Small"))
		gone = func() {
			c.shows(idleScreen, false)
			c.adds(returned("ASK1"))
			c.hook(hooks.ToolDone, row{"tool_name": "AskUserQuestion", "tool_use_id": "ASK1"})
		}
	}
	p.until(formOpen)
	return func() {
		p.t.Helper()
		gone()
		p.until("!(" + formOpen + ") && document.getElementById('box').checkVisibility()")
	}
}

func TestCursor_IsInTheBoxAgainOnceWhatHidItIsGone(t *testing.T) {
	// a text that was dictated while no field had the cursor was lost
	for _, how := range []string{"a review", "a permission", "a question"} {
		t.Run(how, func(t *testing.T) {
			h := newHub(t)
			p, _, _, _ := h.three()
			p.openTask("three")
			text := ""
			if how == "a question" {
				text = "half a text"
			}
			p.types(text)
			over := p.hidesTheBox(how, "S3")
			if text != "" {
				p.eval("() => document.activeElement.blur()")
				p.rounds()
				assert.Equal(t, "BODY", p.str(activeIs))
				p.focus("#ask input")
			} else {
				assert.False(t, p.sees("#box"))
				p.eval("() => { dispatchEvent(new Event('focus')); }")
			}
			over()
			p.until(inTheBox)
			assert.Equal(t, text, p.box())
		})
	}
}

func TestCursor_ABoxThatComesBackTakesTheKeyboardFromNothingInUse(t *testing.T) {
	for _, one := range []struct{ where, uses, at string }{
		{"another session", "() => { document.hasFocus = () => false; }", "BODY"},
		{"the search", "() => document.getElementById('query').focus()", "query"},
		{"selected text", "() => getSelection().selectAllChildren(document.querySelector('.task h3'))", "BODY"},
	} {
		t.Run(one.where, func(t *testing.T) {
			h := newHub(t)
			p, _, _, _ := h.three()
			p.openTask("three")
			p.eval("() => { " + tellsFocus + " }")
			over := p.hidesTheBox("a review", "S3")
			p.until("!(" + inTheBox + ")")
			p.eval(one.uses)
			p.eval("() => { window.taken = false; }")
			over()
			p.rounds()
			assert.False(t, p.is("window.taken"))
			assert.Equal(t, one.at, p.str(activeIs))
			p.eval("() => { delete document.hasFocus; getSelection().removeAllRanges(); }")
			p.click("#field")
			assert.True(t, p.is(inTheBox))
		})
	}
}

func TestCursor_IsInTheBoxWhateverWasClicked(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	for _, view := range []string{store.ViewTasks, store.ViewChat} {
		if view == store.ViewChat {
			p.press("Control+j")
		}
		for _, at := range []string{"#field", "#overview-about", "#name"} {
			p.click(at)
			assert.True(t, p.is(inTheBox), at)
		}
		p.eval("() => document.activeElement.blur()")
		p.types("hi there")
		assert.Equal(t, "hi there", p.box())
		p.press("Enter")
		p.until(boxSent)
		sent := h.newest(store.AuthorUser)
		assert.Equal(t, []string{"hi there", view}, []string{sent.Text, sent.View})
		p.press("Escape")
	}
}

func TestCursor_AHeldPressKeepsItOutOfTheBoxUntilItIsLetGo(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	spot, err := p.Locator("#overview :text('Today')").First().BoundingBox()
	require.NoError(t, err)
	require.NoError(t, p.Mouse().Move(spot.X+1, spot.Y+5))
	require.NoError(t, p.Mouse().Down())
	p.rounds()
	assert.Equal(t, "BODY", p.str(activeIs))
	require.NoError(t, p.Mouse().Up())
	assert.True(t, p.is(inTheBox))
}

func TestCursor_APageBehindASessionTakesTheKeyboardOnlyOnceTheUserIsThere(t *testing.T) {
	// a page that was opened in the background took the keyboard from the terminal
	t.Run("with a task that opens again", func(t *testing.T) {
		h := newHub(t)
		p, _, _, three := h.three()
		p.openTask("three")
		p.savesPlace(func(at *store.Place) { at.Task = three })
		p = p.begun("document.hasFocus = () => !!window.here; " + tellsFocus)
		p.until(openTitle + " === 'three'")
		p.quiet()
		assert.False(t, p.is("window.taken"))
		assert.Equal(t, "BODY", p.str(activeIs))
		p.eval("() => { window.here = true; dispatchEvent(new Event('focus')); }")
		assert.True(t, p.is("window.taken && "+inTheBox))
	})
	t.Run("with a reply that comes back", func(t *testing.T) {
		h := newHub(t)
		p, _, _, three := h.three()
		h.claude("S3").run("need", "Push it?")
		p.openTask("three")
		p.until("document.querySelector('#ask .md') !== null")
		p.sends("not yet")
		p.savesPlace(func(at *store.Place) { at.Task = three })
		p.empty()
		h.change(func(ctx context.Context, s *store.Store) error {
			mail, err := s.Undelivered(ctx, h.window)
			if err != nil {
				return err
			}
			return s.FailMessage(ctx, mail[0].ID, "It was not delivered")
		})
		p = p.begun("document.hasFocus = () => false; " + tellsFocus)
		p.until(boxIs + "'not yet' && " + boxFree)
		assert.False(t, p.is("window.taken"))
	})
}
