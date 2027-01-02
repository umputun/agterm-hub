package hooks

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

const (
	// shownMax is where Claude Code cuts what a hook adds to a turn, in the units its JavaScript counts.
	shownMax = 10_000
	// againTime is the pause after a record that could not be read.
	againTime = time.Second
)

// waiter is a hook process that waits to wake its idle Claude.
type waiter struct {
	at   float64
	news chan struct{} // there can be mail for it, has room for one
	over chan struct{} // closed when its place is taken
}

// parcel is the mail one hook shows.
type parcel struct {
	*store.Delivery
	text  string
	shown []store.Message
	of    string          // the conversation it is for
	pilot store.PilotTurn // what the text says of autopilot
}

// wait lasts until there is mail while no turn runs. The reply starts a turn.
func (b *Broker) wait(ctx context.Context, e Event) (reply Reply, settle func(got bool)) {
	w, p := b.enter(e)
	if w == nil {
		return Reply{}, nil
	}
	for {
		mail, err := b.offer(ctx, p, w)
		if mail != nil {
			return Reply{Stderr: mail.text + "\n", Code: wakesCode}, func(got bool) {
				// a turn that mail starts can come without a hook of its own
				b.leave(p, w, got)
				b.settle(p, mail, got)
			}
		}
		var again <-chan time.Time
		if err != nil {
			again = time.After(againTime)
		}
		select {
		case <-w.news:
			continue
		case <-again:
			continue
		case <-w.over:
		case <-ctx.Done():
		}
		b.leave(p, w, false)
		return Reply{}, nil
	}
}

// enter gives a waiter the place in its pane, where the newest one waits: each prompt and each end of a turn starts one,
// and one from before a restart of the pane can be left over. It gets nil when a newer one is there.
func (b *Broker) enter(e Event) (*waiter, *pane) {
	b.mu.Lock()
	defer b.mu.Unlock()
	p := b.panes[e.PaneID]
	if p == nil || p.waiter != nil && before(e.At, p.waiter.at, b.now()) {
		return nil, nil
	}
	if p.waiter != nil {
		close(p.waiter.over)
	}
	p.waiter = &waiter{at: e.At, news: make(chan struct{}, 1), over: make(chan struct{})}
	return p.waiter, p
}

func (b *Broker) leave(p *pane, w *waiter, woke bool) {
	b.mu.Lock()
	if p.waiter == w {
		p.waiter = nil
	}
	if woke {
		now := b.now()
		p.bounds(now, now, now)
		p.says(statusActive, now, now)
	}
	b.mu.Unlock()
	if woke {
		b.save()
	}
}

// offer takes the mail for an idle pane, nil when there is none or a turn runs there. With mail the pane stays closed to
// its other hooks until settle.
func (b *Broker) offer(ctx context.Context, p *pane, w *waiter) (*parcel, error) {
	if _, idle := b.idle(p, w); !idle {
		return nil, nil //nolint:nilnil // no mail is no error
	}
	select {
	case p.hands <- struct{}{}:
	case <-w.over:
		return nil, nil //nolint:nilnil // its place is taken
	case <-ctx.Done():
		return nil, nil //nolint:nilnil // its process is gone
	}
	to, idle := b.idle(p, w)
	if !idle {
		<-p.hands
		return nil, nil //nolint:nilnil // a turn began meanwhile
	}
	mail, err := b.claim(ctx, to, false)
	if mail == nil {
		<-p.hands
		return nil, err
	}
	// the record takes its time, in which another conversation or a turn can begin
	if now, still := b.idle(p, w); !still || now != to {
		mail.Release()
		b.free(p)
		return nil, nil //nolint:nilnil // it is looked for again
	}
	return mail, nil
}

// idle is whether a waiter may wake its Claude, and the conversation that is in the pane by now.
func (b *Broker) idle(p *pane, w *waiter) (store.Address, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return store.Address{Session: p.Session, Pane: p.ID, Conversation: p.Conversation}, p.waiter == w && p.Busy == 0
}

// midTurn is the mail for a turn that runs. The hook of a tool call must not hold up its session, so while another hook
// has the mail there is none.
func (b *Broker) midTurn(ctx context.Context, e Event, in payload) (reply Reply, settle func(got bool)) {
	b.mu.Lock()
	p := b.panes[e.PaneID]
	b.mu.Unlock()
	if p == nil {
		return Reply{}, nil
	}
	select {
	case p.hands <- struct{}{}:
	default:
		return Reply{}, nil
	}
	mail, _ := b.claim(ctx, store.Address{Session: e.Session, Pane: e.PaneID, Conversation: in.Conversation}, true)
	if mail == nil {
		b.free(p)
		return Reply{}, nil
	}
	settle = func(got bool) { b.settle(p, mail, got) }
	text, err := output("PostToolUse", map[string]any{"additionalContext": mail.text})
	if err != nil {
		warn("show mail", err)
		settle(false)
		return Reply{}, nil
	}
	return Reply{Stdout: text}, settle
}

