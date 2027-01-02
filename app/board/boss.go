package board

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/board/history"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

const (
	titleMax   = 200
	recentMax  = 20 // how many finished tasks, chats and lines of the talk the supervisor sees at once
	answerWith = "Answer with this command, on one line, then go on with what you were doing:"
)

// overview is what the supervisor can see at once.
type overview struct {
	Tasks    []taskSeen        `json:"tasks"`
	Finished []taskSeen        `json:"finished"`
	Sessions []sessionSeen     `json:"sessions"`
	Projects []string          `json:"projects"`
	Called   map[string]string `json:"called,omitempty"` // by folder
	Open     []textSeen        `json:"open"`
	Talk     []textSeen        `json:"talk"`
	Chats    []chatSeen        `json:"chats"`
}

type taskSeen struct {
	Task    int64   `json:"task"`
	Title   string  `json:"title"`
	Project string  `json:"project"`
	State   string  `json:"state,omitempty"`
	Line    *string `json:"line,omitempty"`
	Result  *string `json:"result,omitempty"`
}

type sessionSeen struct {
	Session   string `json:"session"`
	Name      string `json:"name"`
	About     string `json:"about"`
	Project   string `json:"project"`
	Status    string `json:"status"`
	HasTask   bool   `json:"has_task"`
	LastReply string `json:"last_reply"`
	Obstacle  string `json:"cannot_be_asked"`
}

type textSeen struct {
	Entry   int64      `json:"entry"`
	Who     string     `json:"who,omitempty"`
	Chat    *int64     `json:"chat,omitempty"`
	Text    string     `json:"text"`
	Started []partSeen `json:"started,omitempty"`
}

type partSeen struct {
	Part    int    `json:"part"`
	Task    int64  `json:"task"`
	Project string `json:"project"`
}

type chatSeen struct {
	Chat int64      `json:"chat"`
	Talk []textSeen `json:"talk"`
}

