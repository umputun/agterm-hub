package board

import (
	"context"
	"fmt"
	"slices"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/autopilot"
	"github.com/umputun/agterm-hub/app/store"
)

const lightIdle = statusIdle

// work is a task or an open text of the user that something works on.
type work struct {
	text bool
	id   int64
}

// light is how the hub's own row in the sidebar says how its tasks stand.
type light struct {
	shown    string // what agterm has
	lit      string // what the last round wanted
	open     map[work]bool
	ended    map[work]bool // what ended since something was at work last
	finished bool          // the last work ended with a result, and the user has not used the page since
}

func newLight() light { return light{lit: lightIdle, open: map[work]bool{}, ended: map[work]bool{}} }

// showLight shows it when it changed. A write that fails is made again by the next round.
func (w *Window) showLight(ctx context.Context) error {
	if w.lit.lit == statusCompleted && w.lit.shown == statusIdle {
		// the user cleared it in agterm
		w.lit.finished = false
	}
	want, err := w.wantedLight(ctx)
	if err != nil {
		return err
	}
	if want != w.lit.shown {
		s := agterm.Status{Window: w.id, Session: w.Hub.Session, Status: want, Blink: want == statusActive}
		if err := w.Agterm.SetStatus(ctx, s); err != nil {
			log.Printf("[DEBUG] the row of the hub in the sidebar keeps its state: %v", err)
			return nil
		}
		w.lit.shown = want
	}
	w.lit.lit = want
	next := *w.last.Load()
	next.light = want
	w.last.Store(&next)
	return nil
}

// Touched ends the green light once the user uses the page.
func (w *Window) Touched(ctx context.Context) error {
	w.busy.Lock()
	defer w.busy.Unlock()
	lit := w.lit.finished
	w.lit.finished, w.lit.ended = false, map[work]bool{}
	if !lit {
		return nil
	}
	return w.showLight(ctx)
}

func (w *Window) wantedLight(ctx context.Context) (string, error) {
	on := w.board()
	texts, err := w.openTexts(ctx)
	if err != nil {
		return "", err
	}
	for _, id := range texts {
		on.now[work{text: true, id: id}] = true
	}
	if err = w.settleWork(ctx, on); err != nil {
		return "", err
	}
	own, err := w.supervisorState(ctx)
	switch {
	case err != nil:
		return "", err
	case on.needs || own == statusBlocked:
		return statusBlocked, nil
	case len(on.now) > 0 || own == statusActive:
		return statusActive, nil
	case w.lit.finished:
		return statusCompleted, nil
	}
	return statusIdle, nil
}

// onBoard is what the light goes by.
type onBoard struct {
	rows       []*Row // without what is out of sight
	needs      bool   // one waits for the user
	now, still map[work]bool
	put        bool // a task at work was paused or snoozed
}

func (w *Window) board() onBoard {
	res := onBoard{now: map[work]bool{}, still: map[work]bool{}}
	for _, r := range w.rows {
		if r.Quiet {
			continue
		}
		at := work{id: r.ID}
		if r.Snoozed > 0 || r.State == store.StagePaused {
			res.still[at] = true
			res.put = res.put || w.lit.open[at]
		}
		if r.State == store.StageWaiting {
			res.still[at] = true
		}
		if r.Snoozed > 0 {
			continue
		}
		res.rows = append(res.rows, r)
		res.needs = res.needs || r.Answer || r.State == rowNeeds && !r.Aside && (r.Need == 0 || !r.Answered) && !r.goesOn()
		if r.Sending && !r.Again || r.works() {
			res.now[at] = true
		}
	}
	return res
}

// works tells whether a row counts as work of its session. An opening one does.
func (r *Row) works() bool {
	switch r.State {
	case rowCompleted, store.StageMoved, store.StageWaiting, store.StagePaused, store.StageStopped, rowUnknown:
		return false
	}
	return !r.Aside
}

// goesOn tells whether the question of a row is about to be answered without the user.
func (r *Row) goesOn() bool { return r.Clock != nil && r.Clock.State != string(autopilot.Failed) }

// settleWork finds what ended since the last round, and whether all of it ended well.
func (w *Window) settleWork(ctx context.Context, on onBoard) error {
	if on.put {
		// a snooze or a pause of the last one at work is no news about one that ended before it
		w.lit.finished, w.lit.ended = false, map[work]bool{}
	}
	ended := map[work]bool{}
	for at := range w.lit.open {
		if on.now[at] || on.still[at] {
			continue
		}
		if at.text {
			// what goes on for a chat that was cleared shows nowhere, and is no work that ended either
			gone, err := w.cleared(ctx, at.id)
			if err != nil {
				return err
			}
			if gone {
				continue
			}
		}
		ended[at] = true
	}
	if len(ended) > 0 {
		w.lit.ended = ended
	}
	w.lit.open = on.now
	if len(w.lit.ended) > 0 && len(on.now) == 0 {
		loose, err := w.looseEnds(ctx, on.rows)
		if err != nil {
			return err
		}
		w.lit.finished = !loose
		for at := range w.lit.ended {
			well, err := w.succeeded(ctx, at)
			if err != nil {
				return err
			}
			w.lit.finished = w.lit.finished && well
		}
		w.lit.ended = map[work]bool{}
	}
	// the one the user stopped has no why, and needs nothing
	if slices.ContainsFunc(on.rows, func(r *Row) bool { return r.Why != "" || len(r.Unsent) > 0 || r.Answer }) {
		w.lit.finished = false
	}
	return nil
}

