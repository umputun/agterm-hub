//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/mxschmitt/playwright-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	client "github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	cardOn   = "document.querySelector('#ask form.decisions') !== null"
	cardGone = "document.querySelector('#ask .review, #ask .opens, #ask form') === null"
	cardSaid = "(document.querySelector('#ask .note.err')?.textContent ?? '')"
	atAnswer = "document.activeElement.name + '=' + document.activeElement.value"
	// which question of a card is open, from 1
	openAsk = "[...document.querySelectorAll('#ask fieldset')].findIndex((g) => g.querySelector('.choice').offsetParent) + 1"
	// the lines of the other ones: the place, the question, its answer and the key that leads there
	foldedAsks = `[...document.querySelectorAll('#ask .fold')].filter((n) => n.offsetParent)
  .map((n) => [n.firstChild.textContent, ...[...n.children].map((c) => c.textContent)].join('|'))`
	keysSay   = "document.querySelector('#ask .hint.keys').innerText.split('↵ ')[1].trim()"
	pickFirst = "Pick an answer first"
	tickedAsk = `[...document.querySelectorAll('#ask input:checked')].map((n) => n.closest('.choice').querySelector('span').firstChild.textContent)`
	typedAsk  = "[...document.querySelectorAll('#ask input[type=text]')].map((n) => n.value).join('')"
	inPanel   = `((n, at) => n.top >= at.top && n.bottom <= at.bottom + 1)(
  ...['#ask .now-asked', '#talk'].map((s) => document.querySelector(s).getBoundingClientRect()))`
)

// releaseCards are three questions of a review about one release, with a remark between them.
func releaseCards() []agtermtest.Card {
	parts := decide(11, "Which parts?", "docs", "tests")
	parts.Multi, parts.Options[0].Checked = true, true
	return []agtermtest.Card{decide(5, "Merge `it`?", "Hold: no post", "Merge with `squash` (Recommended): one commit"),
		remark(5, "not sure"), parts, decide(0, "What name?")}
}

// planCards are two questions of a review, the second with boxes to tick.
func planCards() []agtermtest.Card {
	parts := decide(0, "Which parts?", "docs", "tests")
	parts.Multi = true
	return []agtermtest.Card{decide(0, "Merge `it`?", "Hold", "Merge (Recommended)"), parts}
}

// decides has the session of task three wait with a review that asks these, or releaseCards, and opens its task.
func (p *page) decides(cards ...agtermtest.Card) (id string) {
	p.t.Helper()
	if cards == nil {
		cards = releaseCards()
	}
	return p.decidesOn(cards, nil)
}

// decidesOn is decides for a review that has answers of the user already.
func (p *page) decidesOn(cards []agtermtest.Card, replies map[string]agtermtest.Reply) (id string) {
	p.t.Helper()
	id = p.h.review("S3", agtermtest.Review{Title: "Release plan", Cards: cards, Replies: replies})
	p.openTask("three")
	p.until(cardOn + " && document.getElementById('ask').getBoundingClientRect().top >= 0")
	return id
}

// inWords is what a card holds in one line: the answers that are ticked, "none" and the user's own words.
func inWords(r agtermtest.Reply) string {
	res := append([]string{}, r.Picks...)
	if r.None {
		res = append(res, "[none]")
	}
	if r.Text != "" {
		res = append(res, fmt.Sprintf("%q", r.Text))
	}
	return strings.Join(res, ", ")
}

// answersOf are the answers by the ids of their cards.
func answersOf(replies map[string]agtermtest.Reply) map[string]string {
	res := map[string]string{}
	for id, one := range replies {
		res[id] = inWords(one)
	}
	return res
}

// kept are the answers on a review that is still open.
func (h *hub) kept(id string) map[string]string {
	h.t.Helper()
	r, ok := h.app.Review(id)
	require.True(h.t, ok)
	require.Equal(h.t, "open", r.State)
	return answersOf(r.Replies)
}

func pickOf(labels ...string) agtermtest.Reply { return agtermtest.Reply{Picks: labels} }

// answersThere has the user leave these answers on the review itself, in place of all others there.
func (h *hub) answersThere(id string, replies map[string]agtermtest.Reply) {
	h.t.Helper()
	h.app.ChangeReview(id, func(r *agtermtest.Review) {
		r.Replies = map[string]agtermtest.Reply{}
		maps.Copy(r.Replies, replies)
	})
	h.round()
}

// putsAside has the user press Later in a review that is open over the hub.
func (h *hub) putsAside(id string) {
	h.t.Helper()
	require.Equal(h.t, id, h.overHub())
	_, err := client.New(h.app.Socket()).PutReviewAside(h.t.Context(), id)
	require.NoError(h.t, err)
	h.round()
}

// isTicked waits until the card has these answers and no others.
func (p *page) isTicked(labels ...string) {
	p.t.Helper()
	p.until(fmt.Sprintf("JSON.stringify(%s) === %s", tickedAsk, quoted(p.json(labels))))
}

func (p *page) json(value any) string {
	p.t.Helper()
	res, err := json.Marshal(value)
	require.NoError(p.t, err)
	return string(res)
}

