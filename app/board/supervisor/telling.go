package supervisor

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
	down        = "agterm-hub's supervisor cannot take it now"
	silent      = "agterm-hub's supervisor did nothing with it"
	partly      = "agterm-hub's supervisor did not say that all of this is dealt with"
	turnUnknown = "It stopped without saying where it stands. Look at its last reply"

	jobTries  = 2 // mails about one thing to one conversation of the supervisor
	toldLines = 6 // how much of a chat comes along with a text typed there
)

// Telling has the supervisor told of what it has to deal with, and gives the user what it did not.
type Telling struct {
	p         Params
	deafSince float64 // when it could take no mail any more, 0 while it can
}

type tellingStore interface {
	AgentOf(ctx context.Context, window string, chat int64, conversation string) (string, error)
	Entries(ctx context.Context, window string, anyOf ...store.Filter) ([]store.Entry, error)
	Newest(ctx context.Context, window string, limit int, f store.Filter) ([]store.Entry, error)
	SettleEntry(ctx context.Context, window string, entry int64) (bool, error)
	FailEntry(ctx context.Context, window string, entry int64, reason string) (bool, error)
	Post(ctx context.Context, m store.Message) (string, error)
	Mail(ctx context.Context, line int64) ([]store.Message, error)
	AsksDelivered(ctx context.Context, to store.Address) ([]float64, error)
	LastDelivered(ctx context.Context, task int64, kinds ...string) (float64, error)
	FailMessage(ctx context.Context, id, reason string) error
	DropTurn(ctx context.Context, task int64) error
	Surface(ctx context.Context, turn store.Entry, text string) error
	Listed(ctx context.Context, window string, id int64) (store.Task, error)
}

