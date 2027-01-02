package supervisor

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/board/tasks"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

const (
	titleMax  = 200
	recentMax = 20 // how many finished tasks, chats and lines of the talk the supervisor sees at once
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

// scene is what there is: the tasks, the sessions, the projects and the talk.
type scene struct{ p Params }

type sceneStore interface {
	LinesOf(ctx context.Context, window string, f store.Filter) (map[int64][]store.Entry, error)
	Lists(ctx context.Context, window string) (current, filed []store.Task, err error)
}

// lookAround is the tasks, the sessions, the projects, what is open, and the talk so far.
func (sc *scene) lookAround(ctx context.Context, _ tasks.Call) (string, error) {
	// what an earlier command of the same turn changed has to be in it
	if err := sc.p.Board.Refresh(ctx); err != nil {
		return "", err
	}
	res := overview{Projects: sc.p.Sessions.Projects(sc.p.Board.Projects())}
	res.Called = sc.p.Rows.Called(res.Projects)
	if err := sc.seeTasks(ctx, &res); err != nil {
		return "", err
	}
	if err := sc.seeTalk(ctx, &res); err != nil {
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

func (sc *scene) seeTasks(ctx context.Context, res *overview) error {
	current, filed, err := sc.p.Store.Lists(ctx, sc.p.Hub.Window)
	if err != nil {
		return fmt.Errorf("read the tasks: %w", err)
	}
	f, err := sc.flows(ctx, current, filed)
	if err != nil {
		return err
	}
	res.Tasks = make([]taskSeen, len(sc.p.Board.Rows()))
	for i, r := range sc.p.Board.Rows() {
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
			res.Finished = append(res.Finished, taskSeen{
				Task:    t.ID,
				Title:   t.Title,
				Project: t.Project,
				Result:  &t.Line,
			})
		}
	}
	l, taken := sc.p.Board.Look(), map[string]bool{}
	for _, t := range current {
		if _, ok := sc.p.Live.Find(t, l); ok {
			taken[t.Session] = true
		}
	}
	res.Sessions = []sessionSeen{}
	for _, listed := range l.Tree.Sessions() {
		s := l.Sessions[listed.ID]
		other, ok := sc.other(s)
		if !ok {
			continue
		}
		seen := sessionSeen{
			Session:   s.ID,
			Name:      s.Name,
			About:     other.Title,
			Project:   other.Project,
			Status:    cmp.Or(s.Status, agterm.StatusIdle),
			HasTask:   taken[s.ID],
			LastReply: words.LastRunes(other.Reply, tasks.ReplyMax),
		}
		if named, ok := f.named[s.ID]; ok {
			seen.About = named
		}
		if f.silent[s.ID] {
			seen.About = ""
		}
		if why := sc.p.Live.Obstacle(ctx, other, l); why != nil {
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

func (sc *scene) flows(ctx context.Context, current, filed []store.Task) (flows, error) {
	res := flows{silent: map[string]bool{}, named: map[string]string{}, given: map[int64]string{}}
	for _, t := range current {
		if t.Source != "" && t.Reported == 0 {
			res.silent[t.Session] = true
		}
	}
	all := slices.DeleteFunc(slices.Concat(filed, current), func(t store.Task) bool {
		// one the user continued has no source any more, and its session can put the title of an item there too
		return t.Source == rows.SourceSession || t.Source == "" && t.Origin == ""
	})
	slices.SortFunc(all, func(a, b store.Task) int { return cmp.Compare(a.ID, b.ID) })
	if len(all) == 0 {
		return res, nil
	}
	first := store.Filter{
		Tasks:   store.IDs(all),
		Authors: []string{store.AuthorServer},
		Kinds:   []string{store.KindText, store.KindRenewed},
	}
	lines, err := sc.p.Store.LinesOf(ctx, sc.p.Hub.Window, first)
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
func (sc *scene) other(s *agterm.Session) (store.Task, bool) {
	if s == nil || s.ID == sc.p.Hub.Session || s.RemoteHost != "" {
		return store.Task{}, false
	}
	a, conversation := sc.p.Live.Connected(s, agterm.Left)
	if conversation == "" {
		return store.Task{}, false
	}
	res := store.Task{
		Window:       sc.p.Hub.Window,
		Session:      s.ID,
		Pane:         s.PaneID(agterm.Left),
		Conversation: conversation,
		Agent:        a.Name(),
		Project:      sc.p.Rows.ProjectOf(s.Cwd),
		Title:        s.Context,
	}
	// a conversation that cannot be read leaves out what stands in it
	turn, err := sc.p.Live.Turn(a, conversation, res.Title == "")
	if err == nil {
		res.Reply = turn.Reply
		first, _, _ := strings.Cut(strings.TrimSpace(turn.LastTyped().Text), "\n")
		res.Title = cmp.Or(res.Title, words.CutAtSpace(first, titleMax))
	}
	res.Title = cmp.Or(res.Title, s.Name)
	return res, true
}

func (sc *scene) seeTalk(ctx context.Context, res *overview) error {
	parts, err := sc.p.Talk.Started(ctx)
	if err != nil {
		return err
	}
	chats, err := sc.p.Talk.Chats(ctx)
	if err != nil {
		return err
	}
	shown := map[int64]bool{0: true}
	res.Chats = []chatSeen{}
	for i, c := range chats {
		shown[c.ID] = true
		if i < recentMax {
			res.Chats = append(res.Chats, chatSeen{
				Chat: c.ID,
				Talk: talkSeen(c.Lines[max(0, len(c.Lines)-toldLines):]),
			})
		}
	}
	waits := store.Filter{
		States:  []string{store.StateOpen},
		Authors: []string{store.AuthorUser},
		NoTask:  true,
	}
	open, err := sc.p.Store.Entries(ctx, sc.p.Hub.Window, waits)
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
			seen.Started = append(seen.Started, partSeen{Part: p.Part, Task: p.Task.ID, Project: p.Task.Project})
		}
		res.Open = append(res.Open, seen)
	}
	last := store.Filter{
		Views:  []string{store.ViewTasks},
		NoTask: true,
		Kinds:  []string{store.KindText},
	}
	talk, err := sc.p.Store.Newest(ctx, sc.p.Hub.Window, recentMax, last)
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
