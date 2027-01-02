package board

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/board/history"
	"github.com/umputun/agterm-hub/app/board/mail"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/inbox"
	"github.com/umputun/agterm-hub/app/store"
)

// chatLines is how many lines of the open chat the page gets at first.
const chatLines = 80

// state is all the page shows but the details of the open task. The page draws anew when anything in it differs, so no
// list may change its order and no value may depend on when it was asked for.
type state struct {
	Tasks     []*rows.Row            `json:"tasks"`
	Events    []history.Event        `json:"events"`
	Day       *history.Day           `json:"day"`
	Light     string                 `json:"light"`
	Window    string                 `json:"window"`
	Images    string                 `json:"images"`
	Ready     bool                   `json:"ready"`
	OldRules  string                 `json:"old_rules"`
	Wish      *wished                `json:"wish"`
	Style     Style                  `json:"style"`
	Projects  []string               `json:"projects"`
	Repos     []string               `json:"repos"`   // of the user, as host/owner/repo
	Folders   []string               `json:"folders"` // those work can start in, the open projects first
	Autopilot bool                   `json:"autopilot"`
	Known     bool                   `json:"autopilot_known"` // the user confirmed what it does
	Completed []*rows.Row            `json:"completed"`
	Forges    []forgeList            `json:"forges"`
	Older     int                    `json:"older"`
	Chats     []chatRow              `json:"chats"`
	Talk      talkOf                 `json:"talk"`
	Given     []givenText            `json:"given"`
	Said      []saidText             `json:"said"`
	Drafts    map[string]store.Draft `json:"drafts"`
}

type wished struct {
	ID   int64 `json:"id"`
	Task int64 `json:"task"`
}

// forgeList is the list of a forge with the rows of the tasks in it that the page does not get otherwise.
type forgeList struct {
	inbox.List
	Quiet []*rows.Row `json:"quiet"`
}

type chatRow struct {
	ID      int64       `json:"id"`
	Title   string      `json:"title"`
	Last    string      `json:"last"`
	Unsent  string      `json:"unsent"`
	At      float64     `json:"at"`
	Looking bool        `json:"looking"`
	Asked   []string    `json:"asked"`
	New     int64       `json:"new"`
	Answer  *chatAnswer `json:"answer"`
	Found   *foundLine  `json:"found"`
}

type chatAnswer struct {
	ID       int64    `json:"id"`
	Text     string   `json:"text"`
	Pictures []string `json:"pictures"`
	At       float64  `json:"at"`
	Asked    int64    `json:"asked"`
	Question string   `json:"question"`
	Earlier  bool     `json:"earlier"`
}

type foundLine struct {
	ID   int64  `json:"id"`
	Text string `json:"text"`
}

type talkOf struct {
	Chat  int64       `json:"chat"`
	Older []*rows.Row `json:"older"`
	Lines []talkLine  `json:"lines"`
}

type talkLine struct {
	ID       int64       `json:"id"`
	Who      string      `json:"who"`
	Text     string      `json:"text"`
	Pictures []string    `json:"pictures"`
	State    string      `json:"state"`
	Reason   string      `json:"reason"`
	At       float64     `json:"at"`
	Tasks    []startedBy `json:"tasks"`
}

type startedBy struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	Off   bool   `json:"off"`
}

type givenText struct {
	ID     int64   `json:"id"`
	Text   string  `json:"text"`
	State  string  `json:"state"`
	Reason string  `json:"reason"`
	At     float64 `json:"at"`
}

type saidText struct {
	ID       int64    `json:"id"`
	Text     string   `json:"text"`
	Pictures []string `json:"pictures"`
	Chat     int64    `json:"chat"`
	Stays    bool     `json:"stays"`
}

