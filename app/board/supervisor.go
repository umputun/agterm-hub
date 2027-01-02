package board

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

const (
	jobTries  = 2 // mails about one thing to one conversation of the supervisor
	toldLines = 6 // how much of a chat comes along with a text typed there
)

// tellSupervisor has the supervisor told of everything it still owes something for, and settles what it has dealt with.
// It goes by the mail its present conversation got, so a new one is told of all that is open.
func (w *Window) tellSupervisor(ctx context.Context, l *live.Look) error {
	if w.Center.Showing() {
		// the supervisor may be about to be replaced, and one at work stays with its old rules
		return nil
	}
	owed, err := w.Store.Entries(ctx, w.id,
		store.Filter{States: []string{store.StateOpen}, Kinds: []string{store.KindTurn, store.KindAnswer}},
		store.Filter{States: []string{store.StateOpen}, Authors: []string{store.AuthorUser}, NoTask: true})
	if err != nil {
		return fmt.Errorf("read what is open for the supervisor: %w", err)
	}
	if len(owed) == 0 {
		return nil
	}
	boss := w.live.Supervisor()
	b := bossNow{Task: boss, why: w.live.Obstacle(ctx, boss, l)}
	var ok bool
	if b.found, ok = w.live.Find(boss, l); ok {
		if b.turn, err = w.live.Turn(b.found.Agent, b.found.Conversation, false); err != nil {
			return err
		}
	}
	for _, e := range owed {
		if err := w.tell(ctx, e, b, l); err != nil {
			return err
		}
	}
	return nil
}

// bossNow is the supervisor in one round.
type bossNow struct {
	store.Task
	found live.Found
	turn  agents.Turn
	why   error // why it can take no mail now
}

func (w *Window) tell(ctx context.Context, e store.Entry, b bossNow, l *live.Look) error {
	if e.Kind == store.KindText {
		if waits, err := w.waitsForAnswer(ctx, e); err != nil || waits {
			return err
		}
	}
	all, err := w.Store.Mail(ctx, e.ID)
	if err != nil {
		return fmt.Errorf("read the mail about line %d: %w", e.ID, err)
	}
	mail := slices.DeleteFunc(all, func(m store.Message) bool {
		return m.Kind != store.MailJob || m.Conversation != b.Conversation
	})
	// the supervisor could not take a text for so long that it goes back
	late := e.Author == store.AuthorUser && b.why != nil && !errors.Is(b.why, live.ErrReturning) && w.now() > e.Created+rows.StartSeconds
	if len(mail) > 0 {
		if done, err := w.toldBefore(ctx, e, mail[len(mail)-1], b, late); err != nil || done {
			return err
		}
	}
	switch {
	case len(mail) >= jobTries:
		return w.letGo(ctx, e, b.turn.Failure)
	case b.why == nil:
		text, err := w.told(ctx, e, len(mail) > 0, l)
		if err != nil {
			return err
		}
		if _, err := w.Store.Post(ctx, store.Message{Kind: store.MailJob, Text: text, Session: b.Session, Pane: b.Pane, Conversation: b.Conversation, Log: e.ID,
			Out: true}); err != nil {
			return w.stored(err)
		}
		w.live.Boss().Notify(b.Pane, false)
	case late:
		_, err := w.Store.FailEntry(ctx, w.id, e.ID, supervisorDown+": "+b.why.Error())
		return w.stored(err)
	}
	return nil
}

// toldBefore tells whether the last mail about a line still stands, and ends what came of it.
func (w *Window) toldBefore(ctx context.Context, e store.Entry, last store.Message, b bossNow, late bool) (bool, error) {
	switch {
	case last.Delivered == nil || !workEnded(b.turn) || b.turn.Ended <= *last.Delivered:
		if late {
			// this fails the line only when the supervisor has not picked the mail up at this moment
			return true, w.stored(w.Store.FailMessage(ctx, last.ID, supervisorDown+": "+b.why.Error()))
		}
		return true, nil
	case e.Kind == store.KindText && e.View == store.ViewChat && w.subagentWorks(ctx, e.Chat, *last.Delivered, b):
		return true, nil
	case e.Kind == store.KindAnswer && b.turn.State == agents.Ended:
		_, err := w.Store.SettleEntry(ctx, w.id, e.ID)
		return true, w.stored(err)
	}
	return false, nil
}

func (w *Window) stored(err error) error {
	if err == nil || errors.Is(err, store.ErrNotFound) || store.IsRefused(err) {
		return nil
	}
	return fmt.Errorf("write the record: %w", err)
}

