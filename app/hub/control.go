package hub

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	log "github.com/go-pkgz/lgr"
	"github.com/jessevdk/go-flags"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/board"
	"github.com/umputun/agterm-hub/app/ctl"
	"github.com/umputun/agterm-hub/app/store"
)

// Control is the command that programs control the hub with.
const Control = "ctl"

// the commands of ctl beside those that control tasks
const (
	ctlTasks    = "tasks"
	ctlTask     = "task"
	ctlProjects = "projects"
	ctlNew      = "new"
	ctlSend     = "send"
	ctlAnswer   = "answer"
)

// aText stands for the text of a program while go-flags reads the line.
const aText = "TEXT"

var errNoWindow = store.RefusedError("The agterm window that takes that folder is closed, or has no agterm-hub")

const errAway = store.RefusedError("agterm does not answer agterm-hub right now, so this is not recorded. Run it again in a minute")

// Controlling is the command line of ctl.
type Controlling struct {
	Name  string
	Tasks []int64
	For   string
	Front bool
	New   board.NewTask // its text is that of send and answer too

	Question int64
}

// From is the command line with the folder of a new task in full, as it is from this one.
func (c Controlling) From(folder string, args []string) []string {
	if c.Name != ctlNew {
		return args
	}
	// an unset variable of a script must not become this folder
	if c.New.Project != "" && !filepath.IsAbs(c.New.Project) {
		c.New.Project = filepath.Join(folder, c.New.Project)
	}
	return []string{ctlNew, "--project=" + filepath.Clean(c.New.Project), "--title=" + c.New.Title, c.New.Text}
}

// outcome is how a command went for one task.
type outcome struct {
	Task  int64  `json:"task"`
	Error string `json:"error,omitempty"`
}

// outcomes is what a command prints that did something to tasks.
type outcomes struct {
	Tasks []outcome `json:"tasks"`
}