// Tell has the supervisor told of everything it still owes something for, and settles what it has dealt with.
// It goes by the mail its present conversation got, so a new one is told of all that is open.
func (tl *Telling) Tell(ctx context.Context, l *live.Look) error {
	if tl.p.Center.Showing() {
		// the supervisor may be about to be replaced, and one at work stays with its old rules
		return nil
	}
	owed, err := tl.p.Store.Entries(ctx, tl.p.Hub.Window,
		store.Filter{States: []string{store.StateOpen}, Kinds: []string{store.KindTurn, store.KindAnswer}},
		store.Filter{States: []string{store.StateOpen}, Authors: []string{store.AuthorUser}, NoTask: true})
	if err != nil {
		return fmt.Errorf("read what is open for the supervisor: %w", err)
	}
	if len(owed) == 0 {
		return nil
	}
	boss := tl.p.Live.Supervisor()
	b := bossNow{Task: boss, why: tl.p.Live.Obstacle(ctx, boss, l)}
	var ok bool
	if b.found, ok = tl.p.Live.Find(boss, l); ok {
		if b.turn, err = tl.p.Live.Turn(b.found.Agent, b.found.Conversation, false); err != nil {
			return err
		}
	}
	for _, e := range owed {
		if err := tl.tell(ctx, e, b, l); err != nil {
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

func (tl *Telling) tell(ctx context.Context, e store.Entry, b bossNow, l *live.Look) error {
	if e.Kind == store.KindText {
		if waits, err := tl.waitsForAnswer(ctx, e); err != nil || waits {
			return err
		}
	}
	all, err := tl.p.Store.Mail(ctx, e.ID)
	if err != nil {
		return fmt.Errorf("read the mail about line %d: %w", e.ID, err)
	}
	mail := slices.DeleteFunc(all, func(m store.Message) bool {
		return m.Kind != store.MailJob || m.Conversation != b.Conversation
	})
	// the supervisor could not take a text for so long that it goes back
	late := e.Author == store.AuthorUser && b.why != nil && !errors.Is(b.why, live.ErrReturning) && tl.p.Live.Now() > e.Created+rows.StartSeconds
	if len(mail) > 0 {
		if done, err := tl.toldBefore(ctx, e, mail[len(mail)-1], b, late); err != nil || done {
			return err
		}
	}
	switch {
	case len(mail) >= jobTries:
		return tl.letGo(ctx, e, b.turn.Failure)
	case b.why == nil:
		text, err := tl.told(ctx, e, len(mail) > 0, l)
		if err != nil {
			return err
		}
		job := store.Message{
			Kind:         store.MailJob,
			Text:         text,
			Session:      b.Session,
			Pane:         b.Pane,
			Conversation: b.Conversation,
			Log:          e.ID,
			Out:          true,
		}
		if _, err := tl.p.Store.Post(ctx, job); err != nil {
			return store.IgnoreLate(err)
		}
		tl.p.Live.Boss().Notify(b.Pane, false)
	case late:
		_, err := tl.p.Store.FailEntry(ctx, tl.p.Hub.Window, e.ID, down+": "+b.why.Error())
		return store.IgnoreLate(err)
	}
	return nil
}

// toldBefore tells whether the last mail about a line still stands, and ends what came of it.
func (tl *Telling) toldBefore(ctx context.Context, e store.Entry, last store.Message, b bossNow, late bool) (bool, error) {
	switch {
	case last.Delivered == nil || !live.WorkEnded(b.turn) || b.turn.Ended <= *last.Delivered:
		if late {
			// this fails the line only when the supervisor has not picked the mail up at this moment
			return true, store.IgnoreLate(tl.p.Store.FailMessage(ctx, last.ID, down+": "+b.why.Error()))
		}
		return true, nil
	case e.Kind == store.KindText && e.View == store.ViewChat && tl.subagentWorks(ctx, e.Chat, *last.Delivered, b):
		return true, nil
	case e.Kind == store.KindAnswer && b.turn.State == agents.Ended:
		_, err := tl.p.Store.SettleEntry(ctx, tl.p.Hub.Window, e.ID)
		return true, store.IgnoreLate(err)
	}
	return false, nil
}

// subagentWorks tells whether a subagent works on a text of a chat that the supervisor got at since, or asks the user for a
// permission.
func (tl *Telling) subagentWorks(ctx context.Context, chat int64, since float64, b bossNow) bool {
	if b.turn.State == agents.Ended {
		return live.Runs(b.found.Session) || b.found.Status == agterm.StatusBlocked
	}
	// after a turn that was cut off the status tells nothing, while a subagent at work goes on by itself
	subagent, err := tl.p.Store.AgentOf(ctx, tl.p.Hub.Window, chat, b.Conversation)
	if err != nil || subagent == "" {
		return false
	}
	seen := tl.p.Live.Boss().SubagentSeen(b.found.Conversation, subagent)
	return seen > since && tl.p.Live.Now() < seen+rows.RunsSeconds
}

// waitsForAnswer tells whether a session still owes an answer for a text, or the supervisor has one to read.
func (tl *Telling) waitsForAnswer(ctx context.Context, e store.Entry) (bool, error) {
	fail := func(err error) (bool, error) {
		return false, fmt.Errorf("read what was asked for line %d: %w", e.ID, err)
	}
	asks, err := tl.p.Store.Entries(ctx, tl.p.Hub.Window, store.Filter{ReplyTo: e.ID, Kinds: []string{store.KindAsk}})
	if err != nil {
		return fail(err)
	}
	for _, ask := range asks {
		if ask.State == store.StateOpen {
			return true, nil
		}
		open := store.Filter{
			ReplyTo: ask.ID,
			Kinds:   []string{store.KindAnswer},
			States:  []string{store.StateOpen},
		}
		answers, err := tl.p.Store.Entries(ctx, tl.p.Hub.Window, open)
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
func (tl *Telling) letGo(ctx context.Context, e store.Entry, failure string) error {
	if e.Kind == store.KindTurn {
		t, err := tl.p.Store.Listed(ctx, tl.p.Hub.Window, e.Task)
		if err != nil {
			return store.IgnoreLate(err)
		}
		if e.Reason == store.ReasonRuns && t.Need == 0 {
			return store.IgnoreLate(tl.p.Store.DropTurn(ctx, e.Task))
		}
		return store.IgnoreLate(tl.p.Store.Surface(ctx, e, cmp.Or(e.Text, turnUnknown)))
	}
	about, err := tl.p.Store.Entries(ctx, tl.p.Hub.Window, store.Filter{ReplyTo: e.ID})
	if err != nil {
		return fmt.Errorf("read what came of line %d: %w", e.ID, err)
	}
	reason := silent
	if failure != "" {
		reason = down + ": " + failure
	}
	if slices.ContainsFunc(about, func(a store.Entry) bool {
		return a.Task > 0 || a.Author == store.AuthorSupervisor && a.Kind == store.KindText
	}) {
		reason = partly
	}
	_, err = tl.p.Store.FailEntry(ctx, tl.p.Hub.Window, e.ID, reason)
	return store.IgnoreLate(err)
}

// told is what the supervisor reads about an open line.
func (tl *Telling) told(ctx context.Context, e store.Entry, again bool, l *live.Look) (string, error) {
	switch e.Kind {
	case store.KindTurn:
		return tl.toldTurn(ctx, e, l)
	case store.KindAnswer:
		ask, err := tl.p.Talk.Entry(ctx, e.ReplyTo)
		if err != nil {
			return "", err
		}
		about, err := tl.p.Talk.Entry(ctx, ask.ReplyTo)
		if err != nil {
			return "", err
		}
		where, known, err := tl.around(ctx, about)
		return fmt.Sprintf("answer to ask %d, for entry %d%s. You asked: %s\n\n%s\n\nWhat the user typed there:\n\n%s%s",
			ask.ID, about.ID, where, ask.Text, words.Quoted(e.Text), words.Quoted(about.Text), known), err
	}
	place := "Chat, where the user asks questions"
	if e.View == store.ViewTasks || e.View == store.ViewAsked {
		place = "Tasks, where the user gives work"
	}
	where, known, err := tl.around(ctx, e)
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
func (tl *Telling) toldTurn(ctx context.Context, e store.Entry, l *live.Look) (string, error) {
	t, err := tl.p.Store.Listed(ctx, tl.p.Hub.Window, e.Task)
	if err != nil {
		return "", err
	}
	res := fmt.Sprintf("turn %d: task %d, %s, ended its turn and did not say where it stands. Its last reply:\n\n%s", e.ID, t.ID, t.Title, words.Quoted(cmp.Or(e.Text, "(none)")))
	sent := store.Filter{
		Tasks:   []int64{t.ID},
		Authors: []string{store.AuthorUser, store.AuthorProgram},
		Kinds:   []string{store.KindText},
		States:  []string{store.StateSettled},
		Until:   e.Ended(),
	}
	typed, err := tl.p.Store.Newest(ctx, tl.p.Hub.Window, 1, sent)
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
	s, there := tl.p.Live.Find(t, l)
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
		reports := store.Filter{
			Tasks:   []int64{t.ID},
			Authors: []string{store.AuthorSession},
			Kinds:   []string{store.KindStage},
			Context: store.StageFinalizing,
			Until:   e.Ended(),
		}
		said, bad := tl.p.Store.Newest(ctx, tl.p.Hub.Window, 1, reports)
		if bad != nil {
			return "", fmt.Errorf("read what task %d reported: %w", t.ID, bad)
		}
		if len(said) > 0 {
			res += "\n\nIt reported before that it is finalizing:\n\n" + words.Quoted(said[0].Text)
		}
	}
	asked, err := tl.p.Talk.Entry(ctx, t.Need)
	if err != nil || asked.ID == 0 {
		return res, err
	}
	return res + "\n\nIt asked the user this before, and it still waits:\n\n" + words.Quoted(asked.WithChoices()) +
		"\n\nWhen the reply asks nothing new, settle it as stage and the question stays. When it does, settle it as need with both questions and the answers " +
		"offered for them in the text.", nil
}

// around is what the supervisor needs beside the words of a text: the chat it stands in with its subagent, and after the
// words the lines its chat had before it and the tasks it started.
func (tl *Telling) around(ctx context.Context, e store.Entry) (where, known string, err error) {
	if e.Chat > 0 { //nolint:nestif // two reads for a chat
		where = fmt.Sprintf(", chat %d", e.Chat)
		if e.View == store.ViewChat {
			// before all quoted text, since an agent can cut the end of a long mail
			subagent, bad := tl.p.Store.AgentOf(ctx, tl.p.Hub.Window, e.Chat, tl.p.Live.Supervisor().Conversation)
			if bad != nil {
				return "", "", fmt.Errorf("read the subagent of chat %d: %w", e.Chat, bad)
			}
			where += ". Its subagent: " + cmp.Or(subagent, "none yet")
		}
		before, bad := tl.p.Store.Newest(ctx, tl.p.Hub.Window, toldLines, store.Filter{
			Chats:  []int64{e.Chat},
			Before: e.ID,
		})
		if bad != nil {
			return "", "", fmt.Errorf("read chat %d: %w", e.Chat, bad)
		}
		if len(before) > 0 {
			known = fmt.Sprintf("\n\nBefore that in chat %d, which is what the words there are about:\n\n%s", e.Chat, chatted(before))
		}
	}
	parts, err := tl.p.Talk.Started(ctx)
	if err != nil {
		return "", "", err
	}
	if own := parts[e.ID]; len(own) > 0 {
		started := make([]string, len(own))
		for i, p := range own {
			started[i] = fmt.Sprintf("\n- part %d: task %d, %s, in %s", p.Part, p.Task.ID, p.Task.Title, p.Task.Project)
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

// Surface makes the end of a turn a question to the user when the supervisor could not be told of it. One that was
// answered in its session is dropped, or a supervisor that comes back would ask about it again.
func (tl *Telling) Surface(ctx context.Context, l *live.Look) error {
	why := tl.p.Live.Obstacle(ctx, tl.p.Live.Supervisor(), l)
	switch {
	case why == nil:
		tl.deafSince = 0
	case tl.deafSince == 0:
		tl.deafSince = tl.p.Live.Now()
	}
	// one that just started, or is between two turns, takes no mail for a moment
	deaf := why != nil && tl.p.Live.Now() > tl.deafSince+rows.StartSeconds
	for _, r := range tl.p.Board.Rows() {
		ends := store.Filter{
			Tasks:  []int64{r.ID},
			Kinds:  []string{store.KindTurn},
			States: []string{store.StateOpen, store.StateFailed},
		}
		turns, err := tl.p.Store.Newest(ctx, tl.p.Hub.Window, 1, ends)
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
			if drop, err = tl.woke(ctx, r, turn.Ended()); err != nil {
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
			err = tl.p.Store.DropTurn(ctx, r.ID)
		case shows && (deaf || failed):
			err = tl.p.Store.Surface(ctx, turn, cmp.Or(turn.Text, turnUnknown))
		}
		if err = store.IgnoreLate(err); err != nil {
			return err
		}
	}
	return nil
}

// woke tells whether the session went on by itself since that end. After a remark or a question of the supervisor, what
// it said there still waits.
func (tl *Telling) woke(ctx context.Context, r *rows.Row, ended float64) (bool, error) {
	if r.Turn.Began <= ended {
		return false, nil
	}
	t, err := tl.p.Store.Listed(ctx, tl.p.Hub.Window, r.ID)
	if err != nil {
		return false, err
	}
	remark, err := tl.p.Store.LastDelivered(ctx, t.ID, store.MailForward, store.MailProgram)
	if err != nil {
		return false, fmt.Errorf("read what task %d got: %w", t.ID, err)
	}
	asks, err := tl.p.Store.AsksDelivered(ctx, store.Address{
		Session:      t.Session,
		Pane:         t.Pane,
		Conversation: t.Conversation,
	})
	if err != nil {
		return false, fmt.Errorf("read what task %d was asked: %w", t.ID, err)
	}
	return ended >= remark && !slices.ContainsFunc(asks, func(at float64) bool { return math.Abs(r.Turn.Began-at) < rows.AskSeconds }), nil
}