// subagentWorks tells whether a subagent works on a text of a chat that the supervisor got at since, or asks the user for a
// permission.
func (w *Window) subagentWorks(ctx context.Context, chat int64, since float64, b bossNow) bool {
	if b.turn.State == agents.Ended {
		return live.Runs(b.found.Session) || b.found.Status == agterm.StatusBlocked
	}
	// after a turn that was cut off the status tells nothing, while a subagent at work goes on by itself
	subagent, err := w.Store.AgentOf(ctx, w.id, chat, b.Conversation)
	if err != nil || subagent == "" {
		return false
	}
	seen := w.live.Boss().SubagentSeen(b.found.Conversation, subagent)
	return seen > since && w.now() < seen+rows.RunsSeconds
}

// waitsForAnswer tells whether a session still owes an answer for a text, or the supervisor has one to read.
func (w *Window) waitsForAnswer(ctx context.Context, e store.Entry) (bool, error) {
	fail := func(err error) (bool, error) {
		return false, fmt.Errorf("read what was asked for line %d: %w", e.ID, err)
	}
	asks, err := w.Store.Entries(ctx, w.id, store.Filter{ReplyTo: e.ID, Kinds: []string{store.KindAsk}})
	if err != nil {
		return fail(err)
	}
	for _, ask := range asks {
		if ask.State == store.StateOpen {
			return true, nil
		}
		answers, err := w.Store.Entries(ctx, w.id, store.Filter{ReplyTo: ask.ID, Kinds: []string{store.KindAnswer}, States: []string{store.StateOpen}})
		if err != nil {
			return fail(err)
		}
		if len(answers) > 0 {
			return true, nil
		}
	}
	return false, nil
}

// letGo ends a line the supervisor left open twice. failure is the error that ended its last turn, "" for none.
func (w *Window) letGo(ctx context.Context, e store.Entry, failure string) error {
	if e.Kind == store.KindTurn {
		t, err := w.Store.Listed(ctx, w.id, e.Task)
		if err != nil {
			return w.stored(err)
		}
		if e.Reason == store.ReasonRuns && t.Need == 0 {
			return w.stored(w.Store.DropTurn(ctx, e.Task))
		}
		return w.stored(w.Store.Surface(ctx, e, cmp.Or(e.Text, turnUnknown)))
	}
	about, err := w.Store.Entries(ctx, w.id, store.Filter{ReplyTo: e.ID})
	if err != nil {
		return fmt.Errorf("read what came of line %d: %w", e.ID, err)
	}
	reason := supervisorSilent
	if failure != "" {
		reason = supervisorDown + ": " + failure
	}
	if slices.ContainsFunc(about, func(a store.Entry) bool {
		return a.Task > 0 || a.Author == store.AuthorSupervisor && a.Kind == store.KindText
	}) {
		reason = partly
	}
	_, err = w.Store.FailEntry(ctx, w.id, e.ID, reason)
	return w.stored(err)
}

// told is what the supervisor reads about an open line.
func (w *Window) told(ctx context.Context, e store.Entry, again bool, l *live.Look) (string, error) {
	switch e.Kind {
	case store.KindTurn:
		return w.toldTurn(ctx, e, l)
	case store.KindAnswer:
		ask, err := w.entry(ctx, e.ReplyTo)
		if err != nil {
			return "", err
		}
		about, err := w.entry(ctx, ask.ReplyTo)
		if err != nil {
			return "", err
		}
		where, known, err := w.around(ctx, about)
		return fmt.Sprintf("answer to ask %d, for entry %d%s. You asked: %s\n\n%s\n\nWhat the user typed there:\n\n%s%s",
			ask.ID, about.ID, where, ask.Text, words.Quoted(e.Text), words.Quoted(about.Text), known), err
	}
	place := "Chat, where the user asks questions"
	if e.View == store.ViewTasks || e.View == store.ViewAsked {
		place = "Tasks, where the user gives work"
	}
	where, known, err := w.around(ctx, e)
	if err != nil {
		return "", err
	}
	res := strings.TrimSpace(fmt.Sprintf("entry %d, typed by the user in %s%s. %s", e.ID, place, where, e.Context)) + "\n\n" + words.Quoted(e.Text) + known
	if again {
		res += fmt.Sprintf("\n\nIt is still open. Do what is left of it, then run done %d.", e.ID)
	}
	return res, nil
}

