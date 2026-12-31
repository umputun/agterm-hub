//go:build e2e

package e2e

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mxschmitt/playwright-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	patience = 30 * time.Second       // the end of any wait. Only one that fails takes so long, so a slow machine has room
	slice    = 120 * time.Millisecond // between two rounds of the server while a page waits
	step     = 15 * time.Millisecond  // between two looks at something outside of the page, at first
	longest  = 250 * time.Millisecond // between two looks once a wait takes long, such as for a clock of 3 s
)

// expressions for the tests of a page
const (
	openTitle = "(document.querySelector('.task.focus h3')?.textContent ?? '')" // of the open task
	focused   = "document.activeElement.id"
	place     = "document.getElementById('thread').scrollTop"
)

// spot is where a click hits the element, null while it cannot be hit. A press that hits something else does nothing and is
// made again. One that hit it and gives no click is lost, as a press of the user would be. A right click selects the word
// under it whatever it hits, which would be the text the next one is about.
const spot = `(own) => {
  const at = own.closest('button, [role=button], a, [role=link]') ?? own;
  if (!own.checkVisibility({ visibilityProperty: true }) || at.matches(':disabled') || own.closest('[inert]')) return null;
  const seen = () => {
    const r = [...own.getClientRects()].find((one) => one.width && one.height), x = r && r.x + r.width / 2, y = r && r.y + r.height / 2;
    return r && at.contains(document.elementFromPoint(x, y)) && [x, y];
  };
  // webkit can scroll to an element that is on screen already, and only as the mouse goes down
  const spot = seen() || (own.scrollIntoViewIfNeeded?.(), seen());
  if (!spot) return null;
  const types = ['pointerdown', 'mousedown', 'pointerup', 'mouseup', 'click', 'contextmenu'];
  let hit = false, clicked = false, gone = false, marked = null;
  // webkit gives a press in the moment of a redraw to the old element, the new one or both, and then often no click
  const inPlace = (n) => at.contains(n) || !at.isConnected && n.closest(at.tagName)?.textContent === at.textContent;
  window.landed?.();
  const look = (e) => {
    if (e.type === types[0] && inPlace(e.target)) { hit = true; gone = !e.target.isConnected; }
    if (!hit) {
      e.preventDefault();
      e.stopImmediatePropagation();
      const own = getSelection();
      if (e.type === types[0]) marked = own.rangeCount ? own.getRangeAt(0).cloneRange() : null;
      if (e.type === 'contextmenu') { own.removeAllRanges(); if (marked) own.addRange(marked); }
    }
    clicked ||= hit && ['click', 'contextmenu'].includes(e.type) && inPlace(e.target);
  };
  for (const type of types) window.addEventListener(type, look, true);
  window.landed = () => { for (const type of types) window.removeEventListener(type, look, true); return hit && !clicked && !gone ? 'lost' : clicked; };
  return spot;
}`

// look is how a page is opened.
type look struct {
	width, height int // 1100 x 760
	theme         []string
	zone          string
	touch         bool
	scale         float64
	again         bool // where the last page of the window was, else at a new one's place
}

// page is the hub's page in a browser. A method that waits asks for news meanwhile and fails the test in the end.
type page struct {
	*tab
	t *testing.T
	h *hub

	stirred atomic.Bool // by a script or in another way that the page itself does not tell
}

// open opens the page of the window, which is there until the end of the test or subtest.
func (h *hub) open(looks ...look) *page {
	h.t.Helper()
	var l look
	if len(looks) > 0 {
		l = looks[0]
	}
	if l.width == 0 {
		l.width = 1100
	}
	if l.height == 0 {
		l.height = 760
	}
	one, err := pages.take(kind{zone: cmp.Or(l.zone, midday()), touch: l.touch, scale: l.scale})
	require.NoError(h.t, err)
	p := &page{tab: one, t: h.t, h: h}
	h.t.Cleanup(p.back)
	require.NoError(h.t, one.SetViewportSize(l.width, l.height))
	if h.opened && !l.again {
		h.forgetPlace()
	} else {
		h.keepsPages()
	}
	h.opened = true
	h.front.themed(l.theme)
	h.round()
	p.load()
	return p
}

func (p *page) load() {
	p.t.Helper()
	_, err := p.Goto(p.h.address(), playwright.PageGotoOptions{WaitUntil: playwright.WaitUntilStateCommit})
	require.NoError(p.t, err)
	// the first news are drawn, and what the page opens by itself with them
	p.until("window.rounds > 0")
	p.h.shows(p)
}

