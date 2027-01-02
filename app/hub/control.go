package hub

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/board"
	"github.com/umputun/agterm-hub/app/ctl"
	"github.com/umputun/agterm-hub/app/store"
)

var errNoWindow = store.RefusedError("The agterm window that takes that folder is closed, or has no agterm-hub")

const errAway = store.RefusedError("agterm does not answer agterm-hub right now, so this is not recorded. Run it again in a minute")

// control runs a command of a program and gives the JSON it prints.
func (s *Server) control(ctx context.Context, r ctl.Request) (string, error) {
	c, err := ctl.ParseControl(r.Args)
	if err != nil {
		return "", store.RefusedError(err.Error())
	}
	var res any
	switch c.Name {
	case ctl.ListTasks:
		res, err = s.taskInfos()
	case ctl.OneTask:
		res, err = s.taskDetails(ctx, c.Tasks[0])
	case ctl.ListProjects:
		res, err = s.projectInfos()
	case ctl.NewTask:
		res, err = s.openTask(ctx, c.New)
	case ctl.SendText, ctl.AnswerTask:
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
func (s *Server) act(ctx context.Context, c ctl.Controlling) (any, error) {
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
	res := ctl.Outcomes{Tasks: make([]ctl.Outcome, len(tasks))}
	for i, id := range tasks {
		res.Tasks[i] = ctl.Outcome{Task: id, Error: why[id]}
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
	return ctl.Outcomes{Tasks: []ctl.Outcome{{Task: task}}}, nil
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
func (s *Server) sendText(ctx context.Context, c ctl.Controlling) (any, error) {
	task := c.Tasks[0]
	w, err := s.holding(ctx, task)
	switch {
	case err != nil:
	case c.Name == ctl.AnswerTask:
		err = w.AnswerNeed(ctx, board.ProgramAnswer{Task: task, Question: c.Question, Text: c.New.Text})
	default:
		err = w.SendText(ctx, task, c.New.Text)
	}
	if errors.Is(err, ctl.ErrStarting) {
		return nil, err //nolint:wrapcheck // for the client
	}
	res := ctl.Outcome{Task: task}
	if err != nil {
		res.Error = err.Error()
		if _, ok := errors.AsType[store.RefusedError](err); !ok {
			log.Printf("[WARN] ctl %s of task %d failed: %v", c.Name, task, err)
		}
	}
	return ctl.Outcomes{Tasks: []ctl.Outcome{res}}, nil
}