// ParseControl reads the command line of ctl. A call for help is a flags.Error with the usage in it. The last argument of
// a command that takes a text is that text, whatever it looks like, unless nothing else was given.
func ParseControl(args []string) (Controlling, error) {
	text := ""
	if len(args) > 2 && slices.Contains([]string{ctlNew, ctlSend, ctlAnswer}, args[0]) {
		// as a flag it would be lost, and the caller would believe that it was sent
		text, args = args[len(args)-1], append(slices.Clone(args[:len(args)-1]), aText)
	}
	var one struct {
		Args struct {
			Task int64 `positional-arg-name:"TASK" base:"10" description:"the number the page shows beside the title"`
		} `positional-args:"yes" required:"yes"`
	}
	type tasks struct {
		Tasks []int64 `positional-arg-name:"TASK" base:"10" required:"1" description:"the numbers the page shows beside the titles"`
	}
	var many struct {
		Args tasks `positional-args:"yes"`
	}
	var snooze struct {
		For  string `long:"for" value-name:"TIME" required:"yes" choice:"1h" choice:"4h" choice:"8h" choice:"1d" choice:"2d" choice:"1w" description:"how long"`
		Args tasks  `positional-args:"yes"`
	}
	var show struct {
		NoFront bool `long:"no-front" description:"select nothing in agterm. It is refused unless the page is in front already"`
		Args    struct {
			Task int64 `positional-arg-name:"TASK" base:"10" description:"the number the page shows beside the title"`
		} `positional-args:"yes" required:"yes"`
	}
	var begin struct {
		Project string `long:"project" value-name:"DIR" required:"yes" description:"the folder to start in, one of those that projects lists"`
		Title   string `long:"title" required:"yes" description:"up to 80 plain characters, with no words of strangers"`
		Args    struct {
			Text string `positional-arg-name:"TEXT" description:"what its session is to do, always the last argument"`
		} `positional-args:"yes" required:"yes"`
	}
	var send struct {
		Args struct {
			Task int64  `positional-arg-name:"TASK" base:"10" description:"the number the page shows beside the title"`
			Text string `positional-arg-name:"TEXT" description:"up to 8000 characters, always the last argument"`
		} `positional-args:"yes" required:"yes"`
	}
	var answer struct {
		Question int64 `long:"question" base:"10" value-name:"ID" required:"yes" description:"the id of the question, as the command task prints it"`
		Args     struct {
			Task int64  `positional-arg-name:"TASK" base:"10" description:"the number the page shows beside the title"`
			Text string `positional-arg-name:"TEXT" description:"up to 8000 characters, always the last argument"`
		} `positional-args:"yes" required:"yes"`
	}
	parser := flags.NewNamedParser("agterm-hub "+Control, flags.HelpFlag|flags.PassDoubleDash)
	for _, c := range []struct {
		name, about string
		line        any
	}{
		{ctlTasks, "the tasks the page lists, of all windows", &struct{}{}},
		{ctlTask, "one task with its question, its plan and its result", &one},
		{ctlProjects, "the folders a task can start in", &struct{}{}},
		{ctlNew, "open a task with a session of its own", &begin},
		{ctlSend, "send a text to a task at work", &send},
		{ctlAnswer, "answer the question a task waits with", &answer},
		{board.CtlSnooze, "hide tasks at work for some time", &snooze},
		{board.CtlUnsnooze, "bring snoozed tasks back", &many},
		{board.CtlPause, "close the sessions of tasks at work, to go on later", &many},
		{board.CtlContinue, "have paused tasks go on, and start those again whose session is gone", &many},
		{board.CtlStop, "end tasks at work and close their sessions", &many},
		{board.CtlRemove, "take tasks off the list that are not at work", &many},
		{board.CtlFlag, "mark tasks in agterm", &many},
		{board.CtlUnflag, "take the mark off", &many},
		{board.CtlShow, "bring a task to the front", &show},
	} {
		if _, err := parser.AddCommand(c.name, c.about, "", c.line); err != nil {
			return Controlling{}, err //nolint:wrapcheck // the tags are fixed
		}
	}
	rest, err := parser.ParseArgs(args)
	if err != nil && strings.Contains(err.Error(), strconv.Quote(aText)) {
		// a number was taken for the text, and aText for the number
		return Controlling{}, errors.New("the text is missing, which is always the last argument")
	}
	if bad, ok := errors.AsType[*strconv.NumError](err); ok {
		return Controlling{}, fmt.Errorf("%s is no number of a task", bad.Num)
	}
	if err != nil {
		return Controlling{}, err //nolint:wrapcheck // for the caller
	}
	res := Controlling{Name: parser.Active.Name, Tasks: many.Args.Tasks, For: snooze.For, Front: !show.NoFront}
	if len(rest) > 0 {
		return res, fmt.Errorf("%s does not take %s", res.Name, rest[0])
	}
	switch res.Name {
	case ctlTask:
		res.Tasks = []int64{one.Args.Task}
	case ctlNew:
		res.New = board.NewTask{Project: begin.Project, Title: begin.Title, Text: text}
	case ctlSend:
		res.Tasks, res.New.Text = []int64{send.Args.Task}, text
	case ctlAnswer:
		res.Tasks, res.New.Text, res.Question = []int64{answer.Args.Task}, text, answer.Question
	case board.CtlSnooze:
		res.Tasks = snooze.Args.Tasks
	case board.CtlShow:
		res.Tasks = []int64{show.Args.Task}
	}
	return res, nil
}

// Refusals are the reasons in what a command of ctl printed, each with its task.
func Refusals(said string) []string {
	var all outcomes
	if json.Unmarshal([]byte(said), &all) != nil {
		return nil
	}
	var res []string
	for _, o := range all.Tasks {
		if o.Error != "" {
			res = append(res, fmt.Sprintf("task %d: %s", o.Task, o.Error))
		}
	}
	return res
}

