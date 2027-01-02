package supervisor

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/umputun/agterm-hub/app/board/history"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/mail"
	"github.com/umputun/agterm-hub/app/board/tasks"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

const (
	errGone    = store.RefusedError("Its session is gone or on other work")
	answerWith = "Answer with this command, on one line, then go on with what you were doing:"
)

// Commands does what the supervisor runs.
type Commands struct {
	p     Params
	scene *scene
}

type commandsStore interface {
	KeepAgent(ctx context.Context, a store.ChatAgent, most int) error
	AnswerQuestion(ctx context.Context, window string, entry int64, text string) error
	Entry(ctx context.Context, window string, id int64) (store.Entry, error)
	Add(ctx context.Context, e store.Entry, from *store.Box) (int64, error)
	FinishEntry(ctx context.Context, window string, entry int64) error
	Ask(ctx context.Context, q store.Question) (int64, error)
	SettleTurn(ctx context.Context, window string, turn int64, r store.Report) error
	Assign(ctx context.Context, a store.Assignment) (task store.Task, isNew bool, err error)
	Offer(ctx context.Context, window string, entry, task int64) error
	Forward(ctx context.Context, f store.Forwarding) error
	CanForward(ctx context.Context, window string, entry, task int64) error
}

// Verb is the command of a name, false for one the supervisor does not have.
func (cs *Commands) Verb(name string) (v tasks.Verb, ok bool) {
	v, ok = map[string]tasks.Verb{
		"look":    {Usage: "", Low: 0, High: 0, Run: cs.scene.lookAround},
		"chat":    {Usage: "CHAT [AFTER]", Low: 1, High: 2, Run: cs.chat},
		"agent":   {Usage: "CHAT ID", Low: 2, High: 2, Run: cs.keepAgent},
		"say":     {Usage: "ENTRY 'TEXT'", Low: 2, High: 2, Run: cs.say},
		"note":    {Usage: "ENTRY 'TEXT'", Low: 2, High: 2, Run: cs.note},
		"answer":  {Usage: "ENTRY 'TEXT'", Low: 2, High: 2, Run: cs.answer},
		"done":    {Usage: "ENTRY", Low: 1, High: 1, Run: cs.done},
		"forward": {Usage: "ENTRY TASK ['WORDS'] [--brief 'BRIEF']", Low: 2, High: 5, Run: cs.forward},
		"offer":   {Usage: "ENTRY TASK", Low: 2, High: 2, Run: cs.offer},
		"ask":     {Usage: "ENTRY SESSION 'QUESTION'", Low: 3, High: 3, Run: cs.ask},
		"start":   {Usage: "ENTRY PART PROJECT 'TITLE' 'BRIEF' ['WORDS']", Low: 5, High: 6, Run: cs.start},
		"use":     {Usage: "ENTRY PART SESSION 'TITLE' 'BRIEF' ['WORDS']", Low: 5, High: 6, Run: cs.use},
		"settle":  {Usage: "TURN stage|finalizing|waiting|need|finish|answer|moved 'TEXT' ['LIKELY ANSWER' ...]", Low: 3, High: 7, Run: cs.settle},
	}[name]
	return v, ok
}

// chat is all that was said in one chat, or only what came after one entry.
func (cs *Commands) chat(ctx context.Context, c tasks.Call) (string, error) {
	n, err := tasks.Numbers(append(slices.Clone(c.Args), "0")[:2]...)
	if err != nil {
		return "", err
	}
	there, err := cs.p.Store.Newest(ctx, cs.p.Hub.Window, 1, store.Filter{Chats: []int64{n[0]}})
	if err != nil {
		return "", fmt.Errorf("read chat %d: %w", n[0], err)
	}
	if n[0] == 0 || len(there) == 0 {
		return "", store.Refuse("There is no chat %d", n[0])
	}
	lines, err := cs.p.Store.Entries(ctx, cs.p.Hub.Window, store.Filter{Chats: []int64{n[0]}, After: n[1]})
	if err != nil {
		return "", fmt.Errorf("read chat %d: %w", n[0], err)
	}
	lines = slices.DeleteFunc(lines, func(e store.Entry) bool { return e.State == store.StateFailed })
	if len(lines) == 0 {
		return fmt.Sprintf("Nothing new after entry %d", n[1]), nil
	}
	who, said := speakers(lines), make([]string, len(lines))
	for i, e := range lines {
		said[i] = fmt.Sprintf("entry %d, %s, %s:\n%s", e.ID, history.Stamp(e.Created, cs.p.Now().Location()), who[i], words.Quoted(e.Text))
	}
	return history.Whole(strings.Join(said, "\n\n"), cs.p.Words.ReadAll()), nil
}

