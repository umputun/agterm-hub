package hooks

import (
	"cmp"
	"maps"
	"math"
	"slices"

	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/transcript"
)

// what the supervisor's own hooks say of it
const (
	statusActive    = "active"
	statusBlocked   = "blocked"
	statusCompleted = "completed"
	statusIdle      = "idle"
)

// startSeconds is how long after its hook a turn can be missing in the log, where Claude writes the prompt some seconds
// later.
const startSeconds = 30

// twinSeconds is how far apart the two hooks can begin that Claude Code starts for one event, a waiter and another.
const twinSeconds = 5

// pane is the Claude in one pane. What has a name in JSON outlives the server.
//
// The processes of its hooks run side by side, so their events come in any order. What an event changes goes by the
// time it has.
type pane struct {
	ID string `json:"id"`
	talk

	waiter *waiter
	hands  chan struct{} // full while a hook of this pane shows mail, used without the lock and so never set again
}

// talk is what a pane keeps only as long as its conversation.
type talk struct {
	BindTurn   string `json:"bind_turn,omitempty"` // first prompt that restored the hook
	BindPrompt bool   `json:"bind_prompt,omitempty"`

	Initial      bool               `json:"initial,omitempty"` // a fixed launch prompt whose first delivery has not completed
	WakeID       string             `json:"wake_id,omitempty"` // the first message still waiting for acknowledgement
	Queued       float64            `json:"queued,omitempty"`  // time of a Codex wake awaiting its hook
	Attempts     int                `json:"attempts,omitempty"`
	Window       string             `json:"window"`
	Session      string             `json:"session"`
	Slot         string             `json:"slot"`
	Conversation string             `json:"conversation"`
	Log          string             `json:"log"`
	Since        float64            `json:"since"`             // when the conversation was first seen here
	Busy         float64            `json:"busy"`              // when the turn began that was not seen to end, else 0
	Turned       float64            `json:"turned"`            // when a turn was last seen to begin or end
	Over         float64            `json:"over"`              // no question from before it is open
	Status       string             `json:"status"`            // of the Claude itself, but for its prompts
	Stated       float64            `json:"stated"`            // when the status became what it is
	Blocks       map[string]float64 `json:"blocks,omitempty"`  // who has an open prompt since when, "" for the Claude itself
	Allowed      float64            `json:"allowed,omitempty"` // the last prompt of a subagent that is known to be over
	Asked        *transcript.Asked  `json:"asked,omitempty"`
	Stopped      int64              `json:"stopped,omitempty"`  // the question that a review was stopped for
	Commands     []recorded         `json:"commands,omitempty"` // newest first

	confirmed bool
	seen      float64            // the newest event
	told      float64            // the newest event that said something of the status
	worked    float64            // the newest call that a subagent ended
	went      map[string]float64 // the same for each subagent since then
	ran       []ran
	halves    map[string]half // of the events with two hooks, the one that came without the other
	cut       float64         // Busy of the turn that was last found to be cut off
	held      *held
}

// half is one of the two hooks of an event.
type half struct {
	waiter bool
	at     float64
}

// before is whether something is older than what is known. After the clock was set back nothing is.
func before(at, known, now float64) bool { return at < known && known <= now }

// newest is the later one of a known time and that of an event.
func newest(known, at, now float64) float64 {
	if before(at, known, now) {
		return known
	}
	return at
}

// late is whether something is from before the last begin or end of a turn.
func (p *pane) late(at, now float64) bool { return before(at, p.Turned, now) }

func (p *pane) turn(busy, at float64) { p.Busy, p.Turned = busy, at }

// known is when the pane was last seen, as far as that outlives the server.
func (p *pane) known() float64 { return max(p.Since, p.Turned, p.Busy, p.Stated) }