// control runs a command of a program and gives the JSON it prints.
func (s *Server) control(ctx context.Context, r ctl.Request) (string, error) {
	c, err := ParseControl(r.Args)
	if err != nil {
		return "", store.RefusedError(err.Error())
	}
	var res any
	switch c.Name {
	case ctlTasks:
		res, err = s.taskInfos()
	case ctlTask:
		res, err = s.taskDetails(ctx, c.Tasks[0])
	case ctlProjects:
		res, err = s.projectInfos()
	case ctlNew:
		res, err = s.openTask(ctx, c.New)
	case ctlSend, ctlAnswer:
		res, err = s.sendText(ctx, c)
	default:
		res, err = s.act(ctx, c)
	}
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(res)
	if err != nil {
		return "", fmt.Errorf("encode the answer: %w", err)
	}
	return string(data), nil
}

// readable are the windows that run, by name, and the ids of those whose agterm does not answer. It is ErrStarting while a
// list of their tasks would leave some out that are there in a moment.
func (s *Server) readable() (running []*window, missing []string, err error) {
	// under one lock, or a window that goes from one to the other would be in neither
	s.mu.RLock()
	running, missing = make([]*window, 0, len(s.windows)), make([]string, 0, len(s.waiting))
	for _, w := range s.windows {
		running = append(running, w)
	}
	for id := range s.waiting {
		missing = append(missing, id)
	}
	s.mu.RUnlock()
	if len(running) == 0 && len(missing) > 0 || slices.ContainsFunc(running, func(w *window) bool { return !w.Ready() }) {
		return nil, nil, ctl.ErrStarting
	}
	slices.SortFunc(running, func(a, b *window) int {
		return cmp.Or(cmp.Compare(a.Name(), b.Name()), cmp.Compare(a.hub.Window, b.hub.Window))
	})
	slices.Sort(missing)
	return running, missing, nil
}

func (s *Server) taskInfos() (any, error) {
	running, missing, err := s.readable()
	if err != nil {
		return nil, err
	}
	res := struct {
		Tasks   []board.TaskInfo `json:"tasks"`
		Missing []string         `json:"missing"`
	}{Tasks: []board.TaskInfo{}, Missing: missing}
	for _, w := range running {
		res.Tasks = append(res.Tasks, w.TaskInfos()...)
	}
	return res, nil
}

func (s *Server) projectInfos() (any, error) {
	running, missing, err := s.readable()
	if err != nil {
		return nil, err
	}
	res := struct {
		Projects []board.ProjectInfo `json:"projects"`
		Missing  []string            `json:"missing"`
	}{Projects: []board.ProjectInfo{}, Missing: missing}
	for _, w := range running {
		for _, p := range w.Startable() {
			if !slices.ContainsFunc(res.Projects, func(o board.ProjectInfo) bool { return o.Folder == p.Folder }) {
				res.Projects = append(res.Projects, p)
			}
		}
	}
	return res, nil
}

func (s *Server) taskDetails(ctx context.Context, task int64) (any, error) {
	w, err := s.holding(ctx, task)
	if err != nil {
		return nil, err
	}
	return w.TaskDetails(ctx, task) //nolint:wrapcheck // it says what it did
}

// holding is the window of a task, whatever window the command was run in.
func (s *Server) holding(ctx context.Context, task int64) (*window, error) {
	id, err := s.store.WindowOf(ctx, task)
	if errors.Is(err, store.ErrNotFound) {
		return nil, store.RefusedError(fmt.Sprintf("There is no task %d", task))
	}
	if err != nil {
		return nil, err //nolint:wrapcheck // the record says what it did
	}
	w := s.at(id)
	switch {
	case w == nil && s.serves(id):
		return nil, errAway
	case w == nil:
		return nil, store.RefusedError("The agterm window of this task is closed, or has no agterm-hub")
	case !w.Ready():
		return nil, ctl.ErrStarting
	}
	return w, nil
}

