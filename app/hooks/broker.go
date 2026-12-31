package hooks

import (
	"cmp"
	"context"
	"encoding/json"
	"net"
	"slices"
	"sync"
	"time"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/store"
)

const (
	// panesMax is how many Claudes are kept. The one that was quiet longest makes room.
	panesMax = 256
	// handTime is how long the process of a hook may take to pass a reply on, while nobody else gets what is in it.
	handTime = 5 * time.Second
	// commitTime is for the record of a delivery, which goes on without the hook.
	commitTime = 5 * time.Second
)

// Store is the record, where mail and the questions of the tasks wait.
type Store interface {
	Pending(ctx context.Context, id string) (bool, error)
	Claim(ctx context.Context, to store.Address) (*store.Delivery, error)
	// Waiting is the task of a conversation while a question of it waits, else store.ErrNotFound.
	Waiting(ctx context.Context, by store.Caller) (store.Task, error)
}

// Words says how a message reads.
type Words interface {
	Shown(m store.Message) string
	SkillUse(text string) string
	Program() string
}

// Params is what a Broker works with.
type Params struct {
	Store  Store
	Words  Words
	Path   string                   // the file that keeps what is known over a restart of the server
	Serves func(window string) bool // whether a window has a hub. It is asked for every event
	Now    func() float64
	Signal func(by store.Caller) error // asks a live Codex to fetch mail, never gets the text
	After  func(m store.Message)       // told of each message that a session got, may be nil
}

// Broker is all that is known of the running Claudes from their hooks, for every window.
type Broker struct {
	Params

	mu    sync.Mutex
	panes map[string]*pane // by the id of the pane

	saving  sync.Mutex
	written []byte // what the file has
}

// New reads what the last server knew. A file it cannot read is as none: the next events tell again.
func New(p Params) *Broker {
	b := &Broker{Params: p, panes: map[string]*pane{}}
	b.load()
	ctx, cancel := context.WithTimeout(context.Background(), commitTime)
	defer cancel()
	b.CheckWakes(ctx, "", nil)
	return b
}

func (b *Broker) now() float64 { return b.Now() }

// Serve answers the hook process at the other end of a connection and closes it. It lasts until there is news for a
// waiter or a held question, or that process or ctx ends. When ctx ends there is no answer, so a waiter asks the next
// server.
//
// The request is all that the process sent by then. After a reply with mail or an answer in it, the process says that
// Claude Code has the text. Until then it counts as not delivered.
func (b *Broker) Serve(ctx context.Context, conn net.Conn, e Event) {
	ctx, cancel := context.WithCancel(ctx)
	var reader sync.WaitGroup
	defer reader.Wait()
	defer conn.Close()
	defer cancel()
	_ = conn.SetDeadline(time.Time{}) // the one for the request has to go

	acks := make(chan bool, 1)
	reader.Go(func() {
		var a ack
		err := json.NewDecoder(conn).Decode(&a)
		acks <- err == nil && a.Got
		cancel()
	})

	reply, settle := b.handle(ctx, e)
	if settle == nil {
		settle = func(bool) {}
	}
	if ctx.Err() != nil {
		settle(false)
		return
	}
	_ = conn.SetWriteDeadline(time.Now().Add(handTime))
	if err := json.NewEncoder(conn).Encode(reply); err != nil {
		settle(false)
		return
	}
	if reply == (Reply{}) {
		return
	}
	select {
	case got := <-acks:
		settle(got)
	case <-time.After(handTime):
		settle(false)
	}
}

// handle is the reply to an event. A reply with something in it comes with what to call once it is known whether the
// hook process got it.
func (b *Broker) handle(ctx context.Context, e Event) (reply Reply, settle func(got bool)) {
	in, ok := read(e.Payload)
	if !ok || e.PaneID == "" || e.Session == "" {
		return Reply{}, nil
	}
	if e.Hook == codexPrompt && !in.codexPrompt() {
		return Reply{}, nil
	}
	if e.At == 0 {
		e.At = b.now()
	}
	known := b.learn(e, in)
	b.save()
	if !known || e.Slot != left || !b.Serves(e.Window) {
		return Reply{}, nil
	}
	switch e.Hook {
	case codexPrompt:
		return b.codex(ctx, e, in.Prompt)
	case Wait:
		return b.wait(ctx, e)
	case Tool:
		if in.Agent == "" && in.Tool == toolBash {
			return b.beside(ctx, e, in), nil
		}
	case ToolDone:
		if in.Agent == "" {
			return b.midTurn(ctx, e, in)
		}
	case Permission:
		if in.Agent == "" && in.Tool == toolAsk {
			return b.hold(ctx, e, in)
		}
	}
	return Reply{}, nil
}

// learn takes in what an event says, also of a window without a hub, which can get one later. It is false for an event
// of a conversation that the pane has left.
func (b *Broker) learn(e Event, in payload) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	if on := b.of(in.Conversation); on != nil && on.ID != e.PaneID && before(e.At, on.Since, now) {
		// the conversation went on in another pane since
		return false
	}
	p := b.panes[e.PaneID]
	if p == nil {
		if e.Hook == SessionEnd || in.Conversation == "" {
			return false
		}
		b.makeRoom()
		p = &pane{ID: e.PaneID, hands: make(chan struct{}, 1)}
		b.panes[e.PaneID] = p
	}
	if in.Agent != "" && p.Conversation != "" && p.Conversation != in.Conversation {
		// a subagent can outlive its conversation
		return false
	}
	if e.Hook == SessionEnd {
		b.end(p, e, in)
		return false
	}
	if !p.follows(e, in, now) {
		return false
	}
	b.only(p)
	p.done(e, in, now)
	if in.Agent != "" {
		p.agents(e, in, now)
	} else {
		p.own(e, in, now)
	}
	p.asks(e, in, now)
	p.news()
	return true
}

// only drops the panes that a conversation has left without a word, as after a pause.
func (b *Broker) only(p *pane) {
	for _, other := range b.panes {
		if other != p && other.Conversation == p.Conversation {
			b.drop(other)
		}
	}
}

// end forgets a pane whose Claude is gone. After /clear and a resume another conversation starts there at once.
func (b *Broker) end(p *pane, e Event, in payload) {
	if in.Conversation != p.Conversation || p.late(e.At, b.now()) {
		return
	}
	if in.Reason == "clear" || in.Reason == "resume" {
		p.answered(e.At, b.now())
		return
	}
	b.drop(p)
}

func (b *Broker) drop(p *pane) {
	p.letGo()
	if p.waiter != nil {
		close(p.waiter.over)
		p.waiter = nil
	}
	delete(b.panes, p.ID)
}

func (b *Broker) makeRoom() {
	for len(b.panes) >= panesMax {
		all := make([]*pane, 0, len(b.panes))
		for _, p := range b.panes {
			all = append(all, p)
		}
		b.drop(slices.MinFunc(all, func(x, y *pane) int { return cmp.Compare(x.known(), y.known()) }))
	}
}

func (b *Broker) after(m store.Message) {
	if b.After != nil {
		b.After(m)
	}
}

func warn(doing string, err error) { log.Printf("[WARN] hooks: %s: %v", doing, err) }