// says waits for what the card says of the last press.
func (p *page) says(text string) {
	p.t.Helper()
	p.until(cardSaid + " === " + quoted(text))
}

// isPutAside waits until the row of a task says so.
func (p *page) isPutAside(title string) {
	p.t.Helper()
	p.until(fmt.Sprintf("[...document.querySelectorAll('.task')].some((n) => n.querySelector('h3').textContent === %s && n.textContent.includes('Put aside'))", quoted(title)))
}

func TestDecisions_AreAnsweredInTheCard(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	id := p.decides()
	assert.Equal(t, []string{"Merge |The fix works.", "Which parts?|Two parts are left.", "What name?|"},
		p.each("#ask fieldset", "n.querySelector('.lead').firstChild.textContent + '|' + (n.querySelector('.context')?.textContent.trim() ?? '')"))
	assert.Equal(t, []string{"Merge with squashrecommendedone commit", "Holdno post", "Something else"},
		p.texts("#ask fieldset:first-of-type .choice > span"))
	assert.Equal(t, []string{"docs"}, get[[]string](p, tickedAsk))
	p.press("Meta+Enter")
	p.until(cardSaid + ".startsWith('" + pickFirst + "')")
	p.press("Alt+Digit1")
	p.click("#ask .choice >> text=None of these")
	p.press("ArrowRight")
	p.click("#ask .choice >> text=Your answer")
	p.types("second one")
	p.press("Meta+Enter")
	assert.Equal(t, map[string]string{"A1": "Merge with `squash`", "A3": "[none]", "A4": `"second one"`}, answersOf(h.submitted(id)))
}

func TestDecisions_EnterOpensTheReviewWithWhatWasPicked(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.size(1100, 1000)
	id := p.decides()
	p.press("Alt+Digit2")
	p.click("#ask .choice >> text=tests")
	p.press("Enter")
	p.untilHere("the review is over the hub", func() bool { return h.overHub() == id })
	kept := map[string]agtermtest.Reply{"A1": pickOf("Hold"), "A3": pickOf("docs", "tests")}
	assert.Equal(t, answersOf(kept), h.kept(id))

	kept["A4"] = agtermtest.Reply{Text: "two\nlines"}
	h.answersThere(id, kept)
	h.putsAside(id)
	p.until("document.getElementById('ask').dataset.name.startsWith('Put aside')")
	const name = "document.querySelector('#ask fieldset:last-of-type input[type=text]').value"
	p.until(name + " === 'two lines'")
	assert.Equal(t, []string{"Hold", "docs", "tests", "Your answer"}, get[[]string](p, tickedAsk))
	p.quiet()
	// the first press on the button did nothing, as a line over it was taller until then
	p.click("#ask .decide")
	assert.Equal(t, answersOf(kept), answersOf(h.submitted(id)))
}

func TestDecisions_APickTakenBackOnTheReviewIsGoneFromTheCard(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	id := p.decides()
	p.press("Alt+Digit2", "Enter")
	p.untilHere("the review is over the hub", func() bool { return h.overHub() == id })
	h.answersThere(id, map[string]agtermtest.Reply{"A3": pickOf("docs")})
	h.putsAside(id)
	p.until("document.querySelector('#ask fieldset:first-of-type input:checked') === null")
	assert.Equal(t, []string{"docs"}, get[[]string](p, tickedAsk))
}

func TestDecisions_ACardShowsOneQuestionAndLeadsThroughAllOfThem(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	id := p.decides()
	shows := func(open float64, folded ...string) {
		t.Helper()
		assert.InDelta(t, open, p.num(openAsk), 0)
		if folded != nil {
			assert.Equal(t, folded, get[[]string](p, foldedAsks))
		}
	}
	const one, two, three = "1 of 3|Merge it?|Merge with squash", "2 of 3|Which parts?|docs", "3 of 3|What name?|"
	shows(1, two+"|→", three+"|")
	p.press("Meta+Enter")
	p.until(cardSaid + " !== ''")
	p.click("#ask .choice >> text=Merge with")
	shows(2, one+"|←", three+"|→")
	assert.Empty(t, p.str("document.querySelector('#ask .note').textContent"))
	p.click("#ask .choice >> text=tests")
	shows(2)
	p.press("Meta+Enter")
	shows(3, one+"|", two+", tests|←")
	p.click("#ask .choice >> text=Your answer")
	p.types("v2")
	p.press("ArrowLeft")
	shows(3)
	p.click("#ask .fold >> nth=0")
	shows(1, two+", tests|→", three+"v2|")
	p.click("#ask .decide")
	assert.Equal(t, map[string]string{"A1": "Merge with `squash`", "A3": "docs, tests", "A4": `"v2"`}, answersOf(h.submitted(id)))
}