// claim is the mail for a conversation, nil for none. What Claude Code would cut off stays for the next hook. Words for
// autopilot come along with a text that has the session go on. Alone they come only to a turn that runs, never as what
// starts one.
func (b *Broker) claim(ctx context.Context, to store.Address, works bool) (*parcel, error) {
	d, err := b.Store.Claim(ctx, to)
	if err != nil {
		if ctx.Err() == nil {
			warn("read the mail of a session", err)
		}
		return nil, err //nolint:wrapcheck // it was logged
	}
	res := &parcel{Delivery: d, of: to.Conversation}
	size := 0
	for _, l := range d.Letters {
		text := strings.TrimRight(b.shown(l), " \t\r\n")
		n := units(text) + 2
		if len(res.shown) > 0 && size+n > shownMax {
			break
		}
		if res.text != "" {
			res.text += "\n\n"
		}
		res.text += text
		size += n
		res.shown = append(res.shown, l.Message)
	}
	goesOn := slices.IndexFunc(res.shown, func(m store.Message) bool { return m.GoesOn() && m.Task != nil })
	switch {
	case goesOn >= 0:
		b.addPilot(ctx, to, *res.shown[goesOn].Task, res)
	case works:
		b.addPilot(ctx, to, 0, res)
	}
	if res.text == "" {
		d.Release()
		return nil, nil //nolint:nilnil // no mail is no error
	}
	return res, nil
}

// addPilot puts the user's words for a turn of autopilot under the mail, when they fit there. The task is as for
// store.PilotTurned.
func (b *Broker) addPilot(ctx context.Context, to store.Address, task int64, mail *parcel) {
	turn, err := b.Store.PilotTurned(ctx, to, task)
	if err != nil {
		if ctx.Err() == nil {
			warn("read the autopilot of a session", err)
		}
		return
	}
	if turn == store.PilotSame {
		return
	}
	text := b.Words.Pilot(turn)
	switch {
	case text == "" && turn == store.PilotOff:
		// or the words for on would not come again
		b.told(ctx, to.Conversation, turn)
	case text == "" || mail.text != "" && units(mail.text)+units(text)+2 > shownMax:
	case mail.text == "":
		mail.text, mail.pilot = text, turn
	default:
		mail.text, mail.pilot = mail.text+"\n\n"+text, turn
	}
}

// told records what a session was told of autopilot.
func (b *Broker) told(ctx context.Context, conversation string, turn store.PilotTurn) {
	if err := b.Store.TellPilot(ctx, conversation, turn); err != nil {
		log.Printf("[ERROR] hooks: what a session was told of autopilot is not in the record: %v", err)
	}
}

// shown is a letter as its session reads it, with the text it was to begin with when it never got that.
func (b *Broker) shown(l store.Letter) string {
	m := l.Message
	if l.Missed == nil {
		return b.Words.Shown(m)
	}
	before := words.Missed
	if l.Missed.Program {
		before = words.MissedProgram
	}
	parts := []string{before, "> " + strings.ReplaceAll(strings.TrimRight(l.Missed.Text, "\n"), "\n", "\n> ")}
	if calls := b.Words.SkillUse(l.Missed.Text); calls != "" && !l.Missed.Program {
		parts = append(parts, calls)
	}
	if l.Missed.Again {
		parts = append(parts, words.Again)
	}
	if later := l.Missed.Later.User; len(later) > 0 {
		parts = append(parts, words.Later+"\n- "+strings.Join(later, "\n- "))
	}
	if later := l.Missed.Later.Program; len(later) > 0 {
		parts = append(parts, words.LaterProgram+"\n- "+strings.Join(later, "\n- "))
	}
	if l.Missed.Brief != "" {
		parts = append(parts, l.Missed.Brief)
	}
	m.Brief = strings.Join(parts, "\n\n")
	return b.Words.Shown(m)
}

// settle records what a session got, or gives it back, and opens the pane to its other hooks again.
func (b *Broker) settle(p *pane, mail *parcel, got bool) {
	defer b.free(p)
	if !got {
		mail.Release()
		return
	}
	ids := make([]string, 0, len(mail.shown))
	for _, m := range mail.shown {
		ids = append(ids, m.ID)
	}
	// the hook is gone by now or soon
	ctx, cancel := context.WithTimeout(context.Background(), commitTime)
	defer cancel()
	if mail.pilot != store.PilotSame {
		b.told(ctx, mail.of, mail.pilot)
	}
	if len(ids) == 0 {
		mail.Release()
		return
	}
	if err := mail.Commit(ctx, ids...); err != nil {
		// the session has the text and will get it again, which is better than none
		log.Printf("[ERROR] hooks: a delivery is not in the record: %v", err)
		return
	}
	for _, m := range mail.shown {
		b.after(m)
	}
}

func (b *Broker) free(p *pane) {
	<-p.hands
	b.mu.Lock()
	defer b.mu.Unlock()
	p.news()
}

// units is the length of a text in JavaScript.
func units(text string) int {
	n := 0
	for _, r := range text {
		n += utf16.RuneLen(r)
	}
	return n
}