// lookAround is the tasks, the sessions, the projects, what is open, and the talk so far.
func (w *Window) lookAround(ctx context.Context, _ Call) (string, error) {
	// what an earlier command of the same turn changed has to be in it
	if err := w.refresh(ctx); err != nil {
		return "", err
	}
	res := overview{Projects: w.Sessions.Projects(w.last.Load().projects)}
	res.Called = w.called(res.Projects)
	if err := w.seeTasks(ctx, &res); err != nil {
		return "", err
	}
	if err := w.seeTalk(ctx, &res); err != nil {
		return "", err
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(res); err != nil {
		return "", fmt.Errorf("write what there is: %w", err)
	}
	return strings.TrimSpace(out.String()), nil
}

// called are the names on the page of the projects whose folder has another, each with its workspace.
func (w *Window) called(projects []string) map[string]string {
	res := map[string]string{}
	for _, project := range projects {
		if w.maker.NameOf(project) != filepath.Base(project) {
			res[project] = w.maker.PlaceOf(project)
		}
	}
	return res
}

func (w *Window) seeTasks(ctx context.Context, res *overview) error {
	tasks, filed, err := w.Store.Lists(ctx, w.id)
	if err != nil {
		return fmt.Errorf("read the tasks: %w", err)
	}
	f, err := w.flows(ctx, tasks, filed)
	if err != nil {
		return err
	}
	res.Tasks = make([]taskSeen, len(w.rows))
	for i, r := range w.rows {
		state, line := r.State, r.Line
		if r.Aside {
			state = "put aside by the user"
		}
		if given, ok := f.given[r.ID]; f.silent[r.Session] || ok && line == given {
			line = ""
		}
		res.Tasks[i] = taskSeen{Task: r.ID, Title: r.Title, Project: r.Project, State: state, Line: &line}
	}
	res.Finished = []taskSeen{}
	for _, t := range filed {
		if t.Result > 0 && t.Stage != store.StageMoved && len(res.Finished) < recentMax {
			res.Finished = append(res.Finished, taskSeen{Task: t.ID, Title: t.Title, Project: t.Project, Result: &t.Line})
		}
	}
	l, taken := w.last.Load().look, map[string]bool{}
	for _, t := range tasks {
		if _, ok := w.live.Find(t, l); ok {
			taken[t.Session] = true
		}
	}
	res.Sessions = []sessionSeen{}
	for _, listed := range l.Tree.Sessions() {
		s := l.Sessions[listed.ID]
		other, ok := w.other(s)
		if !ok {
			continue
		}
		seen := sessionSeen{Session: s.ID, Name: s.Name, About: other.Title, Project: other.Project, Status: cmp.Or(s.Status, agterm.StatusIdle),
			HasTask: taken[s.ID], LastReply: words.LastRunes(other.Reply, replyMax)}
		if named, ok := f.named[s.ID]; ok {
			seen.About = named
		}
		if f.silent[s.ID] {
			seen.About = ""
		}
		if why := w.live.Obstacle(ctx, other, l); why != nil {
			seen.Obstacle = why.Error()
		}
		res.Sessions = append(res.Sessions, seen)
	}
	return nil
}

// flows are the sessions that other programs opened, whose title-bar text can hold the words of a stranger. The
// supervisor gets the plain title of their tasks in place of it.
type flows struct {
	silent map[string]bool   // sessions of tasks that reported nothing yet, so that text is all there is of them
	named  map[string]string // the title for each session, also for one that a task had before it went on in a new one
	given  map[int64]string  // that text by task, which stands as the line of one that only made a plan
}

func (w *Window) flows(ctx context.Context, tasks, filed []store.Task) (flows, error) {
	res := flows{silent: map[string]bool{}, named: map[string]string{}, given: map[int64]string{}}
	for _, t := range tasks {
		if t.Source != "" && t.Reported == 0 {
			res.silent[t.Session] = true
		}
	}
	all := slices.DeleteFunc(slices.Concat(filed, tasks), func(t store.Task) bool {
		// one the user continued has no source any more, and its session can put the title of an item there too
		return t.Source == rows.SourceSession || t.Source == "" && t.Origin == ""
	})
	slices.SortFunc(all, func(a, b store.Task) int { return cmp.Compare(a.ID, b.ID) })
	if len(all) == 0 {
		return res, nil
	}
	lines, err := w.Store.LinesOf(ctx, w.id, store.Filter{Tasks: store.IDs(all), Authors: []string{store.AuthorServer}, Kinds: []string{store.KindText, store.KindRenewed}})
	if err != nil {
		return res, err
	}
	for _, t := range all {
		for i, e := range lines[t.ID] {
			if i == 0 && t.Archived == 0 {
				res.given[t.ID] = e.Text
			}
			if session, _ := e.Had(); session != "" {
				res.named[session] = t.Title
			}
		}
	}
	for _, t := range all {
		res.named[t.Session] = t.Title
	}
	return res, nil
}

// other is a session that is not on the page in the shape of a task, false when it has no agent on this Mac that can work on one.
func (w *Window) other(s *agterm.Session) (store.Task, bool) {
	if s == nil || s.ID == w.Hub.Session || s.RemoteHost != "" {
		return store.Task{}, false
	}
	a, conversation := w.live.Connected(s, agterm.Left)
	if conversation == "" {
		return store.Task{}, false
	}
	res := store.Task{Window: w.id, Session: s.ID, Pane: s.PaneID(agterm.Left), Conversation: conversation, Agent: a.Name(), Project: projectOf(s.Cwd), Title: s.Context}
	// a conversation that cannot be read leaves out what stands in it
	turn, err := w.live.Turn(a, conversation, res.Title == "")
	if err == nil {
		res.Reply = turn.Reply
		first, _, _ := strings.Cut(strings.TrimSpace(turn.LastTyped().Text), "\n")
		res.Title = cmp.Or(res.Title, words.CutAtSpace(first, titleMax))
	}
	res.Title = cmp.Or(res.Title, s.Name)
	return res, true
}

func (w *Window) seeTalk(ctx context.Context, res *overview) error {
	parts, err := w.parts(ctx)
	if err != nil {
		return err
	}
	chats, err := w.chats(ctx)
	if err != nil {
		return err
	}
	shown := map[int64]bool{0: true}
	res.Chats = []chatSeen{}
	for i, c := range chats {
		shown[c.ID] = true
		if i < recentMax {
			res.Chats = append(res.Chats, chatSeen{Chat: c.ID, Talk: talkSeen(c.lines[max(0, len(c.lines)-toldLines):])})
		}
	}
	open, err := w.Store.Entries(ctx, w.id, store.Filter{States: []string{store.StateOpen}, Authors: []string{store.AuthorUser}, NoTask: true})
	if err != nil {
		return fmt.Errorf("read what is open: %w", err)
	}
	res.Open = []textSeen{}
	for _, e := range open {
		if !shown[e.Chat] {
			continue
		}
		seen := textSeen{Entry: e.ID, Chat: &e.Chat, Text: e.Text}
		for _, p := range parts[e.ID] {
			seen.Started = append(seen.Started, partSeen{Part: p.part, Task: p.task.ID, Project: p.task.Project})
		}
		res.Open = append(res.Open, seen)
	}
	talk, err := w.Store.Newest(ctx, w.id, recentMax, store.Filter{Views: []string{store.ViewTasks}, NoTask: true, Kinds: []string{store.KindText}})
	if err != nil {
		return fmt.Errorf("read the talk: %w", err)
	}
	res.Talk = talkSeen(talk)
	return nil
}

func talkSeen(lines []store.Entry) []textSeen {
	res := make([]textSeen, len(lines))
	for i, e := range lines {
		res[i] = textSeen{Entry: e.ID, Who: e.Author, Text: e.Text}
	}
	return res
}

// chat is all that was said in one chat, or only what came after one entry.
func (w *Window) chat(ctx context.Context, c Call) (string, error) {
	n, err := numbersOf(append(slices.Clone(c.Args), "0")[:2]...)
	if err != nil {
		return "", err
	}
	there, err := w.Store.Newest(ctx, w.id, 1, store.Filter{Chats: []int64{n[0]}})
	if err != nil {
		return "", fmt.Errorf("read chat %d: %w", n[0], err)
	}
	if n[0] == 0 || len(there) == 0 {
		return "", store.Refuse("There is no chat %d", n[0])
	}
	lines, err := w.Store.Entries(ctx, w.id, store.Filter{Chats: []int64{n[0]}, After: n[1]})
	if err != nil {
		return "", fmt.Errorf("read chat %d: %w", n[0], err)
	}
	lines = slices.DeleteFunc(lines, func(e store.Entry) bool { return e.State == store.StateFailed })
	if len(lines) == 0 {
		return fmt.Sprintf("Nothing new after entry %d", n[1]), nil
	}
	who, said := speakers(lines), make([]string, len(lines))
	for i, e := range lines {
		said[i] = fmt.Sprintf("entry %d, %s, %s:\n%s", e.ID, history.Stamp(e.Created, w.Now().Location()), who[i], words.Quoted(e.Text))
	}
	return w.wholly(strings.Join(said, "\n\n")), nil
}

var agentID = regexp.MustCompile(`^[\w-]+$`)

func (w *Window) keepAgent(ctx context.Context, c Call) (string, error) {
	n, err := numberOf(c.Args[0])
	if err != nil {
		return "", err
	}
	if !agentID.MatchString(c.Args[1]) {
		return "", store.Refuse("The id is the agentId that the start of the subagent gave")
	}
	return "", w.Store.KeepAgent(ctx, store.ChatAgent{Window: w.id, Chat: n, Conversation: c.Caller.Conversation, ID: c.Args[1]}, w.Settings().ChatAgents) //nolint:wrapcheck // Command says it
}

// typedHere is a text the user typed to the supervisor.
func (w *Window) typedHere(ctx context.Context, value string) (store.Entry, error) {
	id, err := numberOf(value)
	if err != nil {
		return store.Entry{}, err
	}
	e, err := w.Store.Entry(ctx, w.id, id)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return store.Entry{}, fmt.Errorf("read entry %d: %w", id, err)
	}
	if err != nil || e.Author != store.AuthorUser || e.Task != 0 || !slices.Contains([]string{store.ViewTasks, store.ViewChat, store.ViewAsked}, e.View) {
		return store.Entry{}, store.Refuse("%d is not an entry the user typed to you", id)
	}
	return e, nil
}