func TestDecisions_TheArrowsTurnTheQuestions(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.decides()
	for i, step := range []struct {
		key   string
		open  float64
		focus string
	}{
		{"ArrowLeft", 1, ""}, {"ArrowRight", 2, "d1"}, {"ArrowRight", 3, "d2"}, {"ArrowRight", 3, "d2"}, {"ArrowUp", 2, "d1"},
		{"ArrowDown", 3, "d2"}, {"ArrowLeft", 2, "d1"}, {"ArrowLeft", 1, "d0"}, {"ArrowLeft", 1, "d0"},
	} {
		p.press(step.key)
		assert.InDelta(t, step.open, p.num(openAsk), 0, "%s, press %d", step.key, i+1)
		assert.Equal(t, step.focus, p.str("document.activeElement.name || ''"), "%s, press %d", step.key, i+1)
	}
	assert.Equal(t, "to-tasks", p.str("document.querySelector('.tab.on').id"))
	assert.Equal(t, []string{"docs"}, get[[]string](p, tickedAsk))
}

func TestDecisions_TheFirstKeysLeadFromTheBoxToTheAnswers(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.review("S3", agtermtest.Review{Cards: releaseCards()})
	p.until("!document.getElementById('attention').hidden")
	for _, key := range []string{"ArrowDown", "ArrowUp"} {
		p.press("Tab")
		p.until(cardOn + " && document.getElementById('ask').getBoundingClientRect().top >= 0")
		p.press(key)
		assert.Equal(t, []string{"three", "d0=1"}, []string{p.title(), p.str(atAnswer)}, key)
		p.press("ArrowDown")
		assert.Equal(t, "d0=0", p.str(atAnswer), key)
		p.press("Escape")
		p.until(formOff)
	}
}

func TestDecisions_EnterGoesToTheAnswersBeforeItOpensTheReview(t *testing.T) {
	// it opened the review over a card nobody had read
	h := newHub(t)
	p, _, _, _ := h.three()
	id := p.decides()
	shown := func() []any {
		return []any{p.str(keysSay), p.is("document.querySelector('#ask .opens kbd').offsetParent")}
	}
	assert.Equal(t, []any{"goes to the answers", false}, shown())
	p.press("Enter")
	p.quiet()
	assert.Equal(t, []any{"opens the review", true}, shown())
	assert.Equal(t, []string{"d0=1", "", "docs"}, append([]string{p.str(atAnswer), h.overHub()}, get[[]string](p, tickedAsk)...))
	p.press("Enter")
	p.untilHere("the review is over the hub", func() bool { return h.overHub() == id })
	h.kept(id)
}

func TestDecisions_OneQuestionHasTheSameKeys(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	id := p.decides(decide(5, "Go?", "yes", "no"))
	p.press("Alt+Digit2")
	p.eval("document.activeElement.blur()")
	p.press("Enter")
	p.quiet()
	assert.Equal(t, []string{"d0=1", ""}, []string{p.str(atAnswer), h.overHub()})
	// a click on an answer that is ticked already puts the cursor there too
	p.eval("document.activeElement.blur()")
	p.click("#ask .choice >> text=yes")
	p.eval("document.activeElement.blur()")
	p.click("#ask .choice >> text=yes")
	p.press("Enter")
	p.untilHere("the review is over the hub", func() bool { return h.overHub() == id })
}

func TestDecisions_TabGoesOnToTheNextTask(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.review("S1", agtermtest.Review{Cards: releaseCards()})
	h.review("S3", agtermtest.Review{Title: "Second"})
	p.until("document.getElementById('attention').textContent.startsWith('2')")
	for _, title := range []string{"one", "three", "one"} {
		p.press("Tab")
		p.until(openTitle + " === " + quoted(title) + " && document.getElementById('ask').dataset.review")
		if title == "one" {
			p.until(cardOn)
			p.press("Enter")
			assert.Equal(t, "d0", p.str("document.activeElement.name"))
		}
	}
}

func TestDecisions_TabLeavesTheCursorInTheOnlyCardAndInWordsHalfTyped(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.decides()
	p.press("Enter", "Tab")
	assert.Equal(t, "d0", p.str("document.activeElement.name"))
	h.review("S1", agtermtest.Review{Title: "Second"})
	p.until("document.getElementById('attention').textContent.startsWith('2')")
	p.press("Alt+Digit3")
	p.types("too")
	p.press("Tab")
	p.types(" small")
	assert.Equal(t, []string{"three", "too small"}, []string{p.title(), p.str("document.querySelector('#ask .now-asked input[type=text]').value")})
}

func TestDecisions_AFieldOfTheCardTakesWordsAndNeverOpensTheReview(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	id := p.decides()
	p.press("Enter", "ArrowDown", "ArrowDown")
	assert.Equal(t, "d0=text", p.str(atAnswer))
	assert.False(t, p.is("document.activeElement.checked"))
	p.press("Space")
	p.until("document.activeElement.type === 'text'")
	assert.Equal(t, "goes to the answers", p.str(keysSay))
	p.types("later")
	assert.Equal(t, "later", p.str("document.querySelector('#ask .now-asked input[type=text]').value"))
	p.press("Enter")
	assert.InDelta(t, 2, p.num(openAsk), 0)

	p.click("#ask fieldset:last-of-type .fold")
	p.click("#ask fieldset:last-of-type .choice")
	p.types("v2")
	p.press("Enter")
	p.quiet()
	assert.Empty(t, h.overHub())
	assert.Empty(t, h.kept(id)["A4"])
	p.click("#ask .opens .send")
	p.untilHere("the review is over the hub", func() bool { return h.overHub() == id })
	assert.Equal(t, map[string]string{"A1": `"later"`, "A3": "docs", "A4": `"v2"`}, h.kept(id))
}