// back gives the page to the next test, and fails this one for an error in it.
func (p *page) back() {
	p.h.leaves(p)
	if p.t.Failed() {
		p.picture()
	} else {
		// it brings the page errors that are still on their way too
		_, _ = p.Evaluate("localStorage.clear()")
	}
	wrong := p.wrong()
	if len(wrong) > 0 {
		if sizes, err := p.Evaluate("(window.loops ?? []).join('\\n\\n')"); err == nil && sizes != "" {
			p.t.Logf("the sizes before each resize loop:\n%v", sizes)
		}
	}
	assert.Empty(p.t, wrong, "errors in the page")
	if p.t.Failed() || !p.leave() {
		pages.drop(p.tab)
		return
	}
	_ = p.wrong() // webkit tells of a request that the leave cut off as an error
	pages.give(p.tab)
}

func (p *page) picture() {
	// a test can have two pages
	name := filepath.Join(p.t.ArtifactDir(), fmt.Sprintf("page-%d.png", time.Now().UnixNano()))
	if _, err := p.Screenshot(playwright.PageScreenshotOptions{Path: &name}); err == nil {
		p.t.Logf("a picture of the page, kept with -artifacts: %s", name)
	}
}

// until waits until an expression is true. One that throws is not true yet.
func (p *page) until(expr string) {
	p.t.Helper()
	script := fmt.Sprintf(`async ([now, pause]) => {
  const end = performance.now() + %d;
  let failed = '';
  for (;;) {
    try { if (%s) return true; failed = ''; } catch (e) { failed = String(e); }
    if (performance.now() > end) return failed;
    window.nudge?.(now);
    now = false;
    await new Promise((done) => pause ? (window.later ?? setTimeout)(done, pause) : (window.frame ?? requestAnimationFrame)(done));
  }
}`, slice.Milliseconds(), expr)
	now, failed := true, ""
	began := time.Now()
	for end := began.Add(patience); time.Now().Before(end); now = false {
		pause := 0
		if time.Since(began) > time.Second {
			pause = int(longest.Milliseconds())
		}
		// a page that is just being loaded has nothing to say
		res, err := p.Evaluate(script, []any{now, pause})
		if res == true {
			return
		}
		failed, _ = res.(string)
		if err != nil {
			failed = err.Error()
		}
		p.h.round()
	}
	require.Failf(p.t, "it never came true", "%s\n%s", expr, failed)
}

// untilHere waits for something that is no matter of the page, such as a line in the record.
func (p *page) untilHere(what string, done func() bool) {
	p.t.Helper()
	require.True(p.t, p.waits(done), "it never came true: "+what)
}

// waits has the server and the page look for news until done, first often and then less so.
func (p *page) waits(done func() bool) bool {
	pause := step
	for end := time.Now().Add(patience); time.Now().Before(end); pause = min(pause*5/4, longest) {
		if done() {
			return true
		}
		p.h.round()
		_, _ = p.Evaluate("async (ms) => { window.nudge?.(true); await new Promise((done) => (window.later ?? setTimeout)(done, ms)); }", int(pause.Milliseconds()))
	}
	return false
}

// eval runs a script in the page.
func (p *page) eval(script string, args ...any) any {
	p.t.Helper()
	defer p.stirred.Store(true)
	res, err := p.Evaluate(script, args...)
	require.NoError(p.t, err, script)
	return res
}

// get is the value of an expression, as JSON has it.
func get[T any](p *page, expr string) (res T) {
	p.t.Helper()
	p.settles()
	value, err := p.Evaluate("JSON.stringify(" + expr + ") ?? 'null'")
	require.NoError(p.t, err, expr)
	text, _ := value.(string)
	require.NoError(p.t, json.Unmarshal([]byte(text), &res), "%s is %s", expr, text)
	return res
}

func (p *page) is(expr string) bool     { p.t.Helper(); return get[bool](p, "!!("+expr+")") }
func (p *page) str(expr string) string  { p.t.Helper(); return get[string](p, expr) }
func (p *page) num(expr string) float64 { p.t.Helper(); return get[float64](p, expr) }

// leadsAway is a press that opens an address in the browser of the user, which is gone again after it.
func (p *page) leadsAway(press func()) {
	p.t.Helper()
	press()
	p.untilHere("a page beside this one", func() bool { return len(p.Context().Pages()) > 1 })
	for _, other := range p.Context().Pages() {
		if other != p.Page {
			require.NoError(p.t, other.Close())
		}
	}
}