func (w *Window) answer(ctx context.Context, c Call) (string, error) {
	e, err := w.typedHere(ctx, c.Args[0])
	if err != nil {
		return "", err
	}
	text, err := prose(c.Args[1], sayMax)
	if err != nil {
		return "", err
	}
	return "", w.Store.AnswerQuestion(ctx, w.id, e.ID, text) //nolint:wrapcheck // Command says it
}

func (w *Window) say(ctx context.Context, c Call) (string, error) {
	return "", w.tellUser(ctx, c, store.KindOpen)
}

func (w *Window) note(ctx context.Context, c Call) (string, error) {
	return "", w.tellUser(ctx, c, store.KindNote)
}

func (w *Window) tellUser(ctx context.Context, c Call, kind string) error {
	e, err := w.typedHere(ctx, c.Args[0])
	if err != nil {
		return err
	}
	text, err := prose(c.Args[1], sayMax)
	if err != nil {
		return err
	}
	_, err = w.Store.Add(ctx, store.Entry{Window: w.id, View: e.View, Author: store.AuthorSupervisor, Kind: store.KindText, Text: text, ReplyTo: e.ID,
		Context: kind, Chat: e.Chat}, nil)
	return err //nolint:wrapcheck // Command says it
}

func (w *Window) done(ctx context.Context, c Call) (string, error) {
	n, err := numberOf(c.Args[0])
	if err != nil {
		return "", err
	}
	return "", w.Store.FinishEntry(ctx, w.id, n) //nolint:wrapcheck // Command says it
}