// openTexts are the open texts of the user that no task has, without those of a chat that was cleared.
func (w *Window) openTexts(ctx context.Context) ([]int64, error) {
	open := store.Filter{NoTask: true, Authors: []string{store.AuthorUser}, States: []string{store.StateOpen}}
	lines, err := w.Store.Entries(ctx, w.id, open)
	if err != nil {
		return nil, fmt.Errorf("read the open texts: %w", err)
	}
	if len(lines) == 0 {
		return nil, nil
	}
	chats, err := w.chatIDs(ctx)
	if err != nil {
		return nil, err
	}
	var res []int64
	for _, e := range lines {
		if e.Chat == 0 || chats[e.Chat] {
			res = append(res, e.ID)
		}
	}
	return res, nil
}

// chatIDs are the chats that were not cleared.
func (w *Window) chatIDs(ctx context.Context) (map[int64]bool, error) {
	all, err := w.Store.Chats(ctx, w.id)
	if err != nil {
		return nil, fmt.Errorf("read the chats: %w", err)
	}
	res := map[int64]bool{}
	for _, c := range all {
		res[c.ID] = true
	}
	return res, nil
}

// cleared tells whether a text stands in a chat that was cleared.
func (w *Window) cleared(ctx context.Context, entry int64) (bool, error) {
	e, err := w.entry(ctx, entry)
	if err != nil || e.Chat == 0 {
		return false, err
	}
	chats, err := w.chatIDs(ctx)
	return !chats[e.Chat], err
}

// supervisorState is blocked while the supervisor waits for the user in its terminal, active while it works, else "".
func (w *Window) supervisorState(ctx context.Context) (string, error) {
	boss, l := w.supervisor(), w.last.Load().look
	if boss.Conversation == "" {
		asks, err := w.Sessions.Trust(ctx, w.place(), boss.Agent, boss.Session)
		if err != nil {
			return "", fmt.Errorf("look at the supervisor: %w", err)
		}
		if asks {
			return statusBlocked, nil
		}
		return "", nil
	}
	s, ok := w.live(boss, l)
	if !ok {
		return "", nil
	}
	turn, err := w.turn(s.agent, s.conversation, false)
	if err != nil {
		return "", err
	}
	turn = w.drawn(ctx, boss, s, turn)
	if w.asks(ctx, boss, s, turn) {
		return statusBlocked, nil
	}
	if status, _ := w.stands(s.Session, turn); status == statusActive {
		return statusActive, nil
	}
	return "", nil
}

// succeeded tells whether a task that ended has its result and a text its answer. A question back is none, and the answer
// of a task needs the user until it was read.
func (w *Window) succeeded(ctx context.Context, at work) (bool, error) {
	if !at.text {
		t, err := w.Store.Task(ctx, w.id, at.id)
		if err != nil {
			return false, ignoreMissing(err)
		}
		if t.Result == 0 {
			return false, nil
		}
		e, err := w.entry(ctx, t.Result)
		return e.ID > 0 && e.Context != store.StageMoved && e.Context != store.KindAnswer, err
	}
	e, err := w.entry(ctx, at.id)
	if err != nil || e.State != store.StateSettled {
		return false, err
	}
	answers, err := w.Store.Entries(ctx, w.id, store.Filter{ReplyTo: at.id, Authors: []string{store.AuthorSupervisor}, Context: store.KindAnswer})
	if err != nil {
		return false, fmt.Errorf("read the answers to a text: %w", err)
	}
	return len(answers) > 0, nil
}

// looseEnds tells whether something still waits for the user although nothing works.
func (w *Window) looseEnds(ctx context.Context, rows []*Row) (bool, error) {
	if slices.ContainsFunc(rows, func(r *Row) bool { return r.State == rowUnknown || r.Aside }) {
		return true, nil
	}
	chats, err := w.chats(ctx)
	if err != nil {
		return false, err
	}
	given, latest, err := w.talk(ctx, chats)
	if err != nil {
		return false, err
	}
	texts := given
	for _, c := range chats {
		texts = append(texts, c.lines...)
		// one typed in Tasks is no reason to think that the user read what was asked in its chat
		newest := int64(0)
		for _, e := range c.lines {
			if e.View == store.ViewChat && e.Author == store.AuthorUser {
				newest = e.ID
			}
		}
		for _, e := range c.lines {
			if e.View == store.ViewChat && e.Author == store.AuthorSupervisor && e.ID > newest {
				latest = append(latest, e)
			}
		}
	}
	return slices.ContainsFunc(texts, func(e store.Entry) bool { return e.Author == store.AuthorUser && e.State == store.StateFailed }) ||
		slices.ContainsFunc(latest, func(e store.Entry) bool { return e.Context == store.KindOpen }), nil
}

// workEnded tells whether the last turn of a session is over.
func workEnded(t agents.Turn) bool {
	return t.State == agents.Ended || t.State == agents.Stopped
}