// toldTurn is what the supervisor reads about a turn that did not say where its task stands.
func (w *Window) toldTurn(ctx context.Context, e store.Entry, l *live.Look) (string, error) {
	t, err := w.Store.Listed(ctx, w.id, e.Task)
	if err != nil {
		return "", err
	}
	res := fmt.Sprintf("turn %d: task %d, %s, ended its turn and did not say where it stands. Its last reply:\n\n%s", e.ID, t.ID, t.Title, words.Quoted(cmp.Or(e.Text, "(none)")))
	typed, err := w.Store.Newest(ctx, w.id, 1, store.Filter{Tasks: []int64{t.ID}, Authors: []string{store.AuthorUser, store.AuthorProgram}, Kinds: []string{store.KindText},
		States: []string{store.StateSettled}, Until: e.Ended()})
	if err != nil {
		return "", fmt.Errorf("read what was sent to task %d: %w", t.ID, err)
	}
	if len(typed) > 0 {
		who := "the user typed"
		if typed[0].Author == store.AuthorProgram {
			who = "a program, not the user, sent"
		}
		res += "\n\nWhat " + who + " there last:\n\n" + words.Quoted(typed[0].Text)
	}
	s, there := w.live.Find(t, l)
	switch {
	case e.Reason == store.ReasonRuns:
		res += "\n\nSomething it started still runs in its session and can wake it, such as a review, a test run or a wait, so it is not finished. " +
			"Settle it as need only when the reply asks the user something, and as stage when you cannot tell."
	case there && !live.Runs(s.Session):
		res += "\n\nNothing runs in its session that would wake it: settle it as waiting, or as finalizing for its own approved merge, checks or deploy, " +
			"only when the reply, or its report before, names a timer or another session that will, or as waiting when the user " +
			"keeps the session open and it needs nothing from them. Any other wait is need."
	}
	switch t.Stage {
	case store.StageWaiting:
		res += "\n\nIt reported before that it waits:\n\n" + words.Quoted(t.Line)
	case store.StageFinalizing:
		// unlike a wait, this stage outlives a question, which takes the line of the task
		said, bad := w.Store.Newest(ctx, w.id, 1, store.Filter{Tasks: []int64{t.ID}, Authors: []string{store.AuthorSession},
			Kinds: []string{store.KindStage}, Context: store.StageFinalizing, Until: e.Ended()})
		if bad != nil {
			return "", fmt.Errorf("read what task %d reported: %w", t.ID, bad)
		}
		if len(said) > 0 {
			res += "\n\nIt reported before that it is finalizing:\n\n" + words.Quoted(said[0].Text)
		}
	}
	asked, err := w.entry(ctx, t.Need)
	if err != nil || asked.ID == 0 {
		return res, err
	}
	return res + "\n\nIt asked the user this before, and it still waits:\n\n" + words.Quoted(asked.WithChoices()) +
		"\n\nWhen the reply asks nothing new, settle it as stage and the question stays. When it does, settle it as need with both questions and the answers " +
		"offered for them in the text.", nil
}

// around is what the supervisor needs beside the words of a text: the chat it stands in with its subagent, and after the
// words the lines its chat had before it and the tasks it started.
func (w *Window) around(ctx context.Context, e store.Entry) (where, known string, err error) {
	if e.Chat > 0 { //nolint:nestif // two reads for a chat
		where = fmt.Sprintf(", chat %d", e.Chat)
		if e.View == store.ViewChat {
			// before all quoted text, since an agent can cut the end of a long mail
			subagent, bad := w.Store.AgentOf(ctx, w.id, e.Chat, w.live.Supervisor().Conversation)
			if bad != nil {
				return "", "", fmt.Errorf("read the subagent of chat %d: %w", e.Chat, bad)
			}
			where += ". Its subagent: " + cmp.Or(subagent, "none yet")
		}
		before, bad := w.Store.Newest(ctx, w.id, toldLines, store.Filter{Chats: []int64{e.Chat}, Before: e.ID})
		if bad != nil {
			return "", "", fmt.Errorf("read chat %d: %w", e.Chat, bad)
		}
		if len(before) > 0 {
			known = fmt.Sprintf("\n\nBefore that in chat %d, which is what the words there are about:\n\n%s", e.Chat, chatted(before))
		}
	}
	parts, err := w.parts(ctx)
	if err != nil {
		return "", "", err
	}
	if own := parts[e.ID]; len(own) > 0 {
		started := make([]string, len(own))
		for i, p := range own {
			started[i] = fmt.Sprintf("\n- part %d: task %d, %s, in %s", p.part, p.task.ID, p.task.Title, p.task.Project)
		}
		known += "\n\nIt started:" + strings.Join(started, "")
	}
	return where, known, nil
}