// agentID is an id of a subagent as Claude Code gives it: letters, digits, _ and -.
var agentID = regexp.MustCompile(`^[\w-]+$`)

func (cs *Commands) keepAgent(ctx context.Context, c tasks.Call) (string, error) {
	n, err := tasks.Number(c.Args[0])
	if err != nil {
		return "", err
	}
	if !agentID.MatchString(c.Args[1]) {
		return "", store.Refuse("The id is the agentId that the start of the subagent gave")
	}
	agent := store.ChatAgent{
		Window:       cs.p.Hub.Window,
		Chat:         n,
		Conversation: c.Caller.Conversation,
		ID:           c.Args[1],
	}
	return "", cs.p.Store.KeepAgent(ctx, agent, cs.p.Settings().ChatAgents)
}

// typedHere is a text the user typed to the supervisor.
func (cs *Commands) typedHere(ctx context.Context, value string) (store.Entry, error) {
	id, err := tasks.Number(value)
	if err != nil {
		return store.Entry{}, err
	}
	e, err := cs.p.Store.Entry(ctx, cs.p.Hub.Window, id)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return store.Entry{}, fmt.Errorf("read entry %d: %w", id, err)
	}
	views := []string{store.ViewTasks, store.ViewChat, store.ViewAsked}
	if err != nil || e.Author != store.AuthorUser || e.Task != 0 || !slices.Contains(views, e.View) {
		return store.Entry{}, store.Refuse("%d is not an entry the user typed to you", id)
	}
	return e, nil
}

func (cs *Commands) answer(ctx context.Context, c tasks.Call) (string, error) {
	e, err := cs.typedHere(ctx, c.Args[0])
	if err != nil {
		return "", err
	}
	text, err := tasks.Prose(c.Args[1], tasks.SayMax)
	if err != nil {
		return "", err
	}
	return "", cs.p.Store.AnswerQuestion(ctx, cs.p.Hub.Window, e.ID, text)
}

func (cs *Commands) say(ctx context.Context, c tasks.Call) (string, error) {
	return "", cs.tellUser(ctx, c, store.KindOpen)
}

func (cs *Commands) note(ctx context.Context, c tasks.Call) (string, error) {
	return "", cs.tellUser(ctx, c, store.KindNote)
}

func (cs *Commands) tellUser(ctx context.Context, c tasks.Call, kind string) error {
	e, err := cs.typedHere(ctx, c.Args[0])
	if err != nil {
		return err
	}
	text, err := tasks.Prose(c.Args[1], tasks.SayMax)
	if err != nil {
		return err
	}
	line := store.Entry{
		Window:  cs.p.Hub.Window,
		View:    e.View,
		Author:  store.AuthorSupervisor,
		Kind:    store.KindText,
		Text:    text,
		ReplyTo: e.ID,
		Context: kind,
		Chat:    e.Chat,
	}
	_, err = cs.p.Store.Add(ctx, line, nil)
	return err
}

func (cs *Commands) done(ctx context.Context, c tasks.Call) (string, error) {
	n, err := tasks.Number(c.Args[0])
	if err != nil {
		return "", err
	}
	return "", cs.p.Store.FinishEntry(ctx, cs.p.Hub.Window, n)
}

func (cs *Commands) offer(ctx context.Context, c tasks.Call) (string, error) {
	n, err := tasks.Numbers(c.Args...)
	if err != nil {
		return "", err
	}
	return "", cs.p.Store.Offer(ctx, cs.p.Hub.Window, n[0], n[1])
}