// each is an expression for every element of a CSS selector, where it is n.
func (p *page) each(selector, expr string) []string {
	p.t.Helper()
	return get[[]string](p, fmt.Sprintf("[...document.querySelectorAll(%s)].map((n) => String(%s))", quoted(selector), expr))
}

// texts are the words of every element of a CSS selector, those out of sight too.
func (p *page) texts(selector string) []string {
	p.t.Helper()
	return p.each(selector, "n.textContent")
}

// text are the words of the first element of a selector as they are on screen.
func (p *page) text(selector string) string {
	p.t.Helper()
	p.shows(selector, false)
	res, err := p.Locator(selector).First().InnerText()
	require.NoError(p.t, err)
	return strings.TrimSpace(res)
}

func (p *page) attr(selector, name string) string {
	p.t.Helper()
	res, err := p.Locator(selector).First().GetAttribute(name)
	require.NoError(p.t, err)
	return res
}

func (p *page) count(selector string) int {
	p.t.Helper()
	res, err := p.Locator(selector).Count()
	require.NoError(p.t, err)
	return res
}

// sees tells whether the first element of a selector can be seen now.
func (p *page) sees(selector string) bool {
	p.t.Helper()
	res, err := p.Locator(selector).First().IsVisible()
	require.NoError(p.t, err)
	return res
}

// shows waits until an element is there, and until it can be seen when that is asked for.
func (p *page) shows(selector string, seen bool) {
	p.t.Helper()
	require.True(p.t, p.waits(func() bool {
		found, err := p.QuerySelector(selector)
		if err != nil || found == nil {
			return false
		}
		visible, err := found.IsVisible()
		return !seen || err == nil && visible
	}), "it never showed: "+selector)
}

// waitFor waits until an element can be seen.
func (p *page) waitFor(selector string) { p.t.Helper(); p.shows(selector, true) }

// click presses an element as soon as it can be hit, with these keys held: Shift or Meta.
func (p *page) click(selector string, keys ...string) {
	p.t.Helper()
	p.hit(selector, func(x, y float64) error {
		for _, key := range keys {
			if err := p.tab.Keyboard().Down(key); err != nil {
				return err
			}
		}
		err := p.tab.Mouse().Click(x, y)
		for _, key := range keys {
			_ = p.tab.Keyboard().Up(key)
		}
		return err
	})
}

// tap is a finger on an element, for a page with touch.
func (p *page) tap(selector string) {
	p.t.Helper()
	p.hit(selector, func(x, y float64) error { return p.tab.Touchscreen().Tap(int(x), int(y)) })
}

func (p *page) hit(selector string, press func(x, y float64) error) {
	p.t.Helper()
	p.takes()
	require.True(p.t, p.waits(func() bool {
		own, err := p.QuerySelector(selector)
		if err != nil || own == nil {
			return false
		}
		at, err := own.Evaluate(spot)
		where, _ := at.([]any)
		if err != nil || len(where) != 2 {
			return false
		}
		require.NoError(p.t, press(number(where[0]), number(where[1])))
		// a page that is left by the press has nothing more to say
		landed, err := p.Evaluate("window.landed ? landed() : true")
		require.NotEqual(p.t, "lost", landed, "the page lost a press on "+selector)
		return err != nil || landed == true
	}), "it could not be pressed: "+selector)
}

func number(value any) float64 {
	if whole, ok := value.(int); ok {
		return float64(whole)
	}
	res, _ := value.(float64)
	return res
}

// press presses keys one after another, such as "ArrowUp" or "Control+s".
func (p *page) press(keys ...string) {
	p.t.Helper()
	for _, key := range keys {
		require.NoError(p.t, p.Keyboard().Press(key))
	}
}

// types types a text where the cursor is, a key for each letter. Type of the keyboard in playwright-go inserts the text
// without a key, and body itself takes no focus.
func (p *page) types(text string) {
	p.t.Helper()
	p.takes()
	p.typesAtOnce(text)
}

// fill puts a text into a field in place of what is there.
func (p *page) fill(selector, text string) {
	p.t.Helper()
	require.NoError(p.t, p.Locator(selector).First().Fill(text))
}

