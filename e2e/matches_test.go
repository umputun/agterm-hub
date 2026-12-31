//go:build e2e

package e2e

import (
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/umputun/agterm-hub/app/store"
)

const (
	stateAt    = "/api/state"
	dialogueAt = "document.getElementById('dialogue')"
	ownTexts   = "#dialogue .mine"
	chatLines  = 80 // how many lines of a chat the page gets at first
)

// lateReplies are the replies to some requests, as the server gave them at once and the page gets them when a test wants.
type lateReplies struct {
	fresh bool // the server is asked only then
	mu    sync.Mutex
	all   []*lateReply
	ended bool
}

type lateReply struct {
	query url.Values
	body  string
	gate  chan struct{}
	goes  func()        // opens the gate
	gone  chan struct{} // the page has it
}

// late holds back the replies to the requests of a path whose query fits, until free or the end of the test.
func (h *hub) late(path string, fits func(q url.Values) bool, fresh ...bool) *lateReplies {
	l := &lateReplies{fresh: len(fresh) > 0}
	h.front.stand(path, func(w http.ResponseWriter, r *http.Request) {
		l.mu.Lock()
		passes := l.ended || !fits(r.URL.Query())
		l.mu.Unlock()
		if passes {
			h.front.pass.ServeHTTP(w, r)
			return
		}
		got := httptest.NewRecorder()
		if !l.fresh {
			// one without a body cannot be given later
			r.Header.Del("If-None-Match")
			h.front.pass.ServeHTTP(got, r)
		}
		one := &lateReply{query: r.URL.Query(), body: got.Body.String(), gate: make(chan struct{}), gone: make(chan struct{})}
		one.goes = sync.OnceFunc(func() { close(one.gate) })
		l.mu.Lock()
		l.all = append(l.all, one)
		if l.ended { // while the server was asked
			one.goes()
		}
		l.mu.Unlock()
		defer close(one.gone)
		over := h.front.delays(path)
		select {
		case <-one.gate:
			over()
		case <-r.Context().Done():
			over()
			return
		}
		if l.fresh {
			h.front.pass.ServeHTTP(w, r)
			return
		}
		maps.Copy(w.Header(), got.Header())
		w.Header().Del("ETag")
		w.WriteHeader(got.Code)
		_, _ = w.Write(got.Body.Bytes())
	})
	return l
}

func (l *lateReplies) held() []*lateReply {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]*lateReply{}, l.all...)
}

// free lets the held replies and all later ones through.
func (l *lateReplies) free() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ended = true
	for _, one := range l.all {
		one.goes()
	}
}

// gets waits until the page has asked that often, and gives the last reply.
func (p *page) gets(l *lateReplies, count int) *lateReply {
	p.t.Helper()
	p.untilHere(fmt.Sprintf("%d requests are held", count), func() bool { return len(l.held()) >= count })
	return l.held()[count-1]
}

// getsLate gives a held reply to the page, and waits until it was dealt with.
func (p *page) getsLate(one *lateReply) {
	p.t.Helper()
	one.goes()
	<-one.gone
	if once := one.query.Get("once"); once != "" {
		p.until("window.had.has(" + quoted(once) + ")")
	}
	p.quiet()
}

func searching(words string) func(url.Values) bool {
	return func(q url.Values) bool { return q.Get("find") == words }
}

// filled is a chat with so many more texts of the user that its first answer is not among the lines the page gets.
func (h *hub) filled(chat int64) {
	h.t.Helper()
	lines := make([]store.Entry, chatLines)
	for n := range lines {
		lines[n] = store.Entry{View: store.ViewChat, Chat: chat, Text: fmt.Sprintf("later %d", n)}
	}
	h.adds(lines...)
}