func TestDecisions_TheSecondClickOfTwoAnswersNothingInTheNextQuestion(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.decides()
	twice := playwright.PageClickOptions{ClickCount: new(2)}
	require.NoError(t, p.Click("#ask fieldset:first-of-type .choice >> nth=1", twice))
	assert.InDelta(t, 2, p.num(openAsk), 0)
	assert.Equal(t, []string{"d00", "d10"}, get[[]string](p, ticked))
	require.NoError(t, p.Click("#ask .now-asked .choice >> nth=1", twice))
	assert.Equal(t, []string{"d00", "d10"}, get[[]string](p, ticked))
}

func TestDecisions_ATallQuestionIsTurnedToAtItsStart(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.size(1000, 420)
	var ways []string
	for n := range 6 {
		ways = append(ways, fmt.Sprintf("way %d: %s", n, strings.Repeat("word ", 60)))
	}
	p.decides(decide(5, "Short?", "yes", "no"), decide(11, "Long? "+strings.Repeat("Why it matters. ", 60), ways...))
	p.press("Alt+Digit1")
	p.quiet()
	assert.InDelta(t, 2, p.num(openAsk), 0)
	assert.InDelta(t, 8, p.num("document.querySelector('#ask .now-asked').getBoundingClientRect().top - document.getElementById('talk').getBoundingClientRect().top"), 2)
}

func TestDecisions_ALaterQuestionOpensInViewUnderTheLinesOfMany(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.size(1000, 420)
	var parts []agtermtest.Card
	for n := range 12 {
		parts = append(parts, decide(5, fmt.Sprintf("Part %d?", n), "yes", "no"))
	}
	p.decides(parts...)
	for range 11 {
		p.press("ArrowRight")
	}
	inView := func(how string) {
		t.Helper()
		p.quiet()
		assert.InDelta(t, 12, p.num(openAsk), 0, how)
		assert.True(t, p.is(inPanel), how)
	}
	inView("turned to")
	p.openTask("one")
	p.until(formOff)
	p.openTask("three")
	p.until(formOn)
	inView("come back to")
	assert.Equal(t, "The fix works.", p.text("#ask .now-asked .context"))
	assert.True(t, p.is("document.getElementById('jump-to').hidden"))
	p.press("Alt+Digit1")
	assert.Equal(t, []string{"d110"}, get[[]string](p, ticked))
}

func TestDecisions_NoneOfTheseKeepsTheUsersWords(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	id := p.decides()
	p.click("#ask fieldset:nth-of-type(1) .choice")
	p.click("#ask fieldset:nth-of-type(3) .fold")
	p.click("#ask fieldset:nth-of-type(3) .choice")
	p.types("v2")
	p.click("#ask fieldset:nth-of-type(2) .fold")
	p.click("#ask fieldset:nth-of-type(2) .choice >> text=Something else")
	p.types("too small")
	p.click("#ask .choice >> text=None of these")
	assert.Equal(t, []string{"d1none", "d1text"}, get[[]string](p, ticked)[1:3])
	p.click("#ask .decide")
	assert.Equal(t, `[none], "too small"`, answersOf(h.submitted(id))["A3"])
}

func TestDecisions_NeverGoToTheReviewThatTookThePlaceOfTheirs(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	id := p.decides(decide(5, "Merge `it`?", "Hold", "Merge"))
	p.press("Alt+Digit2")
	p.marksWord("#ask .opens")
	h.app.EndReview(id, false)
	other := h.review("S3", agtermtest.Review{Title: "Release plan", Cards: []agtermtest.Card{decide(5, "Delete `it`?", "Hold", "Merge")}})
	p.rounds()
	assert.Contains(t, p.text("#ask legend"), "Merge")
	p.press("Meta+Enter")
	p.until(cardSaid + " !== ''")
	p.eval("document.activeElement.blur()")
	p.press("Enter")
	p.quiet()
	assert.Empty(t, h.kept(other))
	assert.Empty(t, h.overHub())
}

func TestDecisions_APathInAnAnswerIsNoLinkAndPicksIt(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.decides(decide(5, "Where?", "In /tmp/plan.md", "Nowhere"))
	p.click("#ask .decide")
	p.until(cardSaid + " !== '' && document.activeElement.name === 'd0'")
	p.quiet()
	assert.Equal(t, "d0", p.str("document.activeElement.name"))
	assert.Zero(t, p.count("#ask .choice a"))
	p.click("#ask .choice >> text=In /tmp/plan.md")
	assert.Equal(t, []string{"d00"}, get[[]string](p, ticked))
}