// State is what the page shows. It waits for no round and no request.
func (w *Window) State(ctx context.Context, q StateQuery) (any, error) {
	// before the lists: true with lists read earlier would call the empty ones of a start complete
	last, asked := w.last.Load(), w.wish.Load()
	if asked != nil {
		// the user can have gone to another session since the request came
		if front, err := w.inFront(ctx); err != nil || !front {
			asked = nil
		}
	}
	chats, err := w.talks.Chats(ctx)
	if err != nil {
		return nil, err
	}
	given, said, err := w.talks.Said(ctx, chats)
	if err != nil {
		return nil, err
	}
	// after the lines are read, or the pictures of a new one would come in under it a moment later
	if err = w.KeepPictures(ctx); err != nil {
		return nil, err
	}
	on, err := w.Store.Autopilot(ctx, w.id)
	if err != nil {
		return nil, fmt.Errorf("read the switch of autopilot: %w", err)
	}
	known, err := w.Store.Marked(ctx, store.MarkAutopilot)
	if err != nil {
		return nil, fmt.Errorf("read whether autopilot was confirmed: %w", err)
	}
	res := &state{
		Tasks:     []*rows.Row{},
		Events:    append([]history.Event{}, last.events...),
		Day:       last.day,
		Light:     last.light,
		Window:    last.name,
		Images:    w.Images.Dir(),
		Ready:     last.ready,
		OldRules:  last.oldRules,
		Style:     last.style,
		Projects:  append([]string{}, last.projects...),
		Repos:     append([]string{}, last.repos...),
		Folders:   append([]string{}, last.folders...),
		Autopilot: on,
		Known:     known,
		Given:     []givenText{},
		Said:      []saidText{},
		Drafts:    map[string]store.Draft{},
	}
	kept := map[int64]bool{q.Task: true}
	if asked != nil {
		res.Wish = &wished{ID: asked.id, Task: asked.task}
		kept[asked.task] = true
	}
	drafted, err := w.boxes(ctx, res, kept)
	if err != nil {
		return nil, err
	}
	shown := make([]*rows.Row, len(last.rows))
	for i, r := range last.rows {
		// what the user chose since the round shows at once
		if shown[i], err = w.FreshRow(ctx, r); err != nil {
			return nil, err
		}
		if !r.Quiet {
			res.Tasks = append(res.Tasks, shown[i])
		}
	}
	if err = w.completed(ctx, res, last, q.Every, kept); err != nil {
		return nil, err
	}
	res.Forges = w.forges(ctx, last, shown, drafted)
	if err = w.chatRows(ctx, res, last, chats, q.Find); err != nil {
		return nil, err
	}
	if res.Talk, err = w.talkOf(ctx, last, chats, q); err != nil {
		return nil, err
	}
	w.spoken(res, given, said)
	return res, nil
}

// spoken puts into the state what the user gave to the supervisor and is not settled, and what that said last.
func (w *Window) spoken(res *state, given, said []store.Entry) {
	for _, e := range given {
		if e.State != store.StateSettled && e.View == store.ViewTasks {
			res.Given = append(res.Given, givenText{
				ID:     e.ID,
				Text:   e.Text,
				State:  e.State,
				Reason: e.Reason,
				At:     e.Created,
			})
		}
	}
	for _, e := range said {
		text := saidText{
			ID:       e.ID,
			Text:     e.Text,
			Pictures: w.Images.Copies(e.ID),
			Chat:     e.Chat,
			Stays:    e.Context == store.StateOpen,
		}
		res.Said = append(res.Said, text)
	}
}

// forges are the lists of what needs the user elsewhere.
func (w *Window) forges(ctx context.Context, last *snapshot, shown []*rows.Row, drafted map[string][]int64) []forgeList {
	lists := make([]inbox.List, 0, 2)
	for _, one := range w.Lists {
		lists = append(lists, one.State(ctx, w.id, drafted[one.Name()], last.worksOn)...)
	}
	res := make([]forgeList, 0, len(lists))
	for _, list := range lists {
		quiet := slices.DeleteFunc(slices.Clone(shown), func(r *rows.Row) bool {
			return !r.Quiet || !slices.ContainsFunc(list.Rows, func(item inbox.Item) bool { return item.Task == r.ID })
		})
		res = append(res, forgeList{List: list, Quiet: append([]*rows.Row{}, quiet...)})
	}
	return res
}