func (w *Window) offer(ctx context.Context, c Call) (string, error) {
	n, err := numbersOf(c.Args...)
	if err != nil {
		return "", err
	}
	return "", w.Store.Offer(ctx, w.id, n[0], n[1]) //nolint:wrapcheck // Command says it
}

// forward hands a text to the task it is about. A session that only cannot take it now gets it later, or the user sees
// why it did not.
func (w *Window) forward(ctx context.Context, c Call) (string, error) {
	args, brief, err := briefIn(c.Args)
	if err != nil {
		return "", err
	}
	if len(args) < 2 || len(args) > 3 {
		return "", errUsage
	}
	e, err := w.typedHere(ctx, args[0])
	if err != nil {
		return "", err
	}
	id, err := numberOf(args[1])
	if err != nil {
		return "", err
	}
	t, err := w.Store.Listed(ctx, w.id, id)
	if err != nil {
		return "", err
	}
	// said first: a text that went before must not be started as new work
	if e.State != store.StateOpen {
		return "", store.Refuse("Entry %d is not open", e.ID)
	}
	if err = w.Store.CanForward(ctx, w.id, e.ID, t.ID); err != nil {
		return "", err //nolint:wrapcheck // Command says it
	}
	f := store.Forwarding{Window: w.id, Entry: e.ID, Task: t.ID, About: brief}
	if len(args) > 2 {
		if f.Words, err = w.share(e, args[2]); err != nil {
			return "", err
		}
	}
	if t.Stage != store.StagePaused {
		if f.Brief, err = w.takes(ctx, t); err != nil {
			return "", err
		}
	}
	return "", w.Store.Forward(ctx, f) //nolint:wrapcheck // Command says it
}

// takes tells whether a task can get a text at all, with the instructions for a new session when it needs one.
func (w *Window) takes(ctx context.Context, t store.Task) (brief string, err error) {
	l, err := w.live.Read(ctx)
	if err != nil {
		return "", err
	}
	_, there := w.live.Find(t, l)
	closed := w.live.Closed(t, l)
	gone := t.Stage == store.StageStopped || t.Moved() || t.Conversation != "" && !there && t.Result == 0
	if t.Result > 0 && there && !gone {
		if gone, err = w.wentOn(t); err != nil {
			return "", err
		}
	}
	switch {
	case t.Result == 0 && w.live.Unheard(t, l):
		return "", live.ErrUnheard
	case gone:
		return "", errGone
	case closed:
		return w.wordsFor(t.Agent).PassedOn(), nil
	case t.Result > 0 && !there:
		return "", live.ErrUnreadable
	}
	return "", w.keepWords(ctx, t, l)
}

// asked is the session a command names, when it can take a question or work now.
func (w *Window) asked(ctx context.Context, id string) (store.Task, error) {
	l, err := w.live.Read(ctx)
	if err != nil {
		return store.Task{}, err
	}
	res, ok := w.other(l.Sessions[id])
	if !ok {
		return store.Task{}, store.Refuse("SESSION is the id of one of the sessions `look` lists")
	}
	return res, w.live.Obstacle(ctx, res, l)
}