func TestMatch_TheOneTheUserIsAtStaysWithAQuestionUnderIt(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	h.adds(store.Entry{View: store.ViewTasks, Task: one, Text: "fix the hook"})
	for n := range 5 {
		h.claude("S1").run("stage", "planning", fmt.Sprintf("look %d at the hook", n))
	}
	p.openTask("one")
	p.until("document.querySelectorAll('#lines .turn').length > 5")
	p.looksFor("the hook")
	p.until(hitsNow + " === '1 of 6'")
	p.press("Enter", "Enter", "Enter")
	assert.Equal(t, "look 2 at the hook", p.str(hitWords))
	h.claude("S1").run("need", "Push the hook?")
	p.until(hitsNow + " === '4 of 7'")
	assert.Equal(t, "look 2 at the hook", p.str(hitWords))
	p.press("ArrowUp", "ArrowUp", "ArrowUp", "ArrowUp")
	assert.Equal(t, []string{"7 of 7", "Push the hook?"}, []string{p.str(hitsNow), p.str(hitWords)})
	h.claude("S1").run("answered", strconv.FormatInt(h.task(one).Need, 10))
	p.until("document.querySelector('#ask').textContent === '' || document.querySelector('#ask').hidden")
	assert.Equal(t, []string{"7 of 7", "Push the hook?"}, []string{p.str(hitsNow), p.str(hitWords)})
}

func TestMatch_TheOneTheUserIsAtInAnUnsentTextStaysToo(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	h.claude("S1").run("stage", "planning", "deploy one")
	h.offered(one, "deploy web")
	p.openTask("one")
	p.until("document.querySelector('#lines .unsent') !== null")
	p.looksFor("deploy")
	p.press("ArrowUp")
	assert.Equal(t, []string{"2 of 2", "deploy web"}, []string{p.str(hitsNow), p.str(hitWords)})
	h.claude("S1").run("need", "Which one?")
	p.until("document.querySelector('#ask .unsent') !== null && " + hitsNow + " === '2 of 2'")
	assert.Equal(t, "deploy web", p.str(hitWords))
}

func TestMatch_IsWithinOneTextAndShowsInABlockThatScrolls(t *testing.T) {
	h := newHub(t)
	h.trio()
	c := h.claude("S1")
	c.run("plan", "1", "Add tests", "Ship")
	c.run("plan", "2", "Add tests", "Ship")
	c.run("stage", "planning", "ends in data")
	c.run("finish", "base is **bo**ld\n\n```\n"+strings.Repeat("command ", 60)+"needle\n```")
	p := h.open()
	p.openTask("one")
	p.until("document.querySelector('#lines pre') !== null && document.querySelector('#lines .step') !== null")
	for _, one := range [][2]string{{"database", "none"}, {"tests1", "none"}, {"bold", "1 of 1"}, {"needle", "1 of 1"}} {
		p.looksFor(one[0])
		assert.Equal(t, one[1], p.str(hitsNow), one[0])
		if one[0] != "needle" {
			p.press("Escape")
		}
	}
	assert.True(t, p.is(`((r, p) => r.left >= p.left && r.right <= p.right)([...CSS.highlights.get('now')][0].getBoundingClientRect(),
  document.querySelector('#lines pre').getBoundingClientRect())`))
}

func TestMatch_AChatOpensAtItAlsoInANarrowWindow(t *testing.T) {
	h := newHub(t)
	chat := h.answered("start", "Nothing on beta.")
	for n := range 8 {
		h.answered(fmt.Sprintf("question %d", n), strings.Repeat("long words ", 60), chat)
	}
	p := h.atChats(1, look{width: 860})
	h.answered("first", strings.Repeat("long words ", 200)+"with gamma", chat)
	h.answered("last", strings.Repeat("long words ", 200), chat)
	p.looksFor("gamma")
	p.until("document.querySelector('.chat-row p').textContent.includes('gamma')")
	p.press("Enter")
	p.until("CSS.highlights.get('found')?.size > 0 && !document.getElementById('chat').hidden")
	assert.InDelta(t, 0, p.num("[...document.querySelectorAll('.reply')].find((r) => r.textContent.includes('gamma')).getBoundingClientRect().top - "+dialogueAt+".getBoundingClientRect().top"), 60)
}

func TestMatch_ThePlaceInALongChatStaysAsTheSearchEnds(t *testing.T) {
	h := newHub(t)
	chat := h.answered("start", "Nothing on beta.")
	h.filled(chat)
	p := h.open()
	p.readsChat(chat)
	assert.Equal(t, chatLines, p.count(ownTexts))
	p.looksFor("nothing on")
	p.until(hitsNow + " === '1 of 1'")
	const top = "document.querySelector('.reply').getBoundingClientRect().top"
	at := p.num(top)
	assert.Less(t, at, 700.0)
	p.press("Escape")
	p.rounds()
	assert.InDelta(t, at, p.num(top), 1)
	p.reload()
	p.until(fmt.Sprintf("document.querySelectorAll('%s').length === %d", ownTexts, chatLines))
	p.eval(dialogueAt + ".scrollTop = 900")
	const middle = "document.querySelectorAll('.mine')[document.querySelectorAll('.mine').length - 40].getBoundingClientRect().top"
	at = p.num(middle)
	p.looksFor("xyz")
	p.until(fmt.Sprintf("document.querySelectorAll('.mine').length === %d", chatLines+1))
	assert.InDelta(t, at, p.num(middle), 1)
}

