package board

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/umputun/agterm-hub/app/board/tasks"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

// what every session can run, and what the supervisor alone can, in the order an answer lists them
var (
	forSessions   = []string{"stage", "plan", "need", "answered", "finish", "moved", "reply", "history", "new", "tell"}
	forSupervisor = []string{"look", "chat", "agent", "say", "note", "answer", "done", "forward", "offer", "ask", "start", "use", "settle"}
)

// Commands are the names of the commands a session may run, or with boss those of the supervisor alone.
func Commands(boss bool) []string {
	if boss {
		return slices.Clone(forSupervisor)
	}
	return slices.Clone(forSessions)
}

// verb is the command of a name, false for one that nobody knows. With boss only the supervisor may run it.
func (w *Window) verb(name string) (v tasks.Verb, boss, ok bool) {
	if name == "new" {
		return tasks.Verb{Usage: "PROJECT 'TITLE' 'WORDS'", Low: 3, High: 3, Run: w.open}, false, true
	}
	if v, ok = w.reports.Verb(name); ok {
		return v, false, true
	}
	v, ok = map[string]tasks.Verb{
		"look":    {Usage: "", Low: 0, High: 0, Run: w.lookAround},
		"chat":    {Usage: "CHAT [AFTER]", Low: 1, High: 2, Run: w.chat},
		"agent":   {Usage: "CHAT ID", Low: 2, High: 2, Run: w.keepAgent},
		"say":     {Usage: "ENTRY 'TEXT'", Low: 2, High: 2, Run: w.say},
		"note":    {Usage: "ENTRY 'TEXT'", Low: 2, High: 2, Run: w.note},
		"answer":  {Usage: "ENTRY 'TEXT'", Low: 2, High: 2, Run: w.answer},
		"done":    {Usage: "ENTRY", Low: 1, High: 1, Run: w.done},
		"forward": {Usage: "ENTRY TASK ['WORDS'] [--brief 'BRIEF']", Low: 2, High: 5, Run: w.forward},
		"offer":   {Usage: "ENTRY TASK", Low: 2, High: 2, Run: w.offer},
		"ask":     {Usage: "ENTRY SESSION 'QUESTION'", Low: 3, High: 3, Run: w.ask},
		"start":   {Usage: "ENTRY PART PROJECT 'TITLE' 'BRIEF' ['WORDS']", Low: 5, High: 6, Run: w.start},
		"use":     {Usage: "ENTRY PART SESSION 'TITLE' 'BRIEF' ['WORDS']", Low: 5, High: 6, Run: w.use},
		"settle":  {Usage: "TURN stage|finalizing|waiting|need|finish|answer|moved 'TEXT' ['LIKELY ANSWER' ...]", Low: 3, High: 7, Run: w.settle},
	}[name]
	return v, true, ok
}

// Command runs one command and returns what the caller reads. What a caller has to put right comes as
// store.RefusedError.
func (w *Window) Command(ctx context.Context, c tasks.Call) (string, error) {
	cmd, boss, ok := w.verb(c.Name)
	switch {
	case !ok:
		return "", store.Refuse("Commands: %s", strings.Join(slices.Concat(forSessions, forSupervisor), ", "))
	case boss && !w.callers.IsSupervisor(c):
		return "", store.Refuse("%s is for the supervisor of agterm-hub", c.Name)
	}
	if err := w.callers.SpeaksFor(ctx, c.Agent, c.Caller); err != nil {
		return "", store.ForUser(err)
	}
	said, err := "", tasks.ErrUsage
	if len(c.Args) >= cmd.Low && len(c.Args) <= cmd.High && !slices.Contains(c.Args, "-h") && !slices.Contains(c.Args, "--help") {
		said, err = w.runs(ctx, c, cmd)
	}
	switch {
	case errors.Is(err, tasks.ErrUsage):
		return "", store.Refuse("Usage: %s %s", c.Name, cmd.Usage)
	case errors.Is(err, store.ErrLetGo):
		return "", store.Refuse("%s. Go on in this session, and ask them here what you need from them", store.ErrLetGo)
	case err != nil:
		return "", store.ForUser(err)
	case said == "":
		return "ok", nil
	}
	return said, nil
}