func TestDecisions_ThatComeAfterTheShortCardHaveToBeSeen(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.size(1000, 420)
	h.app.Fail(agtermtest.Fault{Cmd: "review.show", Times: -1, Refuse: "it cannot be read"})
	h.review("S3", agtermtest.Review{Title: "Release plan", Cards: releaseCards()})
	p.openTask("three")
	p.until("document.querySelector('#ask .send') !== null")
	assert.Zero(t, p.count("#ask form"))
	h.app.Recover()
	p.until(cardOn)
	p.until("document.getElementById('ask').getBoundingClientRect().top >= document.getElementById('talk').getBoundingClientRect().top - 1")
}

func TestDecisions_FitAPhone(t *testing.T) {
	h := newHub(t)
	h.trio()
	p := h.open(phone)
	h.review("S3", agtermtest.Review{Title: "Release plan", Cards: releaseCards()})
	p.tap(".task h3:text-is('three')")
	p.until(cardOn)
	p.fitsAFinger()
	p.tap("#ask fieldset:nth-of-type(2) .fold")
	assert.InDelta(t, 2, p.num(openAsk), 0)
	p.fitsAFinger()
	p.tap("#ask fieldset:nth-of-type(1) .fold")
	p.tap("#ask fieldset:nth-of-type(1) .choice")
	assert.Equal(t, []string{"d01", "d10"}, get[[]string](p, ticked))
}

const (
	changedThere = "Your answers changed on the page meanwhile, look at them here once more"
	newerStays   = changedThere + ". Your newer answer on the review stays"
)

func TestDecisions_WhatWasBegunStaysAsTheReviewChanges(t *testing.T) {
	// a note written on the review drew the card anew without what was not submitted yet
	h := newHub(t)
	p, _, _, _ := h.three()
	id := p.decides(planCards()...)
	p.click("#ask .choice >> text=Hold")
	p.click("#ask .choice >> text=docs")
	p.click("#ask fieldset:last-of-type .choice >> text=Something else")
	p.types("wait ")
	h.app.ChangeReview(id, func(r *agtermtest.Review) { r.Notes = []agtermtest.Note{{Text: "a note"}} })
	p.until("document.querySelector('#ask .decisions').textContent.includes('1 note of yours')")
	p.isTicked("Hold", "docs", "Something else")
	assert.Equal(t, "wait ", p.str(typedAsk))
	p.types("for the build")
	assert.Equal(t, "wait for the build", p.str(typedAsk))
	h.answersThere(id, map[string]agtermtest.Reply{"A2": pickOf("tests")})
	p.isTicked("Hold", "tests")
	assert.Equal(t, []string{"", ""}, []string{p.str(typedAsk), p.str(cardSaid)})
}

func TestDecisions_ARefusalKeepsWhatWasPickedAndSaysWhy(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	id := p.decides(planCards()...)
	p.click("#ask .choice >> text=Hold")
	p.click("#ask .choice >> text=docs")
	p.noNews(func() {
		h.answersThere(id, map[string]agtermtest.Reply{"A2": pickOf("tests")})
		p.click("#ask .decide")
		p.untilHere("the submit is refused", func() bool { return len(h.front.posts("/api/decide")) == 1 })
	})
	p.isTicked("Hold", "tests")
	p.says(newerStays)
	h.kept(id)
	for _, newer := range [][]string{{}, {"docs"}, {}, {"tests"}} {
		h.answersThere(id, map[string]agtermtest.Reply{"A2": pickOf(newer...)})
		p.isTicked(append([]string{"Hold"}, newer...)...)
	}
	p.quiet()
	p.click("#ask .decide")
	assert.Equal(t, map[string]string{"A1": "Hold", "A2": "tests"}, answersOf(h.submitted(id)))
	p.until(cardGone)
}

func TestDecisions_ACardThatChangedBeforeTheRefusalKeepsWhatWasPicked(t *testing.T) {
	// news between a press and its answer drew the card from the review alone
	h := newHub(t)
	p, _, _, _ := h.three()
	id := p.decides(planCards()...)
	p.click("#ask .choice >> text=Hold")
	p.click("#ask .choice >> text=docs")
	release := h.front.hold("/api/decide")
	defer release()
	p.click("#ask .decide")
	p.untilHere("the submit is on its way", func() bool { return h.front.holding("/api/decide") > 0 })
	h.answersThere(id, map[string]agtermtest.Reply{"A2": pickOf("tests")})
	p.isTicked("Hold", "tests")
	release()
	p.says(newerStays)
	p.isTicked("Hold", "tests")
	h.kept(id)
}

func TestDecisions_ACardThatWentBeforeTheRefusalLeavesNothingBehind(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	id := p.decides(planCards()...)
	p.click("#ask .choice >> text=Hold")
	p.click("#ask .choice >> text=docs")
	release := h.front.hold("/api/decide")
	defer release()
	p.click("#ask .decide")
	p.untilHere("the submit is on its way", func() bool { return h.front.holding("/api/decide") > 0 })
	h.app.EndReview(id, false)
	p.until(cardGone)
	release()
	p.until("document.getElementById('said').innerText === 'This review is not open in its session any more'")
	assert.Zero(t, p.num("[...document.querySelectorAll('#ask > *')].filter((n) => n.id !== 'field').length"))
}