func (w *Window) ask(ctx context.Context, c Call) (string, error) {
	entry, err := numberOf(c.Args[0])
	if err != nil {
		return "", err
	}
	to, err := w.asked(ctx, c.Args[1])
	if err != nil {
		return "", err
	}
	text, err := textOf(c.Args[2], sayMax)
	if err != nil {
		return "", err
	}
	id, err := w.Store.Ask(ctx, store.Question{Entry: entry, Text: text,
		To: store.Caller{Window: w.id, Session: to.Session, Pane: to.Pane, Conversation: to.Conversation},
		Mail: func(ask int64) string {
			return fmt.Sprintf("\n%s\n\n%s\n%s reply %d 'the answer'", words.Quoted(text), answerWith, w.wordsFor(to.Agent).Program(), ask)
		}})
	if err != nil {
		return "", err //nolint:wrapcheck // Command says it
	}
	return fmt.Sprintf("asked, its answer comes to you as mail about ask %d. Do not ask it again meanwhile. "+
		"Deal with everything else you were told of and can do now, then end your turn", id), nil
}

func (w *Window) start(ctx context.Context, c Call) (string, error) {
	project, err := w.startsIn(c.Args[2])
	if err != nil {
		return "", err
	}
	return w.assign(ctx, c, store.Task{Window: w.id, Project: project, Agent: w.Settings().WorkerAgent})
}

func (w *Window) use(ctx context.Context, c Call) (string, error) {
	to, err := w.asked(ctx, c.Args[2])
	if err != nil {
		return "", err
	}
	to.Reply = ""
	return w.assign(ctx, c, to)
}

// assign makes a part of a text of the user a task: ENTRY PART WHERE 'TITLE' 'BRIEF' ['WORDS'].
func (w *Window) assign(ctx context.Context, c Call, t store.Task) (string, error) {
	n, err := numbersOf(c.Args[0], c.Args[1])
	if err != nil {
		return "", err
	}
	if err = checkTitle(c.Args[3]); err != nil {
		return "", err
	}
	t.Title = c.Args[3]
	e, err := w.Store.Entry(ctx, w.id, n[0])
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
	if part, err = w.share(e, part); err != nil {
		return "", err
	}
	made, isNew, err := w.Store.Assign(ctx, store.Assignment{Entry: e.ID, Part: int(n[1]), Task: t, Words: part,
		Brief: strings.TrimSpace(strings.TrimSpace(c.Args[4]) + "\n\n" + w.wordsFor(t.Agent).Report())})
	if err != nil {
		return "", err //nolint:wrapcheck // Command says it
	}
	if !isNew {
		return fmt.Sprintf("task %d, started before", made.ID), nil
	}
	return fmt.Sprintf("task %d", made.ID), nil
}

// share is a text of the user, or the part of it that is one task's, copied exactly, with its pictures.
func (w *Window) share(e store.Entry, part string) (string, error) {
	typed, names := w.Images.Split(e.Text)
	// a session copies the paths of the pictures along
	part, copied := w.Images.Split(part)
	if slices.ContainsFunc(copied, func(name string) bool { return !slices.Contains(names, name) }) {
		return "", store.Refuse("A picture in WORDS is not one of that text")
	}
	if part != "" {
		// an apostrophe of the user cannot stand in the quotes of a command, so either form finds the text
		plain := func(s string) string { return strings.ReplaceAll(s, "’", "'") }
		at := strings.Index(plain(typed), plain(part))
		if at < 0 {
			return "", store.Refuse("WORDS is copied from what the user typed exactly")
		}
		from := len([]rune(plain(typed)[:at]))
		typed = string([]rune(typed)[from : from+len([]rune(part))])
	}
	var res []string
	if typed != "" {
		res = append(res, typed)
	}
	for _, name := range names {
		res = append(res, w.Images.Dir()+"/"+name)
	}
	return strings.Join(res, "\n"), nil
}

func (w *Window) settle(ctx context.Context, c Call) (string, error) {
	turn, err := numberOf(c.Args[0])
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
		if r.Context, err = likely(choices); err != nil {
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
	if r.Text, err = prose(c.Args[2], sayMax); err != nil {
		return "", err
	}
	return "", w.Store.SettleTurn(ctx, w.id, turn, r) //nolint:wrapcheck // Command says it
}