// runs holds back the round, which has to see all or nothing of a command, and has the next one begin at once.
func (w *Window) runs(ctx context.Context, c tasks.Call, cmd tasks.Verb) (string, error) {
	w.busy.Lock()
	defer w.busy.Unlock()
	defer w.Wake()
	return cmd.Run(ctx, c)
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

// open starts a task that the user asked a session for and that is none of its own work.
func (w *Window) open(ctx context.Context, c tasks.Call) (string, error) {
	from, err := w.Store.Reports(ctx, c.Caller)
	if err != nil {
		return "", err //nolint:wrapcheck // Command says it
	}
	if err = tasks.CheckTitle(c.Args[1]); err != nil {
		return "", err
	}
	// before the project, or a session with no text of the user could try out what other windows have open
	text, err := w.typedTo(ctx, c, c.Args[2])
	if err != nil {
		return "", err
	}
	task := store.Task{Project: c.Args[0], Title: c.Args[1], Agent: w.Settings().WorkerAgent}
	if to := w.windowOf(ctx, task.Project); to != nil {
		return w.openIn(ctx, to, task, text)
	}
	if _, err = w.starts.In(task.Project); err != nil {
		return "", store.Refuse("%v\nor the full folder of a project that is open in another window with agterm-hub", err)
	}
	task.Window = w.id
	t, err := w.Store.Hand(ctx, task, text, w.wordsFor(task.Agent).Handed(words.From{Task: from.ID, Title: from.Title}))
	if err != nil {
		return "", err //nolint:wrapcheck // Command says it
	}
	return fmt.Sprintf("ok, task %d is on the user's page and starts in a session of its own. Go on with yours", t.ID), nil
}

// windowOf is the other window that has a project open, nil when this one has it too or none does.
func (w *Window) windowOf(ctx context.Context, project string) *Window {
	if _, opened := w.maker.HomeOf(project); opened {
		return nil
	}
	to := PickWindow(ctx, project, w.Others())
	// the home folder and those above it are no project, also with a session in them. It reads folders, which for one that
	// nobody has open can raise a prompt of macOS
	if to == nil || !slices.Contains(w.Sessions.Projects([]string{project}), project) {
		return nil
	}
	return to
}

// PickWindow is the one of these windows that has a project open, nil when none does. One where the user opened it comes
// before one where the hub did.
func PickWindow(ctx context.Context, project string, of []*Window) *Window {
	having := slices.DeleteFunc(slices.Clone(of), func(w *Window) bool {
		_, opened := w.maker.HomeOf(project)
		return !opened || !w.IsThere(ctx)
	})
	if len(having) == 0 {
		return nil
	}
	return slices.MinFunc(having, func(a, b *Window) int {
		byHub := func(o *Window) int {
			if home, _ := o.maker.HomeOf(project); home.Workspace == o.Settings().NewProjects {
				return 1
			}
			return 0
		}
		return cmp.Or(byHub(a)-byHub(b), cmp.Compare(a.last.Load().name, b.last.Load().name), cmp.Compare(a.id, b.id))
	})
}

// IsThere tells whether the window still has its hub. What the last round saw outlives a window that was closed.
func (w *Window) IsThere(ctx context.Context) bool {
	l, err := w.live.Read(ctx)
	return err == nil && l.Sessions[w.Hub.Session] != nil
}

// openIn starts a task in another window. Its session is not told which task it comes from, since the record of one
// window is not shown in another. The busy of that window is not taken: two that ask each other would wait for good.
func (w *Window) openIn(ctx context.Context, to *Window, task store.Task, text string) (string, error) {
	text, err := w.carried(text, to)
	if err != nil {
		return "", err
	}
	task.Window = to.id
	t, err := w.Store.Hand(ctx, task, text, w.wordsFor(task.Agent).Handed(words.From{}))
	if err != nil {
		return "", err //nolint:wrapcheck // Command says it
	}
	to.Wake()
	at := "another window"
	if name := to.last.Load().name; name != "" {
		at = "the window “" + name + "”"
	}
	return fmt.Sprintf("ok, task %d is on the user's page of %s and starts there in a session of its own. Go on with yours", t.ID, at), nil
}

// carried is a text of the user with its pictures copied to another window, whose page shows only its own.
func (w *Window) carried(text string, to *Window) (string, error) {
	typed, names := w.Images.Split(text)
	var res []string
	if typed != "" {
		res = append(res, typed)
	}
	for _, name := range names {
		data, _, ok := w.Images.Read(name)
		if !ok {
			return "", store.Refuse("A picture of that text is gone")
		}
		path, err := to.Images.Save(data)
		if err != nil {
			return "", fmt.Errorf("copy a picture: %w", err)
		}
		res = append(res, path)
	}
	return strings.Join(res, "\n"), nil
}

// typedTo is a part of what the user typed for the caller's task, with its pictures. The new task reads it as the user's
// words, and what a session writes by itself can come from a stranger whose text it read.
func (w *Window) typedTo(ctx context.Context, c tasks.Call, copied string) (string, error) {
	part, err := tasks.Text(copied, tasks.SayMax)
	if err != nil {
		return "", err
	}
	// a \n is a line break of the command, or the user typed it so
	forms := []string{part}
	if broken, failed := tasks.Prose(copied, tasks.SayMax); failed == nil && broken != part {
		forms = append(forms, broken)
	}
	lines, err := w.Store.Told(ctx, c.Caller)
	if err != nil {
		return "", err //nolint:wrapcheck // Command says it
	}
	// what the task began with is its own work, and for one about a PR it names what a stranger wrote
	for _, e := range slices.Backward(lines[min(1, len(lines)):]) {
		if e.Author != store.AuthorUser || e.Kind != store.KindText || e.State == store.StateFailed || e.State == store.StateDropped {
			continue
		}
		for _, form := range forms {
			if text, err := w.share(e, form); err == nil {
				return text, nil
			}
		}
	}
	return "", store.Refuse("WORDS is one part, copied exactly, of a text the user typed for this task after its first one. " +
		"The history command prints them")
}