func TestMatch_ATextSentFromItsPlaceIsInSightAndACommandStaysWhereItWasMoved(t *testing.T) {
	h := newHub(t)
	chat := h.answered("what runs?", "with gamma\n\n```\n"+strings.Repeat("command ", 60)+"needle\n```")
	for n := range 6 {
		h.answered(fmt.Sprintf("question %d", n), strings.Repeat("long words ", 60), chat)
	}
	p := h.atChats(1)
	p.looksFor("gamma")
	p.until("document.querySelector('.chat-row p').textContent.includes('gamma')")
	p.press("Enter")
	p.until("document.querySelector('.reply pre') !== null")
	p.looksFor("needle")
	const moved = "document.querySelector('.reply pre').scrollLeft"
	p.until(moved + " > 100")
	at := p.num(moved)
	h.answered("another", "chat")
	p.until(rowsOfChats(2))
	assert.InDelta(t, at, p.num(moved), 0)
	p.press("Escape")
	p.types("and now?")
	p.press("Enter")
	p.until(sentNow)
	assert.True(t, p.is("((d) => d.scrollHeight - d.scrollTop - d.clientHeight < 2 && d.textContent.includes('and now?'))("+dialogueAt+")"))
}

func TestMatch_EnterWaitsForTheChatsThatHaveTheWords(t *testing.T) {
	h := newHub(t)
	h.answered("beta one", "Yes.")
	h.answered("the other", "No.")
	p := h.atChats(2)
	late := h.late(stateAt, searching("beta"))
	p.looksFor("beta")
	p.gets(late, 1)
	p.press("Enter")
	p.quiet()
	assert.Empty(t, p.title())
	late.free()
	p.until(openTitle + " === 'beta one'")
	p.press("Escape", "Control+f", "Control+n")
	assert.Equal(t, "box", p.str(focused))
}

func TestMatch_ALateAnswerLeavesTheUserAtTheOneHeWentTo(t *testing.T) {
	h := newHub(t)
	chat := h.answered("beta start", "beta too")
	h.filled(chat)
	p := h.open()
	p.readsChat(chat)
	late := h.late(stateAt, searching("be"))
	p.looksFor("be")
	held := p.gets(late, 1)
	p.types("ta")
	p.until(hitsNow + " === '1 of 2'")
	p.press("Enter")
	p.getsLate(held)
	assert.Equal(t, "2 of 2", p.str(hitsNow))
}

func TestMatch_ALateAnswerForOlderWordsIsDropped(t *testing.T) {
	h := newHub(t)
	h.answered("beta one", "Yes.")
	h.answered("be two", "No.")
	p := h.atChats(2)
	late := h.late(stateAt, searching("be"))
	p.looksFor("be")
	held := p.gets(late, 1)
	p.looksFor("beta")
	p.until(rowsOfChats(1))
	h.late(stateAt, searching("beta"))
	p.getsLate(held)
	assert.Equal(t, "beta one", p.str(chatsNow))
}

func TestMatch_WordsTypedAgainFindTheSameAfterALateAnswerForOthers(t *testing.T) {
	h := newHub(t)
	h.answered("beta one", "Yes.")
	h.answered("be two", "No.")
	p := h.atChats(2)
	p.looksFor("beta")
	p.until(rowsOfChats(1))
	p.rounds()
	late := h.late(stateAt, anyQuery, true)
	p.press("Backspace", "Backspace", "t", "a")
	held := map[string]*lateReply{}
	p.untilHere("both are asked for", func() bool {
		for _, one := range late.held() {
			if words := one.query.Get("find"); held[words] == nil {
				held[words] = one
			}
		}
		return held["be"] != nil && held["beta"] != nil
	})
	for _, words := range []string{"be", "beta"} {
		p.getsLate(held[words])
		assert.Equal(t, "beta one", p.str(chatsNow), words)
	}
}