// pastes puts pictures and a text into the box, as from the clipboard.
func (p *page) pastes(pictures int, text string) {
	p.t.Helper()
	p.eval(`([n, text, png]) => {
  const data = new DataTransfer();
  for (let i = 0; i < n; i++) data.items.add(new File([Uint8Array.from(atob(png), (c) => c.charCodeAt(0))], 'image.png', { type: 'image/png' }));
  if (text) data.setData('text/plain', text);
  document.getElementById('box').dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }));
}`, []any{pictures, text, base64.StdEncoding.EncodeToString(png)})
}

func (p *page) focus(selector string) {
	p.t.Helper()
	require.NoError(p.t, p.Locator(selector).First().Focus())
}

func (p *page) size(width, height int) {
	p.t.Helper()
	require.NoError(p.t, p.SetViewportSize(width, height))
	p.stirred.Store(true)
	// the page has its new size a moment later while the browser is busy, and the styles for it with the next frame
	p.until(fmt.Sprintf("innerWidth === %d && innerHeight === %d", width, height))
	p.frames()
}

// frames waits until the browser has drawn the page twice.
func (p *page) frames() {
	p.t.Helper()
	p.eval("new Promise((done) => frame(() => frame(done)))")
}

// box is the text in the box.
func (p *page) box() string { p.t.Helper(); return p.str("document.getElementById('box').value") }

// said is the line under the box.
func (p *page) said() string { p.t.Helper(); return p.str("document.getElementById('said').innerText") }

// bound is the line over the box that says where a text goes, "" where the box itself tells it.
func (p *page) bound() string {
	p.t.Helper()
	return p.str("document.getElementById('bound').hidden ? '' : document.querySelector('#bound b').textContent")
}

func (p *page) title() string    { p.t.Helper(); return p.str(openTitle) }
func (p *page) titles() []string { p.t.Helper(); return p.texts(".task h3") }

// openTask opens the task with a title.
func (p *page) openTask(title string) {
	p.t.Helper()
	p.click(fmt.Sprintf(".task h3:text-is(%s)", quoted(title)))
	p.until(openTitle + " === " + quoted(title))
}

// rounds waits until the page has drawn the news twice, or that often: the first round can have begun before the call.
func (p *page) rounds(count ...int) {
	p.t.Helper()
	p.h.round()
	times := 2
	if len(count) > 0 {
		times = count[0]
	}
	ended := p.eval(fmt.Sprintf("Promise.race([more(%d).then(() => true), new Promise((done) => later(done, %d, false))])", times, patience.Milliseconds()))
	require.Equal(p.t, true, ended, "the page never had an answer to its rounds")
}

// quiet waits until the page has all it asked for and has drawn it. Every look at the page or at the record does that by
// itself, so a test needs it only before it does something outside of the page.
func (p *page) quiet() {
	p.t.Helper()
	p.stirred.Store(true)
	p.settles()
}

// settles is quiet, and costs next to nothing for a page that is ready already.
func (p *page) settles() {
	p.t.Helper()
	p.ready(func(held string) string {
		return fmt.Sprintf("window.quiet?.(%s, %d, %t) ?? []", held, slice.Milliseconds(), p.stirred.Swap(false))
	})
}

// takes waits until the page takes a press, which it does not while a change is on its way.
func (p *page) takes() {
	p.t.Helper()
	p.ready(func(held string) string {
		return fmt.Sprintf("window.takes?.(%s, %d) ?? []", held, slice.Milliseconds())
	})
}

func (p *page) ready(asks func(held string) string) {
	p.t.Helper()
	var waits any
	var err error
	for end := time.Now().Add(patience); time.Now().Before(end); {
		// what a test holds back can change meanwhile
		held, _ := json.Marshal(p.h.front.heldBack())
		waits, err = p.Evaluate(asks(string(held)))
		// one that is being loaded has no scripts for a moment
		if left, _ := waits.([]any); err == nil && len(left) == 0 || p.IsClosed() {
			return
		}
	}
	require.Fail(p.t, "the page never had an answer", "%v %v", waits, err)
}

// typesAtOnce types as another program does, without a wait for the page.
func (p *page) typesAtOnce(text string) {
	p.t.Helper()
	require.NoError(p.t, p.tab.Locator("body").PressSequentially(text))
}

// Mouse, Keyboard and Locator are those of the browser, for a page that is ready for them.
func (p *page) Mouse() playwright.Mouse       { p.t.Helper(); p.takes(); return p.tab.Mouse() }
func (p *page) Keyboard() playwright.Keyboard { p.t.Helper(); p.takes(); return p.tab.Keyboard() }
func (p *page) Locator(selector string, options ...playwright.PageLocatorOptions) playwright.Locator {
	p.t.Helper()
	p.settles()
	return p.tab.Locator(selector, options...)
}