// forward hands a text to the task it is about. A session that only cannot take it now gets it later, or the user sees
// why it did not.
func (cs *Commands) forward(ctx context.Context, c tasks.Call) (string, error) {
	args, brief, err := briefIn(c.Args)
	if err != nil {
		return "", err
	}
	if len(args) < 2 || len(args) > 3 {
		return "", tasks.ErrUsage
	}
	e, err := cs.typedHere(ctx, args[0])
	if err != nil {
		return "", err
	}
	id, err := tasks.Number(args[1])
	if err != nil {
		return "", err
	}
	t, err := cs.p.Store.Listed(ctx, cs.p.Hub.Window, id)
	if err != nil {
		return "", err
	}
	// said first: a text that went before must not be started as new work
	if e.State != store.StateOpen {
		return "", store.Refuse("Entry %d is not open", e.ID)
	}
	if err = cs.p.Store.CanForward(ctx, cs.p.Hub.Window, e.ID, t.ID); err != nil {
		return "", err
	}
	f := store.Forwarding{Window: cs.p.Hub.Window, Entry: e.ID, Task: t.ID, About: brief}
	if len(args) > 2 {
		if f.Words, err = mail.Part(cs.p.Images, e, args[2]); err != nil {
			return "", err
		}
	}
	if t.Stage != store.StagePaused {
		if f.Brief, err = cs.takes(ctx, t); err != nil {
			return "", err
		}
	}
	return "", cs.p.Store.Forward(ctx, f)
}

// takes tells whether a task can get a text at all, with the instructions for a new session when it needs one.
func (cs *Commands) takes(ctx context.Context, t store.Task) (brief string, err error) {
	l, err := cs.p.Live.Read(ctx)
	if err != nil {
		return "", err
	}
	_, there := cs.p.Live.Find(t, l)
	closed := cs.p.Live.Closed(t, l)
	gone := t.Stage == store.StageStopped || t.Moved() || t.Conversation != "" && !there && t.Result == 0
	if t.Result > 0 && there && !gone {
		if gone, err = cs.p.Live.WentOn(t); err != nil {
			return "", err
		}
	}
	switch {
	case t.Result == 0 && cs.p.Live.Unheard(t, l):
		return "", live.ErrUnheard
	case gone:
		return "", errGone
	case closed:
		return cs.p.wordsFor(t.Agent).PassedOn(), nil
	case t.Result > 0 && !there:
		return "", live.ErrUnreadable
	}
	return "", cs.p.Delivery.KeepWords(ctx, t, l)
}

// asked is the session a command names, when it can take a question or work now.
func (cs *Commands) asked(ctx context.Context, id string) (store.Task, error) {
	l, err := cs.p.Live.Read(ctx)
	if err != nil {
		return store.Task{}, err
	}
	res, ok := cs.scene.other(l.Sessions[id])
	if !ok {
		return store.Task{}, store.Refuse("SESSION is the id of one of the sessions `look` lists")
	}
	return res, cs.p.Live.Obstacle(ctx, res, l)
}

func (cs *Commands) ask(ctx context.Context, c tasks.Call) (string, error) {
	entry, err := tasks.Number(c.Args[0])
	if err != nil {
		return "", err
	}
	to, err := cs.asked(ctx, c.Args[1])
	if err != nil {
		return "", err
	}
	text, err := tasks.Text(c.Args[2], tasks.SayMax)
	if err != nil {
		return "", err
	}
	question := store.Question{
		Entry: entry,
		Text:  text,
		To:    store.Caller{Window: cs.p.Hub.Window, Session: to.Session, Pane: to.Pane, Conversation: to.Conversation},
		Mail: func(ask int64) string {
			return fmt.Sprintf("\n%s\n\n%s\n%s reply %d 'the answer'", words.Quoted(text), answerWith, cs.p.wordsFor(to.Agent).Program(), ask)
		},
	}
	id, err := cs.p.Store.Ask(ctx, question)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("asked, its answer comes to you as mail about ask %d. Do not ask it again meanwhile. "+
		"Deal with everything else you were told of and can do now, then end your turn", id), nil
}

