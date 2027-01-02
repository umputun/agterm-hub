package hub

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/jessevdk/go-flags"

	"github.com/umputun/agterm-hub/app/board"
	"github.com/umputun/agterm-hub/app/ctl"
	"github.com/umputun/agterm-hub/app/store"
)

// Control is the command that programs control the hub with.
const Control = "ctl"

// the commands of ctl that only read
const (
	ctlTasks    = "tasks"
	ctlTask     = "task"
	ctlProjects = "projects"
)

const errAway = store.RefusedError("agterm does not answer agterm-hub right now, so this is not recorded. Run it again in a minute")

// Controlling is the command line of ctl.
type Controlling struct {
	Name  string
	Tasks []int64
	For   string
	Front bool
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

// ParseControl reads the command line of ctl. A call for help is a flags.Error with the usage in it.
func ParseControl(args []string) (Controlling, error) {
	var one struct {
		Args struct {
			Task int64 `positional-arg-name:"TASK" description:"the number the page shows beside the title"`
		} `positional-args:"yes" required:"yes"`
	}
	type tasks struct {
		Tasks []int64 `positional-arg-name:"TASK" required:"1" description:"the numbers the page shows beside the titles"`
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
			Task int64 `positional-arg-name:"TASK" description:"the number the page shows beside the title"`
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
