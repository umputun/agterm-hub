package hooks

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/transcript"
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
	thread string // a Codex prompt belongs to just this conversation
	at     float64
	news   chan struct{} // there can be mail for it, has room for one
	over   chan struct{} // closed when its place is taken
}

// parcel is the mail one hook shows.
type parcel struct {
	*store.Delivery
	text  string
	shown []store.Message
}

// wait starts a Claude turn or supplies the mail for a Codex turn already starting.
func (b *Broker) wait(ctx context.Context, e Event) (reply Reply, settle func(got bool)) {
	w, p := b.enter(e)
	if w == nil {
		return Reply{}, nil
	}
	if w.thread != "" {
		b.save()
	}
	for {
		mail, err := b.offer(ctx, p, w)
		if mail != nil {
			text := mail.text
			if w.thread != "" && !slices.ContainsFunc(mail.shown, func(m store.Message) bool { return m.Kind != store.MailNotice && m.Kind != store.MailTell }) {
				text = transcript.CodexNotice + "\n" + text
			} else if w.thread != "" {
				text = transcript.CodexMail + "\n" + text
			}
			return Reply{Stderr: text + "\n", Code: wakesCode}, func(got bool) {
				if w.thread != "" {
					b.settle(p, mail, got)
					b.leave(p, w, got)
					return
				}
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
	thread := ""
	if e.Hook == codexPrompt {
		in, ok := read(e.Payload)
		if !ok || p.Conversation != in.Conversation || p.Session != e.Session {
			return nil, nil
		}
		thread = in.Conversation
		if p.WakeID == "" {
			p.Initial = true
		}
	}
	if p.waiter != nil {
		close(p.waiter.over)
	}
	p.waiter = &waiter{thread: thread, at: e.At, news: make(chan struct{}, 1), over: make(chan struct{})}
	return p.waiter, p
}

func (b *Broker) leave(p *pane, w *waiter, woke bool) {
	b.mu.Lock()
	if p.waiter == w {
		p.waiter = nil
		if w.thread != "" && p.Conversation == w.thread && woke {
			p.Initial, p.Queued, p.Attempts, p.WakeID = false, 0, 0, ""
		}
	} else if w.thread != "" {
		woke = false
	}
	if woke {
		now := b.now()
		p.bounds(now, now, now)
		p.says(statusActive, now, now)
	}
	id := p.WakeID
	b.mu.Unlock()
	if !woke && w.thread != "" && id != "" {
		ctx, cancel := context.WithTimeout(context.Background(), commitTime)
		b.checkWake(ctx, p.ID, id)
		cancel()
	}
	if woke || w.thread != "" {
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
	mail, err := b.claim(ctx, to)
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
	return store.Address{Session: p.Session, Pane: p.ID, Conversation: p.Conversation}, p.waiter == w && p.Busy == 0 && (w.thread == "" || w.thread == p.Conversation)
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
	mail, _ := b.claim(ctx, store.Address{Session: e.Session, Pane: e.PaneID, Conversation: in.Conversation})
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

// claim is the mail for a conversation, nil for none. What Claude Code would cut off stays for the next hook.
func (b *Broker) claim(ctx context.Context, to store.Address) (*parcel, error) {
	d, err := b.Store.Claim(ctx, to)
	if err != nil {
		if ctx.Err() == nil {
			warn("read the mail of a session", err)
		}
		return nil, err //nolint:wrapcheck // it was logged
	}
	res := &parcel{Delivery: d}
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
	if len(res.shown) == 0 {
		d.Release()
		return nil, nil //nolint:nilnil // no mail is no error
	}
	return res, nil
}

// shown is a letter as its session reads it, with the text it was to begin with when it never got that.
func (b *Broker) shown(l store.Letter) string {
	m := l.Message
	if l.Missed == nil {
		return b.Words.Shown(m)
	}
	parts := []string{words.Missed, "> " + strings.ReplaceAll(strings.TrimRight(l.Missed.Text, "\n"), "\n", "\n> ")}
	if calls := b.Words.SkillUse(l.Missed.Text); calls != "" {
		parts = append(parts, calls)
	}
	if l.Missed.Again {
		parts = append(parts, words.Again)
	}
	if len(l.Missed.Later) > 0 {
		parts = append(parts, words.Later+"\n- "+strings.Join(l.Missed.Later, "\n- "))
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