// boxes puts the unsent texts into the state, adds the tasks they belong to, and gives the items that have one, by the name
// of their lists.
func (w *Window) boxes(ctx context.Context, res *state, kept map[int64]bool) (map[string][]int64, error) {
	drafts, err := w.Store.Drafts(ctx, w.id)
	if err != nil {
		return nil, fmt.Errorf("read the unsent texts: %w", err)
	}
	drafted := map[string][]int64{}
	for _, d := range drafts {
		box := d.View
		switch {
		case d.View == store.ViewChat:
			box = strconv.FormatInt(d.Chat, 10)
		case d.Item != "":
			box = "item:" + d.Item
			if list, number := inbox.ID(d.Item).Split(); strings.TrimSpace(d.Text) != "" {
				drafted[list] = append(drafted[list], number)
			}
		case d.View == store.ViewTasks && d.Task != 0:
			box = fmt.Sprintf("task:%d", d.Task)
		case d.View != store.ViewTasks && d.View != store.ViewAttention:
			continue
		}
		res.Drafts[box] = d
		if d.Text != "" {
			kept[d.Task] = true
		}
	}
	for _, numbers := range drafted {
		slices.Sort(numbers)
	}
	return drafted, nil
}

// completed puts the filed tasks into the state. Of the older ones it takes those that are kept for the page, which would
// lose the text in their box, else all of them.
func (w *Window) completed(ctx context.Context, res *state, last *snapshot, every bool, kept map[int64]bool) error {
	shown := last.older
	res.Older = len(last.older)
	if !every {
		shown = slices.DeleteFunc(slices.Clone(last.older), func(t store.Task) bool { return !kept[t.ID] })
		res.Older -= len(shown)
	}
	older, err := w.olderRows(ctx, last, shown)
	if err != nil {
		return err
	}
	res.Completed = append(append([]*rows.Row{}, last.done...), older...)
	return nil
}

func (w *Window) olderRows(ctx context.Context, last *snapshot, tasks []store.Task) ([]*rows.Row, error) {
	if len(tasks) == 0 {
		return []*rows.Row{}, nil
	}
	lines, err := w.Store.LinesOf(ctx, w.id, store.Filter{Tasks: store.IDs(tasks)})
	if err != nil {
		return nil, err
	}
	return w.maker.FiledRows(ctx, tasks, lines, last.look, true), nil
}

// chatRows puts the list of chats into the state, with the newest line of each that has the words to find.
func (w *Window) chatRows(ctx context.Context, res *state, last *snapshot, chats []mail.Chat, find string) error {
	asks, err := w.Store.Entries(ctx, w.id, store.Filter{
		Kinds:  []string{store.KindAsk},
		States: []string{store.StateOpen},
	})
	if err != nil {
		return fmt.Errorf("read the open questions: %w", err)
	}
	words := strings.Fields(strings.ToLower(find))
	res.Chats = make([]chatRow, len(chats))
	for i, c := range chats {
		newest := c.Lines[len(c.Lines)-1]
		row := chatRow{
			ID:     c.ID,
			Title:  c.Lines[0].Text,
			Last:   newest.Text,
			At:     newest.Created,
			Asked:  []string{},
			Answer: w.answerIn(c),
			Found:  w.found(c.Lines, words),
		}
		if first := slices.IndexFunc(c.Lines, func(e store.Entry) bool { return e.Author == store.AuthorUser }); first >= 0 {
			row.Title = c.Lines[first].Text
		}
		open := map[int64]bool{}
		for _, e := range c.Lines {
			switch {
			case e.State == store.StateOpen:
				row.Looking, open[e.ID] = true, true
			case e.State == store.StateFailed && row.Unsent == "":
				row.Unsent = e.Reason
			}
			if e.Author == store.AuthorSupervisor && e.ID > c.Seen {
				row.New = e.ID
			}
		}
		for _, ask := range asks {
			if open[ask.ReplyTo] {
				row.Asked = append(row.Asked, w.askedOf(last, ask))
			}
		}
		res.Chats[i] = row
	}
	return nil
}

// found is the newest line of a chat with every one of the words, nil for none.
func (w *Window) found(lines []store.Entry, words []string) *foundLine {
	if len(words) == 0 {
		return nil
	}
	for _, e := range slices.Backward(lines) {
		text, _ := w.Images.Split(e.Text)
		text = strings.ToLower(text)
		if !slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(text, word) }) {
			return &foundLine{ID: e.ID, Text: e.Text}
		}
	}
	return nil
}