// follows takes the conversation and the log of an event, and tells whether the event is of the present one. The waiter
// of a cleared conversation asks again after a restart of the server and still names the old one.
func (p *pane) follows(e Event, in payload, now float64) bool {
	if in.Conversation == "" {
		return false
	}
	if in.Conversation != p.Conversation {
		if before(e.At, p.Since, now) {
			return false
		}
		p.letGo()
		if p.waiter != nil && p.waiter.thread != "" {
			close(p.waiter.over)
			p.waiter = nil
		}
		p.talk = talk{Conversation: in.Conversation, Since: e.At}
		if e.Hook == codexPrompt && in.Prompt != transcript.CodexSignal {
			p.BindTurn, p.BindPrompt = in.TurnID, true
		}
	}
	old := before(e.At, p.seen, now)
	if !old {
		p.seen = e.At
		p.confirmed = e.Hook == codexPrompt
		p.Window, p.Session, p.Slot = e.Window, e.Session, e.Slot
	}
	if in.Log != "" && (in.Agent == "" && !old || p.Log == "") {
		p.Log = in.Log
	}
	return true
}

// own is what an event of the Claude itself changes.
func (p *pane) own(e Event, in payload, now float64) {
	if p.twin(e, in) {
		return
	}
	if e.Hook == Interrupt {
		// the turn stays marked as one that runs: only a text of the user may start work after he stopped it
		p.answered(e.At, now)
		p.says(statusIdle, e.At, now)
		return
	}
	if (e.Hook == ToolDone || e.Hook == ToolFailed) && in.Tool == toolAsk {
		p.answered(e.At, now)
	}
	switch e.change(in) {
	case nothing:
	case begins:
		p.bounds(e.At, e.At, now)
		p.says(statusActive, e.At, now)
	case ends:
		busy := 0.0
		if before(e.At, p.Busy, now) {
			// a call of the turn after it came first
			busy = p.Busy
		}
		p.bounds(busy, e.At, now)
		p.says(ended(e, in), e.At, now)
	case runs:
		if !p.late(e.At, now) && (p.Busy == 0 || e.At < p.Busy) {
			p.Busy = e.At
		}
		if e.Hook != Permission {
			p.says(statusActive, e.At, now)
		}
	}
}

// twin is whether an event was told already by the other hook that Claude Code starts for it. Only one of them holds up
// the session, so the other one can begin when the next turn runs.
func (p *pane) twin(e Event, in payload) bool {
	cause := e.cause(in)
	if cause != Prompt && cause != Stop && cause != SessionStart {
		return false
	}
	h := half{waiter: e.Hook == Wait, at: e.At}
	first, ok := p.halves[cause]
	if ok && first.waiter != h.waiter && math.Abs(first.at-h.at) <= twinSeconds {
		delete(p.halves, cause)
		return true
	}
	if p.halves == nil {
		p.halves = map[string]half{}
	}
	p.halves[cause] = h
	return false
}

// bounds is the begin or the end of a turn, with which the prompts of the Claude itself are over.
func (p *pane) bounds(busy, at, now float64) {
	if p.late(at, now) {
		return
	}
	p.turn(busy, at)
	p.answered(at, now)
	p.Commands = slices.DeleteFunc(p.Commands, func(c recorded) bool { return c.Agent == "" && (c.At < at || c.At > now) })
}

// ended is the status after a turn. A session whose subagents still work gets their reports in turns to come.
func ended(e Event, in payload) string {
	switch {
	case e.cause(in) == SessionStart:
		return statusIdle
	case slices.ContainsFunc(in.Background, task.works):
		return statusActive
	}
	return statusCompleted
}

// says takes the status the Claude itself has at a time, which hides its prompts from before it. While it is at work the
// prompt of a subagent can still be open.
func (p *pane) says(status string, at, now float64) {
	maps.DeleteFunc(p.Blocks, func(agent string, asked float64) bool {
		return asked > now || asked <= at && (agent == "" || status != statusActive)
	})
	if before(at, max(p.Stated, p.told), now) {
		return
	}
	p.told = at
	if p.Allowed <= at || p.Allowed > now {
		p.Allowed = 0
	}
	if p.worked > now {
		p.worked = 0
	}
	if p.Status != status || p.Stated > at {
		p.Status, p.Stated = status, at
	}
	maps.DeleteFunc(p.went, func(agent string, went float64) bool { return went <= p.hides(agent) })
}

