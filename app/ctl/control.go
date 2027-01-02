package ctl

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jessevdk/go-flags"

	"github.com/umputun/agterm-hub/app/board"
)

// the commands of ctl beside those that act on tasks, which board.Control takes.
const (
	ListTasks    = "tasks"
	OneTask      = "task"
	ListProjects = "projects"
	NewTask      = "new"
	SendText     = "send"
	AnswerTask   = "answer"
)

// aText stands for the text of a program while go-flags reads the line.
const aText = "TEXT"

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
	if c.Name != NewTask {
		return args
	}
	// an unset variable of a script must not become this folder
	if c.New.Project != "" && !filepath.IsAbs(c.New.Project) {
		c.New.Project = filepath.Join(folder, c.New.Project)
	}
	return []string{NewTask, "--project=" + filepath.Clean(c.New.Project), "--title=" + c.New.Title, c.New.Text}
}

// Outcome is how a command went for one task.
type Outcome struct {
	Task  int64  `json:"task"`
	Error string `json:"error,omitempty"`
}

// Outcomes is what a command prints that did something to tasks.
type Outcomes struct {
	Tasks []Outcome `json:"tasks"`
}

// ParseControl reads the command line of ctl. A call for help is a flags.Error with the usage in it. The last argument of
// a command that takes a text is that text, whatever it looks like, unless nothing else was given.
func ParseControl(args []string) (Controlling, error) {
	text := ""
	if len(args) > 2 && slices.Contains([]string{NewTask, SendText, AnswerTask}, args[0]) {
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
		{ListTasks, "the tasks the page lists, of all windows", &struct{}{}},
		{OneTask, "one task with its question, its plan and its result", &one},
		{ListProjects, "the folders a task can start in", &struct{}{}},
		{NewTask, "open a task with a session of its own", &begin},
		{SendText, "send a text to a task at work", &send},
		{AnswerTask, "answer the question a task waits with", &answer},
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
	case OneTask:
		res.Tasks = []int64{one.Args.Task}
	case NewTask:
		res.New = board.NewTask{Project: begin.Project, Title: begin.Title, Text: text}
	case SendText:
		res.Tasks, res.New.Text = []int64{send.Args.Task}, text
	case AnswerTask:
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
	var all Outcomes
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