// answerIn is the newest answer with all that was said to the same question, nil while there is none.
func (w *Window) answerIn(c mail.Chat) *chatAnswer {
	var told []store.Entry
	for _, e := range c.Lines {
		if e.Author == store.AuthorSupervisor {
			told = append(told, e)
		}
	}
	if len(told) == 0 {
		return nil
	}
	asked := told[len(told)-1].ReplyTo
	res := &chatAnswer{Asked: asked, Pictures: []string{}}
	var texts []string
	for _, e := range told {
		if e.ReplyTo != asked {
			res.Earlier = res.Earlier || e.ID > c.Seen
			continue
		}
		res.ID, res.At = e.ID, e.Created
		texts = append(texts, e.Text)
		res.Pictures = append(res.Pictures, w.Images.Copies(e.ID)...)
	}
	res.Text = strings.Join(texts, "\n\n")
	// the user can have taken the question back
	if at := slices.IndexFunc(c.Lines, func(e store.Entry) bool { return e.ID == asked }); at >= 0 {
		res.Question = c.Lines[at].Text
	}
	return res
}

// askedOf names the project of the session a question of the supervisor went to.
func (w *Window) askedOf(last *snapshot, ask store.Entry) string {
	s := last.look.Sessions[ask.Asked().Session]
	switch {
	case s == nil:
		return "a session"
	case s.Cwd == "":
		return cmp.Or(s.Name, "a session")
	}
	return w.maker.PlaceOf(w.maker.ProjectOf(s.Cwd))
}

// talkOf is the last lines of the open chat, or all of them, and the tasks they started.
func (w *Window) talkOf(ctx context.Context, last *snapshot, chats []mail.Chat, q StateQuery) (talkOf, error) {
	res := talkOf{Chat: q.Chat, Older: []*rows.Row{}, Lines: []talkLine{}}
	at := slices.IndexFunc(chats, func(c mail.Chat) bool { return c.ID == q.Chat })
	if at < 0 {
		return res, nil
	}
	lines, begin := chats[at].Lines, 0
	if q.Whole != q.Chat {
		begin = max(0, len(lines)-chatLines)
	}
	parts, err := w.talks.Started(ctx)
	if err != nil {
		return res, err
	}
	named := map[int64]bool{}
	for i, e := range lines {
		// an old text that was not sent keeps its chat from being cleared, so it is never left out
		if i < begin && e.State != store.StateFailed {
			continue
		}
		line := talkLine{
			ID:       e.ID,
			Who:      e.Author,
			Text:     e.Text,
			Pictures: w.Images.Copies(e.ID),
			State:    e.State,
			Reason:   e.Reason,
			At:       e.Created,
			Tasks:    []startedBy{},
		}
		for _, p := range parts[e.ID] {
			line.Tasks = append(line.Tasks, startedBy{ID: p.Task.ID, Title: p.Task.Title, Off: p.Task.Archived > 0})
			named[p.Task.ID] = true
		}
		res.Lines = append(res.Lines, line)
	}
	// apart from the completed, whose list would show them for as long as this chat is open
	filed := slices.DeleteFunc(slices.Clone(last.older), func(t store.Task) bool { return !named[t.ID] })
	res.Older, err = w.olderRows(ctx, last, filed)
	return res, err
}

// details is everything said and reported about one task.
type details struct {
	ID     int64           `json:"id"`
	Steps  json.RawMessage `json:"steps"`
	Seen   int64           `json:"seen"`
	Result int64           `json:"result"`
	Prompt screen.Prompt   `json:"prompt"`
	Lines  []line          `json:"lines"`
}

// line is one entry of a task's conversation.
type line struct {
	ID       int64                      `json:"id"`
	Who      string                     `json:"who"`
	Kind     string                     `json:"kind"`
	Stage    string                     `json:"stage"`
	Step     string                     `json:"step"`
	Went     string                     `json:"went"`
	Answers  bool                       `json:"answers"` // a stage that answers a text of the user
	Took     *float64                   `json:"took"`
	Choices  []string                   `json:"choices"`
	About    string                     `json:"about"`
	Text     string                     `json:"text"`
	Pictures []string                   `json:"pictures"`
	At       float64                    `json:"at"`
	State    string                     `json:"state"`
	Facts    map[string]json.RawMessage `json:"facts"`
}