func TestDecisions_PicksOlderThanTheReviewAreNotBroughtBack(t *testing.T) {
	for _, press := range []string{"#menu button:has-text('Put the review aside')", "#ask .opens .send"} {
		t.Run(press, func(t *testing.T) {
			h := newHub(t)
			p, _, _, _ := h.three()
			id := p.decides(planCards()...)
			p.click("#ask .choice >> text=Hold")
			if strings.HasPrefix(press, "#menu") {
				p.menu(rowTitled("three"))
			}
			// the server has a newer answer than the page, as between two rounds
			p.noNews(func() {
				h.answersThere(id, map[string]agtermtest.Reply{"A2": pickOf("tests")})
				p.click(press)
				p.untilHere("the press is there", func() bool { return len(h.front.posts("/api/aside"))+len(h.front.posts("/api/review")) == 1 })
			})
			p.isTicked("tests")
			p.quiet()
			p.isTicked("tests")
			assert.Equal(t, map[string]string{"A2": "tests"}, h.kept(id))
		})
	}
}

func TestDecisions_PicksTheServerLeftOutAreGoneAfterNewsDuringThePressToo(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	id := p.decides(planCards()...)
	p.click("#ask .choice >> text=Hold")
	release := h.front.hold("/api/review")
	defer release()
	p.click("#ask .opens .send")
	p.untilHere("the press is on its way", func() bool { return h.front.holding("/api/review") > 0 })
	h.answersThere(id, map[string]agtermtest.Reply{"A2": pickOf("tests")})
	p.isTicked("Hold", "tests")
	release()
	p.isTicked("tests")
	assert.Equal(t, id, h.overHub())
}

func TestDecisions_PicksStayWhileSelectedTextHoldsTheCardBack(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	id := p.decides(planCards()...)
	p.click("#ask .choice >> text=Hold")
	p.eval("document.activeElement.blur()")
	p.marksWord("#ask .review")
	h.answersThere(id, nil)
	p.rounds()
	p.eval("document.querySelector('#ask .opens .send').click()")
	p.untilHere("the review is over the hub", func() bool { return h.overHub() == id })
	p.quiet()
	p.isTicked("Hold")
	assert.Equal(t, map[string]string{"A1": "Hold"}, h.kept(id))
}

func TestDecisions_ACardThatIsNotOpenFollowsItsReview(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	id := p.decides(planCards()...)
	p.click("#ask .choice >> text=Hold")
	p.click("#ask .choice >> text=docs")
	p.openTask("one")
	for _, given := range []map[string]agtermtest.Reply{{"A2": pickOf("tests")}, {}} {
		h.answersThere(id, given)
		p.rounds()
	}
	p.menu(rowTitled("three"))
	p.choose("Put the review aside")
	p.isPutAside("three")
	p.quiet()
	p.openTask("three")
	p.until(cardOn)
	p.isTicked("Hold")
	assert.Equal(t, map[string]string{"A1": "Hold"}, h.kept(id))
}

func TestDecisions_ARefusalStaysOnTheCardOfItsTask(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	id := p.decides(planCards()...)
	p.click("#ask .choice >> text=Hold")
	p.click("#ask fieldset:last-of-type .choice >> text=Something else")
	p.types("the docs")
	p.noNews(func() {
		h.answersThere(id, nil)
		p.press("Meta+Enter")
		p.untilHere("the submit is refused", func() bool { return len(h.front.posts("/api/decide")) == 1 })
	})
	p.quiet()
	p.rounds()
	p.says(changedThere)
	p.isTicked("Hold", "Something else")
	p.openTask("one")
	p.types("go on")
	p.press("Enter")
	p.until("document.getElementById('box').value === ''")
	p.quiet()
	assert.Zero(t, p.count("#said.err"))
}

func TestDecisions_AnAnswerThatComesInUnderAPressOnSubmitIsNotSubmitted(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	id := p.decidesOn(planCards(), map[string]agtermtest.Reply{"A1": pickOf("Hold"), "A2": pickOf("docs")})
	p.holdsDown("#ask .decide")
	h.answersThere(id, map[string]agtermtest.Reply{"A1": pickOf("Merge"), "A2": pickOf("docs")})
	p.rounds()
	p.letsGo()
	p.says(changedThere)
	h.kept(id)
}

func TestDecisions_NoAnswerIsAskedForThatTheReviewHasByNow(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	id := p.decides(planCards()...)
	p.click("#ask .choice >> text=Hold")
	p.press("Meta+Enter")
	p.until(cardSaid + ".startsWith('" + pickFirst + "')")
	h.answersThere(id, map[string]agtermtest.Reply{"A2": pickOf("tests")})
	p.isTicked("Hold", "tests")
	assert.Empty(t, p.str("document.querySelector('#ask .note').textContent"))
}

// scrollsToTheStart leaves the open task at the start of its conversation.
func (p *page) scrollsToTheStart() {
	p.t.Helper()
	p.eval("document.getElementById('talk').scrollTop = 0")
	p.quiet()
}