func (cs *Commands) start(ctx context.Context, c tasks.Call) (string, error) {
	project, err := cs.p.Starts.In(c.Args[2])
	if err != nil {
		return "", err
	}
	return cs.assign(ctx, c, store.Task{Window: cs.p.Hub.Window, Project: project, Agent: cs.p.Settings().WorkerAgent})
}

func (cs *Commands) use(ctx context.Context, c tasks.Call) (string, error) {
	to, err := cs.asked(ctx, c.Args[2])
	if err != nil {
		return "", err
	}
	to.Reply = ""
	return cs.assign(ctx, c, to)
}

// assign makes a part of a text of the user a task: ENTRY PART WHERE 'TITLE' 'BRIEF' ['WORDS'].
func (cs *Commands) assign(ctx context.Context, c tasks.Call, t store.Task) (string, error) {
	n, err := tasks.Numbers(c.Args[0], c.Args[1])
	if err != nil {
		return "", err
	}
	if err = tasks.CheckTitle(c.Args[3]); err != nil {
		return "", err
	}
	t.Title = c.Args[3]
	e, err := cs.p.Store.Entry(ctx, cs.p.Hub.Window, n[0])
	if errors.Is(err, store.ErrNotFound) {
		return "", store.Refuse("There is no entry %d", n[0])
	}
	if err != nil {
		return "", fmt.Errorf("read entry %d: %w", n[0], err)
	}
	part := ""
	if len(c.Args) > 5 {
		part = c.Args[5]
	}
	if part, err = mail.Part(cs.p.Images, e, part); err != nil {
		return "", err
	}
	assignment := store.Assignment{
		Entry: e.ID,
		Part:  int(n[1]),
		Task:  t,
		Words: part,
		Brief: strings.TrimSpace(strings.TrimSpace(c.Args[4]) + "\n\n" + cs.p.wordsFor(t.Agent).Report()),
	}
	made, isNew, err := cs.p.Store.Assign(ctx, assignment)
	if err != nil {
		return "", err
	}
	if !isNew {
		return fmt.Sprintf("task %d, started before", made.ID), nil
	}
	return fmt.Sprintf("task %d", made.ID), nil
}

func (cs *Commands) settle(ctx context.Context, c tasks.Call) (string, error) {
	turn, err := tasks.Number(c.Args[0])
	if err != nil {
		return "", err
	}
	r, choices := store.Report{Kind: store.KindStage}, c.Args[3:]
	switch kind := c.Args[1]; kind {
	case "stage":
	case store.StageFinalizing, store.StageWaiting:
		r.Context = kind
	case "need":
		r.Kind = store.KindNeed
		if r.Context, err = tasks.Likely(choices); err != nil {
			return "", err
		}
		choices = nil
	case "finish":
		r.Kind = store.KindResult
	case store.KindAnswer, store.StageMoved:
		r.Kind, r.Context = store.KindResult, kind
	default:
		return "", store.Refuse("KIND is stage, finalizing, waiting, need, finish, answer or moved")
	}
	if len(choices) > 0 {
		return "", store.Refuse("Likely answers go only with need")
	}
	if r.Text, err = tasks.Prose(c.Args[2], tasks.SayMax); err != nil {
		return "", err
	}
	return "", cs.p.Store.SettleTurn(ctx, cs.p.Hub.Window, turn, r)
}

// briefIn takes --brief with its text out of the arguments. An empty one is none.
func briefIn(args []string) (rest []string, brief string, err error) {
	isFlag := func(arg string) bool { return arg == "--brief" || strings.HasPrefix(arg, "--brief=") }
	rest = slices.Clone(args)
	if at := slices.Index(rest, "--brief"); at >= 0 && at+1 < len(rest) && !isFlag(rest[at+1]) {
		brief = strings.TrimSpace(rest[at+1])
		rest = slices.Delete(rest, at, at+2)
	}
	// a second one, or --brief=x, would else be taken for the words of the user
	if slices.ContainsFunc(rest, isFlag) {
		return nil, "", store.Refuse("--brief is what their words are about, given once as --brief 'text'")
	}
	return rest, brief, nil
}