// Details is what the page shows of the open task, oldest first.
func (w *Window) Details(ctx context.Context, task int64) (any, error) {
	t, err := w.Store.Listed(ctx, w.id, task)
	if err != nil {
		return nil, err
	}
	lines, err := w.Store.Lines(ctx, w.id, t.ID)
	if err != nil {
		return nil, fmt.Errorf("read the lines of task %d: %w", t.ID, err)
	}
	lines = slices.DeleteFunc(lines, func(e store.Entry) bool {
		return e.Kind == store.KindTurn || e.Kind == store.KindRenewed || e.Kind == store.KindLooked || e.Kind == store.KindPilot && e.State != store.StateSettled
	})
	// before the first look at a new line, or its pictures would come in under it a moment later
	if err = w.KeepPictures(ctx); err != nil {
		return nil, err
	}
	told, err := w.factsOf(ctx, t, lines)
	if err != nil {
		return nil, err
	}
	res := details{
		ID:     t.ID,
		Steps:  store.Object(t.Steps),
		Seen:   t.Seen,
		Result: t.Result,
		Lines:  make([]line, len(lines)),
	}
	for i, e := range lines {
		res.Lines[i] = w.lineOf(e)
		res.Lines[i].Facts = told[e.ID]
	}
	slot := ""
	for _, r := range w.last.Load().rows {
		if r.ID == t.ID && r.Prompt != "" {
			slot = r.Dialog
		}
	}
	if slot == "" {
		return res, nil
	}
	l, err := w.live.Read(ctx)
	if err != nil {
		return nil, err
	}
	if res.Prompt, _, err = w.PromptOf(ctx, t, l, slot); err != nil {
		return nil, err
	}
	if k := res.Prompt.Keys; k != nil && k.LongCommand != nil && k.Does == nil {
		k.Does = w.Summaries.Command(k.Whole, k.Folder)
	}
	return res, nil
}

func (w *Window) lineOf(e store.Entry) line {
	res := line{
		ID:       e.ID,
		Who:      e.Author,
		Kind:     e.Kind,
		Choices:  append([]string{}, e.Choices()...),
		Text:     e.Text,
		Pictures: w.Images.Copies(e.ID),
		At:       e.Created,
		State:    e.State,
	}
	if e.ReplyTo == 0 {
		res.About = e.About().Asked
	}
	switch e.Kind {
	case store.KindStage:
		res.Stage, res.Answers = e.Context, e.Reason == store.ReasonAnswer
	case store.KindResult:
		res.Stage = e.Context
		if e.Reason == store.ReasonGood || e.Reason == store.ReasonBad {
			res.Went = e.Reason
		}
	case store.KindStep:
		res.Step = e.Context
	case store.KindDone:
		res.Step = e.Context
		if took, err := strconv.ParseFloat(e.Reason, 64); err == nil {
			res.Took = &took
		}
	case store.KindPaused:
		res.Step = e.Reason
	}
	return res
}

// factsOf is how the work of each result went, by the line it stands under: its Done, or the result itself in a task from
// before that line was written.
func (w *Window) factsOf(ctx context.Context, t store.Task, lines []store.Entry) (map[int64]map[string]json.RawMessage, error) {
	facts, err := w.Store.Facts(ctx, t.ID)
	if err != nil {
		return nil, fmt.Errorf("read the facts of task %d: %w", t.ID, err)
	}
	res := map[int64]map[string]json.RawMessage{}
	if len(facts) == 0 {
		return res, nil
	}
	under, result := map[int64]int64{}, int64(0)
	for _, e := range lines {
		if e.Kind == store.KindResult {
			result = e.ID
		}
		if e.ID == result || e.Kind == store.KindDone {
			under[result] = e.ID
		}
	}
	// the log can note a PR that a session makes, but not one it only reviews or merges
	own := w.mergesOf(ctx, t, store.Typed(lines))
	hosts := w.maker.Hosts()
	for result, data := range facts {
		at, ok := under[result]
		if !ok {
			continue
		}
		told := map[string]json.RawMessage{}
		if err = json.Unmarshal([]byte(data), &told); err != nil {
			return nil, fmt.Errorf("read the facts of task %d: %w", t.ID, err)
		}
		var prs []string
		if err = json.Unmarshal(told["prs"], &prs); err != nil && len(told["prs"]) > 0 {
			return nil, fmt.Errorf("read the PRs of task %d: %w", t.ID, err)
		}
		there, all := hosts.Refs(strings.Join(prs, " ")), []string{}
		for _, link := range own {
			if slices.ContainsFunc(hosts.Refs(link), func(ref string) bool { return !slices.Contains(there, ref) }) {
				all = append(all, link)
			}
		}
		if told["prs"], err = json.Marshal(append(all, prs...)); err != nil {
			return nil, fmt.Errorf("write the PRs of task %d: %w", t.ID, err)
		}
		res[at] = told
	}
	return res, nil
}