// noNews has the page draw nothing new while steps run which need what is on screen to stay.
func (p *page) noNews(steps func()) {
	p.t.Helper()
	const state = "/api/state"
	p.quiet() // the page can have asked by itself too
	release := p.h.front.hold(state)
	defer release()
	// what a round had asked for before is still drawn
	p.untilHere("a round is held", func() bool { return p.h.front.holding(state) > 0 })
	p.quiet() // the round before reads an open prompt after its news
	steps()
}

// saves waits until the record has the texts of the page and its place, which goes with a round.
func (p *page) saves() {
	p.t.Helper()
	p.rounds()
	p.quiet()
}

// reload loads the page again, once its texts and its place are saved.
func (p *page) reload() {
	p.t.Helper()
	p.saves()
	p.eval("halt()")
	p.load()
}

// standsAt stops the time of the page until its next load.
func (p *page) standsAt(at time.Time) {
	p.t.Helper()
	p.eval(`(at) => {
  const real = window.real ??= Date;
  window.Date = class extends real { constructor(...args) { super(...(args.length ? args : [at])); } static now() { return at; } };
}`, float64(at.UnixMilli())) // playwright hands no int64 on
}

// noon is twelve o'clock today, or that many days before.
func noon(daysAgo ...int) time.Time {
	y, m, d := time.Now().Date()
	if len(daysAgo) > 0 {
		d -= daysAgo[0]
	}
	return time.Date(y, m, d, 12, 0, 0, 0, time.Local)
}

// menu opens the menu of an element with a right click and gives its entries. What an entry copies is window.copied.
func (p *page) menu(selector string) []string {
	p.t.Helper()
	p.waitFor(selector)
	// a row that a change before this still moves would leave the click beside it
	p.rounds()
	p.hit(selector, p.rightClick)
	return p.texts("#menu:not([hidden]) button span")
}

// rightClick waits for its end: webkit can tell the page of one after the call has returned.
func (p *page) rightClick(x, y float64) error {
	p.t.Helper()
	p.eval("() => { window.asked = false; }")
	err := p.tab.Mouse().Click(x, y, playwright.MouseClickOptions{Button: playwright.MouseButtonRight})
	p.until("window.asked")
	return err
}

// choose presses an entry of the open menu.
func (p *page) choose(entry string) {
	p.t.Helper()
	p.click(fmt.Sprintf("#menu button:has(span:text-is(%s))", quoted(entry)))
	assert.False(p.t, p.sees("#menu"), "the menu is closed")
}

// asks is what the page sends to a path as something is pressed, once it has its answer.
func (p *page) asks(path string, press func()) map[string]any {
	p.t.Helper()
	before := len(p.h.front.posts(path))
	press()
	p.untilHere("a request to "+path, func() bool { return len(p.h.front.posts(path)) > before })
	p.quiet()
	return p.h.front.posts(path)[before]
}

// phone is a page as the app on a phone shows it.
var phone = look{width: 390, height: 698, touch: true}

// fitsAFinger fails for what a finger cannot hit or not reach on a phone.
func (p *page) fitsAFinger() {
	p.t.Helper()
	assert.Empty(p.t, p.eval(`() => [...document.querySelectorAll('button, [role=button], label.choice, .skill, .field:not(.ask *)')].filter((e) => e.checkVisibility())
  .map((e) => [e.id || e.className, e.getBoundingClientRect()])
  .filter(([, r]) => r.width < 44 || r.height < 44 || r.left < 0 || r.right > innerWidth + .5).map(([name, r]) => name + ' ' + r.width + 'x' + r.height)`))
	assert.True(p.t, p.is("document.documentElement.scrollWidth === innerWidth"), "nothing is wider than the screen")
}

func quoted(text string) string {
	data, _ := json.Marshal(text)
	return strings.NewReplacer(`\u003c`, "<", `\u003e`, ">", `\u0026`, "&").Replace(string(data))
}

// hears collects the addresses the page asks for from now on, also at other hosts.
func (p *page) hears() (asked func() []string) {
	var mu sync.Mutex
	all := []string{}
	hear := func(r playwright.Request) {
		mu.Lock()
		defer mu.Unlock()
		all = append(all, r.URL())
	}
	p.OnRequest(hear)
	p.t.Cleanup(func() { p.RemoveListener("request", hear) })
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(all)
	}
}