// act does something to tasks of any windows. While one of these windows starts nothing is done at all, so that the
// command can be run again as it is.
func (s *Server) act(ctx context.Context, c Controlling) (any, error) {
	why, order, of := map[int64]string{}, []*window{}, map[*window][]int64{}
	var tasks []int64
	for _, id := range c.Tasks {
		if slices.Contains(tasks, id) {
			continue
		}
		tasks = append(tasks, id)
		w, err := s.holding(ctx, id)
		if errors.Is(err, ctl.ErrStarting) {
			return nil, err
		}
		if err != nil {
			why[id] = err.Error()
			continue
		}
		if of[w] == nil {
			order = append(order, w)
		}
		of[w] = append(of[w], id)
	}
	for _, w := range order {
		for _, r := range w.Control(ctx, board.Control{Name: c.Name, Tasks: of[w], For: c.For, Front: c.Front}) {
			why[r.Task] = r.Error
		}
	}
	res := outcomes{Tasks: make([]outcome, len(tasks))}
	for i, id := range tasks {
		res.Tasks[i] = outcome{Task: id, Error: why[id]}
	}
	return res, nil
}

// openTask puts a new task into the window that has its project open, else into the front one of agterm, else into the
// first by name. Each window knows other folders, so one that does not take this folder is passed over. While one of them
// starts there is no choice yet: it can be the one that has the project open.
func (s *Server) openTask(ctx context.Context, n board.NewTask) (any, error) {
	running, _, err := s.readable()
	if err != nil {
		return nil, err
	}
	taking := slices.DeleteFunc(running, func(w *window) bool { return !w.Starts(n.Project) })
	if len(taking) == 0 {
		return nil, board.ErrNoProject
	}
	boards := make([]*board.Window, len(taking))
	for i, w := range taking {
		boards[i] = w.Window
	}
	to := board.PickWindow(ctx, n.Project, boards)
	if to == nil {
		// a window goes on for minutes after it was closed, and a task in it would not start
		taking = slices.DeleteFunc(taking, func(w *window) bool { return !w.IsThere(ctx) })
		if len(taking) == 0 {
			return nil, errNoWindow
		}
		to = s.front(ctx, taking).Window
	}
	task, err := to.OpenTask(ctx, n)
	if err != nil {
		return nil, err //nolint:wrapcheck // it says what it did
	}
	return outcomes{Tasks: []outcome{{Task: task}}}, nil
}

// front is the one of these windows that is in front in its agterm, else the first.
func (s *Server) front(ctx context.Context, of []*window) *window {
	asked := map[string]bool{}
	for _, w := range of {
		if asked[w.hub.Socket] {
			continue
		}
		asked[w.hub.Socket] = true
		all, err := s.agterms.at(w.hub.Socket).Windows(ctx)
		if err != nil {
			log.Printf("[WARN] find the front window for a new task: %v", err)
			continue
		}
		at := slices.IndexFunc(of, func(o *window) bool {
			return o.hub.Socket == w.hub.Socket && slices.ContainsFunc(all, func(a agterm.Window) bool { return a.ID == o.hub.Window && a.Active })
		})
		if at >= 0 {
			return of[at]
		}
	}
	return of[0]
}

// sendText sends a text to a task, which with a question is the answer to that.
func (s *Server) sendText(ctx context.Context, c Controlling) (any, error) {
	task := c.Tasks[0]
	w, err := s.holding(ctx, task)
	switch {
	case err != nil:
	case c.Name == ctlAnswer:
		err = w.AnswerNeed(ctx, board.ProgramAnswer{Task: task, Question: c.Question, Text: c.New.Text})
	default:
		err = w.SendText(ctx, task, c.New.Text)
	}
	if errors.Is(err, ctl.ErrStarting) {
		return nil, err //nolint:wrapcheck // for the client
	}
	res := outcome{Task: task}
	if err != nil {
		res.Error = err.Error()
		if _, ok := errors.AsType[store.RefusedError](err); !ok {
			log.Printf("[WARN] ctl %s of task %d failed: %v", c.Name, task, err)
		}
	}
	return outcomes{Tasks: []outcome{res}}, nil
}