// mergesOf are the links of the pull and merge requests a task is named by.
func (w *Window) mergesOf(ctx context.Context, t store.Task, typed string) []string {
	hosts, res := w.maker.Hosts(), []string{}
	for _, item := range w.maker.Named(t, typed, true) {
		if !item.Merges() {
			continue
		}
		if link := hosts.Link(w.maker.AddressOf(ctx, item), item.Kind, item.Number); link != "" && !slices.Contains(res, link) {
			res = append(res, link)
		}
	}
	return res
}

// Skills is what the box offers after a /: the skills of the task's agent, those of the supervisor with no task or, when
// both are the same agent, with no list there. A supervisor has no list before its first turn, and until then that of the
// newest one before it counts.
func (w *Window) Skills(ctx context.Context, task int64) ([]Skill, error) {
	boss := w.live.Boss()
	own := boss.Conversation(w.Hub.Pane)
	var t store.Task
	if task != 0 {
		var err error
		if t, err = w.Store.Task(ctx, w.id, task); err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("read task %d: %w", task, err)
		}
	}
	if t.Pane == "" {
		found, err := boss.Skills(own)
		return skillsOf(found), err
	}
	a := w.live.Worker(t)
	of := []string{a.Conversation(t.Pane)}
	if a.Name() == boss.Name() {
		// another agent has other skills, or calls them in another way
		of = append(of, own)
	}
	found, err := a.Skills(of...)
	return skillsOf(found), err
}

func skillsOf(found []agents.Skill) []Skill {
	res := make([]Skill, len(found))
	for i, s := range found {
		res[i] = Skill(s)
	}
	return res
}

// Limits is how much of its week each account has used.
func (w *Window) Limits(ctx context.Context) (any, error) {
	res, err := w.Sessions.Limits(ctx)
	if err != nil {
		return nil, store.RefusedError("The limits cannot be read: " + err.Error())
	}
	return res, nil
}

// Style is how agterm shows each status, by the user's settings there.
type Style struct {
	Active    Look `json:"active"`
	Blocked   Look `json:"blocked"`
	Completed Look `json:"completed"`
}

// Look is the color and the shape of one status.
type Look struct {
	Color string `json:"color"`
	Shape string `json:"shape"`
}

var (
	// hexColor is a color as #1a2b3c.
	hexColor = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
	shapes   = []string{"circle", "square", "triangle", "triangle-down", "play", "diamond", "capsule", "seal", "star", "bolt", "bell", "checkmark"}
)

// styleIn reads agterm's settings. The page puts the values into its styles, so only what is a color or a shape passes.
func styleIn(file string) Style {
	set := map[string]any{}
	if data, err := os.ReadFile(file); err == nil { //nolint:gosec // agterm's settings
		// one that is no object leaves the defaults
		_ = json.Unmarshal(data, &set)
	}
	of := func(status, color string) Look {
		res := Look{Color: color, Shape: shapes[0]}
		if own, _ := set[status+"StatusColorHex"].(string); hexColor.MatchString(own) {
			res.Color = own
		}
		if own, _ := set[status+"StatusShape"].(string); slices.Contains(shapes, own) {
			res.Shape = own
		}
		return res
	}
	return Style{
		Active:    of(agterm.StatusActive, "#DBD9E6"),
		Blocked:   of(agterm.StatusBlocked, "#FF9F0A"),
		Completed: of(agterm.StatusCompleted, "#32D74B"),
	}
}

// worksOn is the task that works on an item, 0 for none. checked is when its list was read last.
func (s *snapshot) worksOn(ref string, checked float64) int64 {
	if h, ok := s.working[ref]; ok && h.Until > checked {
		return h.Task
	}
	return 0
}