// hides is the time before which every prompt of a subagent, or with "" of the Claude itself, is over.
func (p *pane) hides(agent string) float64 {
	if agent != "" && p.Status == statusActive {
		return p.Stated
	}
	return max(p.Stated, p.told)
}

// blocked says that a prompt of the Claude itself or of a subagent opened.
func (p *pane) blocked(agent string, at, now float64) {
	if before(at, p.hides(agent), now) {
		return
	}
	if before(at, p.went[agent], now) {
		p.Allowed = newest(p.Allowed, at, now)
		return
	}
	if p.Blocks == nil {
		p.Blocks = map[string]float64{}
	}
	p.Blocks[agent] = newest(p.Blocks[agent], at, now)
}

// agents is what an event of a subagent changes. Its work must not hide what the session itself waits with.
func (p *pane) agents(e Event, in payload, now float64) {
	if e.Hook != ToolDone && e.Hook != ToolFailed {
		return
	}
	p.worked = newest(p.worked, e.At, now)
	if p.went == nil {
		p.went = map[string]float64{}
	}
	p.went[in.Agent] = newest(p.went[in.Agent], e.At, now)
	if asked, ok := p.Blocks[in.Agent]; ok && !before(e.At, asked, now) {
		delete(p.Blocks, in.Agent)
		p.Allowed = newest(p.Allowed, min(asked, e.At), now)
	}
}

// status is what the session does, its subagents included.
func (p *pane) status() string {
	told := max(p.Stated, p.told)
	switch {
	case len(p.Blocks) > 0:
		return statusBlocked
	case p.Allowed > 0 && p.Allowed >= told:
		return statusActive
	case (p.Status == "" || p.Status == statusIdle) && p.worked > 0 && p.worked >= told:
		return statusActive
	}
	return p.Status
}

// answered ends the question that was open before a time.
func (p *pane) answered(at, now float64) {
	p.Over = newest(p.Over, at, now)
	if p.held != nil && (p.held.At < at || p.held.At > now) {
		p.letGo()
	}
	if p.Asked != nil && (p.Asked.At < at || p.Asked.At > now) {
		p.Asked = nil
	}
}

// letGo has the hook that holds a question end without an answer.
func (p *pane) letGo() {
	if p.held != nil {
		close(p.held.over)
		p.held = nil
	}
}

// news wakes the waiter to look for mail again.
func (p *pane) news() {
	if p.waiter == nil {
		return
	}
	select {
	case p.waiter.news <- struct{}{}:
	default:
	}
}

// Log is the transcript of the Claude in a pane, "" for none.
func (b *Broker) Log(paneID string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if p := b.panes[paneID]; p != nil {
		return p.Log
	}
	return ""
}

// CodexStarted ties the launch prompt to its thread even after the hook timed out.
func (b *Broker) CodexStarted(paneID, thread string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	p := b.panes[paneID]
	return p != nil && p.Conversation == thread && p.Initial
}

// Listens only counts a live waiter. A saved launch marker cannot take a message.
func (b *Broker) Listens(paneID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	p := b.panes[paneID]
	return p != nil && p.waiter != nil
}

// BindingPrompt identifies the turn that brought back a skipped hook, even if its
// user message was written to the rollout after the pane joined the task.
func (b *Broker) BindingPrompt(paneID, thread string, text transcript.Text) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	p := b.panes[paneID]
	if p == nil || !p.BindPrompt || p.Conversation != thread {
		return false
	}
	if p.BindTurn != "" && text.TurnID != "" {
		return p.BindTurn == text.TurnID
	}
	return text.Started > 0 && text.Started <= p.Since && p.Since <= text.At
}

// CodexReported confirms the identity of a task that kept running through a restart.
func (b *Broker) CodexReported(by store.Caller) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if p := b.panes[by.Pane]; p != nil && p.Session == by.Session && p.Conversation == by.Conversation && p.Window == by.Window {
		p.confirmed = true
	}
}

// CodexSeen reports whether the pane has confirmed its thread since this server started.
func (b *Broker) CodexSeen(paneID, thread string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	p := b.panes[paneID]
	return p != nil && p.confirmed && p.Conversation == thread
}