// talksLong gives the task of a session a conversation taller than its panel.
func (h *hub) talksLong(session string) {
	h.t.Helper()
	for i := range 40 {
		h.claude(session).run("stage", "analyzing", fmt.Sprintf("Line %d", i))
	}
}

func TestDecisions_ThatChangedWhileSelectedTextHeldTheCardAreSeenBeforeASubmit(t *testing.T) {
	h := newHub(t)
	h.trio()
	h.talksLong("S3")
	p := h.open()
	id := p.decidesOn(planCards(), map[string]agtermtest.Reply{"A1": pickOf("Hold"), "A2": pickOf("docs")})
	p.until("document.getElementById('talk').scrollHeight > 1.5 * document.getElementById('talk').clientHeight")
	const got = "[...document.querySelectorAll('#ask .got')].map((n) => n.textContent).join()"
	before := p.str(got)
	assert.Equal(t, "Hold,docs", before)
	for _, now := range [][2]string{{"Merge", "docs"}, {"Merge", "tests"}} {
		p.scrollsToTheStart()
		p.eval("document.activeElement.blur(); getSelection().selectAllChildren(document.querySelector('#ask .review'))")
		h.answersThere(id, map[string]agtermtest.Reply{"A1": pickOf(now[0]), "A2": pickOf(now[1])})
		p.rounds()
		assert.Equal(t, before, p.str(got))
		h.app.Fail(agtermtest.Fault{Cmd: "review.move", Refuse: "no room"})
		p.eval("document.querySelector('#ask .opens .send').click()")
		p.says("The review cannot open here: no room")
		p.quiet()
		before = p.str(got)
		assert.Equal(t, now[0]+","+now[1], before)
		p.scrollsToTheStart()
		p.press("Meta+Enter")
		p.quiet()
		h.kept(id)
	}
}

func TestDecisions_AnAnswerThatChangedOutOfSightIsSeenBeforeASubmit(t *testing.T) {
	for name, cards := range map[string][]agtermtest.Card{"one question": planCards()[:1], "two questions": planCards()} {
		t.Run(name, func(t *testing.T) {
			h := newHub(t)
			h.trio()
			h.talksLong("S3")
			p := h.open()
			id := p.decidesOn(cards, map[string]agtermtest.Reply{"A1": pickOf("Hold"), "A2": pickOf("docs")})
			p.until("document.getElementById('talk').scrollHeight > 1.5 * document.getElementById('talk').clientHeight")
			p.quiet()
			p.scrollsToTheStart()
			h.answersThere(id, map[string]agtermtest.Reply{"A1": pickOf("Merge"), "A2": pickOf("docs")})
			p.until(tickedAsk + "[0] === 'Merge'")
			p.press("Meta+Enter")
			p.quiet()
			h.kept(id)
			assert.Empty(t, h.front.posts("/api/decide"))
			p.press("Meta+Enter")
			assert.Equal(t, "Merge", answersOf(h.submitted(id))["A1"])
		})
	}
}

// tallCard is a question with boxes to tick that is higher than its panel.
func tallCard() agtermtest.Card {
	var parts []string
	for n := range 40 {
		parts = append(parts, fmt.Sprintf("part %d", n))
	}
	res := decide(0, "Which parts?", parts...)
	res.Multi = true
	return res
}

func TestDecisions_AnAnswerThatChangedOverTheQuestionTypedInIsSeenBeforeASubmit(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	id := p.decides(planCards()[0], tallCard())
	p.click("#ask .choice >> text=Hold")
	p.click("#ask fieldset:last-of-type .choice >> text=Something else")
	p.types("the docs")
	const seen = `((line, at) => line.top >= at.top - 1 && line.bottom <= at.bottom + 1)(
  ...['#ask .fold', '#talk'].map((n) => document.querySelector(n).getBoundingClientRect()))`
	changes := func(to string) {
		t.Helper()
		h.answersThere(id, map[string]agtermtest.Reply{"A1": pickOf(to)})
		p.until("document.querySelector('#ask .got').textContent === " + quoted(to))
		p.quiet()
		require.False(t, p.is(seen))
	}
	changes("Merge")
	p.press("Meta+Enter")
	p.until(seen)
	p.quiet()
	h.kept(id)
	changes("Hold")
	// scrolled past by hand, which shows it too
	for _, to := range []string{"[document.querySelector('#ask .fold'), 'start']", "[document.querySelector('#ask .decide'), 'end']"} {
		p.eval("() => new Promise((done) => { const [n, block] = " + to + "; document.getElementById('talk').addEventListener('scroll', done, { once: true }); n.scrollIntoView({ block }); })")
	}
	assert.False(t, p.is(seen))
	p.press("Meta+Enter")
	assert.Equal(t, map[string]string{"A1": "Hold", "A2": `"the docs"`}, answersOf(h.submitted(id)))
}