// chatted is the lines of a chat, each with who said it, as the supervisor and its subagents read them.
func chatted(lines []store.Entry) string {
	res := speakers(lines)
	for i, e := range lines {
		res[i] += ":\n" + words.Quoted(e.Text)
	}
	return strings.Join(res, "\n\n")
}

// speakers is who said each line of a chat, for the supervisor and its subagents.
func speakers(lines []store.Entry) []string {
	answered := map[int64]bool{}
	for _, e := range lines {
		if e.Context == store.KindAnswer {
			answered[e.ReplyTo] = true
		}
	}
	res := make([]string, len(lines))
	for i, e := range lines {
		switch {
		case e.Author != store.AuthorUser:
			res[i] = "You"
		case e.State == store.StateOpen && answered[e.ID]:
			res[i] = "The user, answered but not done"
		case e.State == store.StateOpen:
			res[i] = "The user, not answered yet"
		default:
			res[i] = "The user"
		}
	}
	return res
}

// started is a task that was made from one part of a text.
type started struct {
	part int
	task store.Task
}

// parts are the tasks each text started, in the order of its parts.
func (w *Window) parts(ctx context.Context) (map[int64][]started, error) {
	current, filed, err := w.Store.Lists(ctx, w.id)
	if err != nil {
		return nil, fmt.Errorf("read the tasks: %w", err)
	}
	res := map[int64][]started{}
	for _, t := range slices.Concat(current, filed) {
		if entry, part := t.MadeFrom(); entry != 0 {
			res[entry] = append(res[entry], started{part: part, task: t})
		}
	}
	for _, own := range res {
		slices.SortStableFunc(own, func(a, b started) int { return a.part - b.part })
	}
	return res, nil
}

// surfaceUnheard makes the end of a turn a question to the user when the supervisor could not be told of it. One that was
// answered in its session is dropped, or a supervisor that comes back would ask about it again.
func (w *Window) surfaceUnheard(ctx context.Context, l *live.Look) error {
	why := w.live.Obstacle(ctx, w.live.Supervisor(), l)
	switch {
	case why == nil:
		w.deafSince = 0
	case w.deafSince == 0:
		w.deafSince = w.now()
	}
	// one that just started, or is between two turns, takes no mail for a moment
	deaf := why != nil && w.now() > w.deafSince+rows.StartSeconds
	for _, r := range w.rows {
		turns, err := w.Store.Newest(ctx, w.id, 1, store.Filter{Tasks: []int64{r.ID}, Kinds: []string{store.KindTurn}, States: []string{store.StateOpen, store.StateFailed}})
		if err != nil {
			return fmt.Errorf("read the turns of task %d: %w", r.ID, err)
		}
		if len(turns) == 0 {
			continue
		}
		turn := turns[0]
		// one with something still running is over once that woke the session. It is no question to the user, unless one of the
		// task waits already, whose answer it would hold back. Else it stays open for a supervisor that comes back
		still, failed := turn.Reason == store.ReasonRuns, turn.State == store.StateFailed
		drop := r.Turn.Typed > turn.Ended()
		if !drop && still {
			if drop, err = w.woke(ctx, r, turn.Ended()); err != nil {
				return err
			}
			drop = drop || failed && r.Question == 0
		}
		shows := r.Turn.Over
		if still {
			shows = r.Question > 0
		}
		switch {
		case drop:
			err = w.Store.DropTurn(ctx, r.ID)
		case shows && (deaf || failed):
			err = w.Store.Surface(ctx, turn, cmp.Or(turn.Text, turnUnknown))
		}
		if err = w.stored(err); err != nil {
			return err
		}
	}
	return nil
}

// woke tells whether the session went on by itself since that end. After a remark or a question of the supervisor, what
// it said there still waits.
func (w *Window) woke(ctx context.Context, r *rows.Row, ended float64) (bool, error) {
	if r.Turn.Began <= ended {
		return false, nil
	}
	t, err := w.Store.Listed(ctx, w.id, r.ID)
	if err != nil {
		return false, err
	}
	remark, err := w.Store.LastDelivered(ctx, t.ID, store.MailForward, store.MailProgram)
	if err != nil {
		return false, fmt.Errorf("read what task %d got: %w", t.ID, err)
	}
	asks, err := w.Store.AsksDelivered(ctx, store.Address{Session: t.Session, Pane: t.Pane, Conversation: t.Conversation})
	if err != nil {
		return false, fmt.Errorf("read what task %d was asked: %w", t.ID, err)
	}
	return ended >= remark && !slices.ContainsFunc(asks, func(at float64) bool { return math.Abs(r.Turn.Began-at) < rows.AskSeconds }), nil
}