// due is false while the signal can still be behind a running turn.
func (p *pane) due(t transcript.Turn, now float64) bool {
	return p.waiter == nil && p.Queued != 0 && t.State != transcript.Running &&
		(max(t.Started, t.WakeStarted) > p.Queued || now >= max(t.Ended, t.WakeEnded, p.Queued)+startSeconds)
}

// RetryCodex lets the delivery round send one more signal for this message.
func (b *Broker) RetryCodex(paneID, id string, t transcript.Turn) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if p := b.panes[paneID]; p != nil && p.WakeID == id && p.Attempts < 2 && p.due(t, b.now()) {
		p.Queued = 0
	}
}

// ForgetWake releases the signal only when its own message has been retired.
func (b *Broker) ForgetWake(paneID, id string) {
	b.mu.Lock()
	p := b.panes[paneID]
	if p == nil || id == "" || p.WakeID != id {
		b.mu.Unlock()
		return
	}
	p.Queued, p.Attempts, p.WakeID = 0, 0, ""
	b.mu.Unlock()
	b.save()
}

// Takes is whether something will read the mail of a pane: its waiter, or the turn of its log
// that runs, or one that just began and is not in the log yet. Codex can also be woken by queue
// until the last attempt expires.
func (b *Broker) Takes(paneID string, t transcript.Turn) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	p := b.panes[paneID]
	if p != nil && transcript.CodexThread(p.Log) != "" {
		return p.Attempts < 2 || !p.due(t, b.now())
	}
	if t.State == transcript.Running {
		return true
	}
	if p == nil {
		return false
	}
	if p.Busy == 0 {
		return p.waiter != nil
	}
	// Esc leaves the mark of the turn it ended
	return t.Ended < p.Busy && b.now() < p.Busy+startSeconds
}

// CutOff is whether only the mark of a turn that was cut off, by Esc or an error, holds back a text the user typed after
// that. Claude Code runs no hook at such an end.
func (b *Broker) CutOff(paneID string, t transcript.Turn, typed float64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	p := b.panes[paneID]
	// a newer mark is that of a turn the user starts there right now
	if p == nil || p.waiter == nil || t.State != transcript.Stopped || p.Busy == 0 || p.Busy >= t.Ended || t.Ended >= typed {
		return false
	}
	p.cut = p.Busy
	return true
}

// Deliver says that there is mail in the record for a pane. With wake it goes also to a session whose turn CutOff found
// to be cut off, but not to one where another turn began since. A Codex wake
// starts a turn, so the board checks its rollout before calling Deliver.
func (b *Broker) Deliver(paneID string, wake bool) {
	b.mu.Lock()
	p := b.panes[paneID]
	if p == nil {
		b.mu.Unlock()
		return
	}
	if wake && p.cut != 0 && p.Busy == p.cut {
		now := b.now()
		p.bounds(0, now, now)
	}
	p.news()
	codex := transcript.CodexThread(p.Log) != ""
	notify := p.waiter == nil && b.Signal != nil && codex && p.Queued == 0
	by := store.Caller{Window: p.Window, Session: p.Session, Pane: p.ID, Conversation: p.Conversation}
	b.mu.Unlock()
	if notify {
		b.queue(p, by)
	}
	if !codex {
		b.save()
	}
}

// Status is what the Claude in the left pane of a session does by its own hooks: active, blocked, completed or idle, ""
// when that is not known.
func (b *Broker) Status(session string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	// a pane can be gone without a word, also before the clock was set back
	later := func(x, y *pane) bool {
		if (x.seen > now) != (y.seen > now) {
			return y.seen > now
		}
		return cmp.Or(cmp.Compare(x.seen, y.seen), cmp.Compare(x.ID, y.ID)) > 0
	}
	var last *pane
	for _, p := range b.panes {
		if p.Session == session && p.Slot == left && (last == nil || later(p, last)) {
			last = p
		}
	}
	if last == nil {
		return ""
	}
	return last.status()
}

// of is the pane a conversation runs in, nil for none.
func (b *Broker) of(conversation string) *pane {
	if conversation == "" {
		return nil
	}
	for _, p := range b.panes {
		if p.Conversation == conversation {
			return p
		}
	}
	return nil
}