func TestDecisions_AChangedAnswerThatWasOpenedHoldsNoSubmitBack(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	id := p.decidesOn([]agtermtest.Card{tallCard(), planCards()[0]}, map[string]agtermtest.Reply{"A1": pickOf("part 1"), "A2": pickOf("Hold")})
	folds := func(n int) string { return fmt.Sprintf("document.querySelectorAll('#ask .fold')[%d]", n) }
	p.eval(folds(0) + ".click()")
	h.answersThere(id, map[string]agtermtest.Reply{"A1": pickOf("part 1"), "A2": pickOf("Merge")})
	p.until(folds(1) + ".querySelector('.got').textContent === 'Merge'")
	p.quiet()
	p.scrollsToTheStart()
	for _, n := range []int{1, 0} {
		p.eval(folds(n) + ".click()")
		p.quiet()
	}
	p.press("Meta+Enter")
	assert.Equal(t, "Merge", answersOf(h.submitted(id))["A2"])
}

func TestDecisions_AreSubmittedForTheTaskThatHasTheReviewNow(t *testing.T) {
	h := newHub(t)
	p, _, _, three := h.three()
	id := p.decides(planCards()...)
	p.click("#ask .choice >> text=Hold")
	h.change(func(ctx context.Context, s *store.Store) error { return s.Halt(ctx, h.task(three), true) })
	p.until("document.querySelectorAll('.task').length === 2")
	h.claude("S3").run("add", "again")
	p.openTask("again")
	p.until(cardOn)
	p.click("#ask fieldset:last-of-type .fold, #ask fieldset:last-of-type.now-asked legend")
	p.click("#ask .choice >> text=docs")
	p.click("#ask .decide")
	assert.Equal(t, map[string]string{"A1": "Hold", "A2": "docs"}, answersOf(h.submitted(id)))
	p.until(cardGone)
}

func TestDecisions_ThatNobodyConfirmedStayOnTheCard(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	id := p.decides(planCards()...)
	p.click("#ask .choice >> text=Hold")
	p.click("#ask .choice >> text=docs")
	h.app.Fail(agtermtest.Fault{Cmd: "review.submit", Drop: true, Undone: true})
	p.click("#ask .decide")
	p.says("agterm did not confirm this. The review is still open, look at it before you press again")
	p.isTicked("Hold", "docs")
	p.quiet()
	p.click("#ask .choice >> text=tests")
	p.isTicked("Hold", "docs", "tests")
	assert.Empty(t, p.str("document.querySelector('#ask .note').textContent"))
	h.app.Fail(agtermtest.Fault{Cmd: "review.submit", Drop: true})
	p.click("#ask .decide")
	p.until(cardGone + " && document.getElementById('said').innerText.includes('was submitted when asked again')")
	assert.Equal(t, map[string]string{"A1": "Hold", "A2": "docs, tests"}, answersOf(h.submitted(id)))
	assert.Len(t, h.app.Requests("review.submit"), 2)
}

func TestDecisions_AReviewThatCannotOpenHereSaysSoOnItsCard(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.app.Fail(agtermtest.Fault{Cmd: "review.move", Refuse: "overlay already open"})
	id := p.decides(planCards()...)
	p.click("#ask .choice >> text=Hold")
	p.click("#ask .opens button")
	p.says("The review cannot open here: overlay already open")
	p.isTicked("Hold")
	assert.Equal(t, map[string]string{"A1": "Hold"}, h.kept(id))
	p.quiet()
	h.app.Fail(agtermtest.Fault{Cmd: "review.later", Drop: true, Undone: true})
	p.menu(rowTitled("three"))
	p.choose("Put the review aside")
	p.until(cardSaid + ".startsWith('agterm did not confirm this')")
	p.isTicked("Hold")
	p.quiet()
	p.click("#ask .opens button")
	p.untilHere("the review is over the hub", func() bool { return h.overHub() == id })
	p.until(cardSaid + " === ''")
}

func TestDecisions_PicksTakenToTheReviewNeedNoSecondPressInTheCard(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	id := p.decides()
	p.click("#ask fieldset:nth-of-type(1) .choice")
	p.click("#ask fieldset:nth-of-type(3) .fold")
	p.click("#ask fieldset:nth-of-type(3) .choice")
	p.types("v2")
	p.size(1000, 420)
	p.eval("document.querySelector('#ask .decide').scrollIntoView()")
	saved, drawn := make(chan struct{}), make(chan struct{})
	h.front.edits("/api/review", func(map[string]any) { close(saved); <-drawn })
	p.eval("document.querySelector('#ask .opens .send').click()")
	select {
	case <-saved:
	case <-time.After(patience):
		require.Fail(t, "the press never got to the server")
	}
	p.rounds()
	close(drawn)
	p.quiet()
	h.front.edits("/api/review", nil)
	h.putsAside(id)
	p.until("document.getElementById('ask').dataset.name.startsWith('Put aside')")
	p.quiet()
	p.eval("document.querySelector('#ask .decide').scrollIntoView()")
	p.click("#ask .decide")
	assert.Equal(t, map[string]string{"A1": "Merge with `squash`", "A3": "docs", "A4": `"v2"`}, answersOf(h.submitted(id)))
}
