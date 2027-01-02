package board

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/review"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

const (
	lineMax    = 300
	sayMax     = 8000 // what a session says is one argument of a command
	choicesMax = 4
	stepsMax   = 40
	shownMax   = 28000 // an agent can show only the start of a longer output
)

const (
	waitingOnly = "Waiting is only for a long wait on something outside this session, or for a session the user keeps open while you need nothing from them. " +
		"It is never for what is under way, such as CI, a build, a merge or a deploy, nor for a review or your own test run. For what you need from the user, run need. " +
		"For the others, report the stage the work is in now."
	leftOut = "--left %d was left out: it is the minutes of work until all of the task is done, and you said %.0f with %.0f minutes of work since. " +
		"If you meant steps, or only this phase, run this again with the minutes for all of the task. If it is right, go on."
	noneMarked = "\nNo answer was marked as recommended. Leave this question as it is. In the next one put the answer you recommend first, " +
		`ending in " (Recommended)", with its reason as a point of the question, unless none is better.`
)

var errUsage = errors.New("usage")

// Call is one command that a session or the supervisor runs.
type Call struct {
	Name       string
	Args       []string
	Caller     store.Caller
	Agent      string // the name of the agent that calls, by its own word
	Entrypoint string // how that was started, as it says it itself
}

// verb is what one name does. usage is its arguments, of which it takes low to high.
type verb struct {
	usage     string
	low, high int
	boss      bool // only for the supervisor
	run       func(w *Window, ctx context.Context, c Call) (string, error)
}

// commandNames are all of them in the order an answer lists them.
var commandNames = []string{"stage", "plan", "need", "answered", "finish", "moved", "reply", "history", "new", "tell",
	"look", "chat", "agent", "say", "note", "answer", "done", "forward", "offer", "ask", "start", "use", "settle"}

func commandOf(name string) (verb, bool) {
	res, ok := map[string]verb{
		"stage":    {"NAME 'LINE' [--left MINUTES] [--answer]", 2, 5, false, (*Window).stage},
		"plan":     {"DONE [--left MINUTES] 'STEP' ...", 2, stepsMax + 2, false, (*Window).plan},
		"need":     {"'QUESTION' ['LIKELY ANSWER' ...]", 1, 1 + choicesMax, false, (*Window).need},
		"answered": {"QUESTION", 1, 1, false, (*Window).answeredHere},
		"finish":   {"'RESULT' [--good|--bad] [--answer]", 1, 3, false, (*Window).finish},
		"moved":    {"'WHO WORKS ON IT NOW'", 1, 1, false, (*Window).movedTo},
		"reply":    {"ASK 'ANSWER'", 2, 2, false, (*Window).replyAsk},
		"history":  {"", 0, 0, false, (*Window).history},
		"new":      {"PROJECT 'TITLE' 'WORDS'", 3, 3, false, (*Window).open},
		"tell":     {"TASK 'TEXT'", 2, 2, false, (*Window).tellTask},
		"look":     {"", 0, 0, true, (*Window).lookAround},
		"chat":     {"CHAT [AFTER]", 1, 2, true, (*Window).chat},
		"agent":    {"CHAT ID", 2, 2, true, (*Window).keepAgent},
		"say":      {"ENTRY 'TEXT'", 2, 2, true, (*Window).say},
		"note":     {"ENTRY 'TEXT'", 2, 2, true, (*Window).note},
		"answer":   {"ENTRY 'TEXT'", 2, 2, true, (*Window).answer},
		"done":     {"ENTRY", 1, 1, true, (*Window).done},
		"forward":  {"ENTRY TASK ['WORDS'] [--brief 'BRIEF']", 2, 5, true, (*Window).forward},
		"offer":    {"ENTRY TASK", 2, 2, true, (*Window).offer},
		"ask":      {"ENTRY SESSION 'QUESTION'", 3, 3, true, (*Window).ask},
		"start":    {"ENTRY PART PROJECT 'TITLE' 'BRIEF' ['WORDS']", 5, 6, true, (*Window).start},
		"use":      {"ENTRY PART SESSION 'TITLE' 'BRIEF' ['WORDS']", 5, 6, true, (*Window).use},
		"settle": {"TURN stage|finalizing|waiting|need|finish|answer|moved 'TEXT' ['LIKELY ANSWER' ...]", 3, 3 + choicesMax, true,
			(*Window).settle},
	}[name]
	return res, ok
}

// Commands are the names of the commands a session may run, or with boss those of the supervisor alone.
func Commands(boss bool) []string {
	return slices.DeleteFunc(slices.Clone(commandNames), func(name string) bool {
		c, _ := commandOf(name)
		return c.boss != boss
	})
}

// Command runs one command and returns what the caller reads. What a caller has to put right comes as
// store.RefusedError.
func (w *Window) Command(ctx context.Context, c Call) (string, error) {
	cmd, ok := commandOf(c.Name)
	switch {
	case !ok:
		return "", refuse("Commands: %s", strings.Join(commandNames, ", "))
	case cmd.boss && !w.isBoss(c):
		return "", refuse("%s is for the supervisor of agterm-hub", c.Name)
	}
	if err := w.speaksFor(ctx, c.Agent, c.Caller); err != nil {
		return "", w.replied(err)
	}
	said, err := "", errUsage
	if len(c.Args) >= cmd.low && len(c.Args) <= cmd.high && !slices.Contains(c.Args, "-h") && !slices.Contains(c.Args, "--help") {
		said, err = w.runs(ctx, c, cmd)
	}
	switch {
	case errors.Is(err, errUsage):
		return "", refuse("Usage: %s %s", c.Name, cmd.usage)
	case errors.Is(err, store.ErrLetGo):
		return "", refuse("%s. Go on in this session, and ask them here what you need from them", store.ErrLetGo)
	case err != nil:
		return "", w.replied(err)
	case said == "":
		return "ok", nil
	}
	return said, nil
}

// runs holds back the round, which has to see all or nothing of a command, and has the next one begin at once.
func (w *Window) runs(ctx context.Context, c Call, cmd verb) (string, error) {
	w.busy.Lock()
	defer w.busy.Unlock()
	defer w.Wake()
	return cmd.run(w, ctx, c)
}

// isBoss tells whether the supervisor calls, or a subagent of it, which has its conversation. Whether another conversation
// has replaced that is for speaksFor.
func (w *Window) isBoss(c Call) bool {
	return c.Caller.Session == w.Hub.Session && c.Caller.Pane == w.Hub.Pane && c.Agent == w.Hub.Agent &&
		c.Caller.Conversation != "" && w.boss().Interactive(c.Entrypoint)
}

// replaced tells whether another conversation is known to have taken the place of the caller's. While none is known, as
// before the hooks found a new server, nobody can say so.
func (w *Window) replaced(a agents.Agent, by store.Caller) bool {
	now := a.Conversation(by.Pane)
	return now != "" && now != by.Conversation
}

const errWrongCaller = store.RefusedError("This conversation is with another agent than --caller names. Run the command as your instructions have it")

const errReplaced = store.RefusedError("The hub knows another conversation in this pane. If this one has taken its place, run the command once more")

// speaksFor refuses a caller that names another agent than the one its session, or its conversation, is known with. The
// name gives no rights: who may do what still goes by the session, the pane and the conversation. It refuses one whose
// conversation was replaced too.
func (w *Window) speaksFor(ctx context.Context, name string, by store.Caller) error {
	own, err := w.Agents.Get(name)
	if err != nil {
		return refuse("%v", err)
	}
	if by.Session != "" && by.Session == w.Hub.Session && by.Pane == w.Hub.Pane && name != w.Hub.Agent {
		return errWrongCaller
	}
	for _, a := range w.Agents.All() {
		if a.Name() != name && by.Conversation != "" && a.Conversation(by.Pane) == by.Conversation {
			return errWrongCaller
		}
	}
	if by.Conversation != "" && w.replaced(own, by) {
		return errReplaced
	}
	by.Window = w.id
	another, err := w.Store.WithAnother(ctx, by, name)
	if err != nil {
		return fmt.Errorf("read which agent is there: %w", err)
	}
	if another {
		return errWrongCaller
	}
	return nil
}

func refuse(format string, args ...any) error {
	return store.RefusedError(fmt.Sprintf(format, args...))
}

func textOf(value string, limit int) (string, error) {
	if strings.TrimSpace(value) == "" || utf8.RuneCountInString(value) > limit {
		return "", refuse("A text of 1 to %d characters is needed", limit)
	}
	return strings.TrimSpace(value), nil
}

// prose is a text for the user. A command is one line, so its line breaks come written as \n.
func prose(value string, limit int) (string, error) {
	return textOf(strings.ReplaceAll(value, `\n`, "\n"), limit)
}

var digits = regexp.MustCompile(`^\d{1,18}$`)

func numberOf(value string) (int64, error) {
	if !digits.MatchString(value) {
		return 0, refuse("%q is not a number", value)
	}
	return strconv.ParseInt(value, 10, 64) //nolint:wrapcheck // 18 digits always fit
}

func numbersOf(values ...string) ([]int64, error) {
	res := make([]int64, len(values))
	for i, value := range values {
		n, err := numberOf(value)
		if err != nil {
			return nil, err
		}
		res[i] = n
	}
	return res, nil
}

var (
	minutesGiven = regexp.MustCompile(`^[1-9]\d{0,3}$`)
	leftFlag     = regexp.MustCompile(`^--left(=.*)?$`)
)

// minutesIn takes the minutes of work left out of a report's arguments, 0 for none given.
func minutesIn(args []string) (rest []string, minutes int, err error) {
	rest = slices.Clone(args)
	if at := slices.Index(rest, "--left"); at >= 0 {
		given := ""
		if at+1 < len(rest) {
			given = rest[at+1]
		}
		if minutesGiven.MatchString(given) {
			minutes, _ = strconv.Atoi(given)
			rest = slices.Delete(rest, at, at+2)
		}
	}
	// a second one, or --left=25, would else become a step of the plan
	if slices.ContainsFunc(rest, leftFlag.MatchString) {
		return nil, 0, refuse("--left is the whole minutes of work left, 1 or more, given once as --left 25")
	}
	return rest, minutes, nil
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
		return nil, "", refuse("--brief is what their words are about, given once as --brief 'text'")
	}
	return rest, brief, nil
}

// likely is the likely answers of a question as its line keeps them.
func likely(choices []string) (string, error) {
	res := make([]string, len(choices))
	for i, choice := range choices {
		text, err := textOf(choice, lineMax)
		if err != nil {
			return "", err
		}
		res[i] = strings.ReplaceAll(text, "\n", " ")
	}
	data, err := json.Marshal(res)
	if err != nil {
		return "", fmt.Errorf("keep the likely answers: %w", err)
	}
	return string(data), nil
}

// answersReport is what a report is answered with: the question the task has open, and why its minutes were left out.
func (w *Window) answersReport(t store.Task, minutes int) string {
	said := ""
	if t.Need > 0 {
		said = fmt.Sprintf("ok. %s\nIf the user answered all of it in this session, run %s answered %d", t.StillWaits(), w.wordsFor(t.Agent).Program(), t.Need)
	}
	pace, _ := t.Bar()
	// a number that was taken is the last one there
	if minutes == 0 || pace.Guess() == 0 || pace.Guess() == float64(minutes) {
		return said
	}
	if said == "" {
		said = "ok."
	}
	return said + "\n" + fmt.Sprintf(leftOut, minutes, pace.Guess(), pace.Ran(w.now())/60)
}

func (w *Window) stage(ctx context.Context, c Call) (string, error) {
	name := c.Args[0]
	if !store.IsStage(name) && name != store.StageWaiting {
		return "", refuse("A stage is one of %s, %s", strings.Join(store.Stages, ", "), store.StageWaiting)
	}
	line, minutes, err := minutesIn(c.Args[1:])
	if err != nil {
		return "", err
	}
	r := store.Report{Kind: store.KindStage, Context: name, Minutes: minutes}
	if slices.Contains(line, "--answer") {
		line, r.Reason = slices.DeleteFunc(line, func(arg string) bool { return arg == "--answer" }), store.ReasonAnswer
	}
	if len(line) != 1 {
		return "", errUsage
	}
	r.Text, err = prose(line[0], lineMax)
	if err != nil {
		return "", err
	}
	t, err := w.Store.Report(ctx, c.Caller, r)
	if err != nil {
		return "", err //nolint:wrapcheck // Command says it
	}
	said := w.answersReport(t, minutes)
	if name != store.StageWaiting {
		return said, nil
	}
	// a session loses its brief when its conversation is compacted, and then takes a review of the user for a wait
	if said == "" {
		return "ok. " + waitingOnly, nil
	}
	return said + "\n" + waitingOnly, nil
}

func (w *Window) plan(ctx context.Context, c Call) (string, error) {
	steps, minutes, err := minutesIn(c.Args[1:])
	if err != nil {
		return "", err
	}
	if len(steps) == 0 || len(steps) > stepsMax {
		return "", errUsage
	}
	done, err := numberOf(c.Args[0])
	if err != nil {
		return "", err
	}
	for i, step := range steps {
		if steps[i], err = textOf(step, lineMax); err != nil {
			return "", err
		}
	}
	if done >= int64(len(steps)) {
		// the record takes no minutes with all steps done
		minutes = 0
	}
	t, err := w.Store.Plan(ctx, c.Caller, store.Steps{Done: int(done), Items: steps}, minutes)
	if err != nil {
		return "", err //nolint:wrapcheck // Command says it
	}
	return w.answersReport(t, minutes), nil
}

// shows is what the calling agent has open to ask the user already, "" with nothing or when that cannot be read.
func (w *Window) shows(ctx context.Context, by store.Caller) string {
	l, err := w.read(ctx)
	if err != nil {
		return ""
	}
	s := l.sessions[by.Session]
	if s == nil {
		return ""
	}
	if slices.ContainsFunc(listed(s), func(r review.Listed) bool { return r.Pane == "" || s.PaneID(r.Pane) == by.Pane }) {
		return "review"
	}
	there, ok := w.live(store.Task{Window: by.Window, Session: by.Session, Pane: by.Pane, Conversation: by.Conversation}, l)
	if !ok {
		return ""
	}
	if turn, err := w.turn(there.agent, there.conversation, false); err == nil && turn.Ask != nil {
		return "dialog"
	}
	return ""
}

func (w *Window) need(ctx context.Context, c Call) (string, error) {
	choices, err := likely(c.Args[1:])
	if err != nil {
		return "", err
	}
	text, err := prose(c.Args[0], sayMax)
	if err != nil {
		return "", err
	}
	if shown := w.shows(ctx, c.Caller); shown != "" {
		// a task the user removed is not on the page, which this refuses in its own words
		if _, err = w.Store.AtWork(ctx, c.Caller); err != nil {
			return "", err //nolint:wrapcheck // Command says it
		}
		return "", refuse("The %s is already on the user's page. If a separate question remains, ask it after the %s.", shown, shown)
	}
	t, err := w.Store.Report(ctx, c.Caller, store.Report{Kind: store.KindNeed, Text: text, Context: choices})
	if err != nil {
		return "", err //nolint:wrapcheck // Command says it
	}
	said := fmt.Sprintf("ok, question %d is on the user's page and stays until they answer it. End the turn now, and open no page or dialog for the same question. "+
		"If they answer all of it in this session, run %s answered %d", t.Need, w.wordsFor(t.Agent).Program(), t.Need)
	if len(c.Args) > 2 && !slices.ContainsFunc(c.Args[1:], isRecommended) {
		// about the next one only: asked again, this one would be a second question and lose what the user picked
		said += noneMarked
	}
	return said, nil
}

func isRecommended(choice string) bool { return recommended.MatchString(strings.TrimSpace(choice)) }

func (w *Window) answeredHere(ctx context.Context, c Call) (string, error) {
	question, err := numberOf(c.Args[0])
	if err != nil {
		return "", err
	}
	return "", w.Store.AnsweredHere(ctx, c.Caller, question) //nolint:wrapcheck // Command says it
}

func (w *Window) finish(ctx context.Context, c Call) (string, error) {
	var texts []string
	r, went := store.Report{Kind: store.KindResult}, 0
	for _, arg := range c.Args {
		switch arg {
		case "--answer":
			r.Context = store.KindAnswer
		case "--good":
			r.Reason, went = store.ReasonGood, went+1
		case "--bad":
			r.Reason, went = store.ReasonBad, went+1
		default:
			texts = append(texts, arg)
		}
	}
	if len(texts) != 1 || went > 1 {
		return "", errUsage
	}
	return "", w.result(ctx, c, texts[0], r)
}

func (w *Window) movedTo(ctx context.Context, c Call) (string, error) {
	return "", w.result(ctx, c, c.Args[0], store.Report{Kind: store.KindResult, Context: store.StageMoved})
}

func (w *Window) result(ctx context.Context, c Call, text string, r store.Report) error {
	var err error
	if r.Text, err = prose(text, sayMax); err != nil {
		return err
	}
	_, err = w.Store.Report(ctx, c.Caller, r)
	return err //nolint:wrapcheck // Command says it
}

func (w *Window) replyAsk(ctx context.Context, c Call) (string, error) {
	ask, err := numberOf(c.Args[0])
	if err != nil {
		return "", err
	}
	text, err := textOf(c.Args[1], sayMax)
	if err != nil {
		return "", err
	}
	_, err = w.Store.Answer(ctx, c.Caller, ask, text)
	return "", err //nolint:wrapcheck // Command says it
}

// history is what was said and reported on the caller's task, and where its earlier conversations are.
func (w *Window) history(ctx context.Context, c Call) (string, error) {
	a, err := w.Agents.Get(c.Agent)
	if err != nil {
		return "", refuse("%v", err)
	}
	lines, err := w.Store.Told(ctx, c.Caller)
	if err != nil {
		return "", err //nolint:wrapcheck // Command says it
	}
	logs := w.logsOf(a, conversationsIn(lines))
	if logs == "" {
		logs = "No log of an earlier conversation is left."
	}
	return w.wholly(strings.Join(append(w.toldIn(lines, true), logs), "\n\n")), nil
}

// wholly has a long record read to its end, since an agent may see only its start.
func (w *Window) wholly(record string) string {
	if utf8.RuneCountInString(record) <= shownMax {
		return record
	}
	return w.Words.ReadAll() + "\n\n" + record
}

// open starts a task that the user asked a session for and that is none of its own work.
func (w *Window) open(ctx context.Context, c Call) (string, error) {
	from, err := w.Store.Reports(ctx, c.Caller)
	if err != nil {
		return "", err //nolint:wrapcheck // Command says it
	}
	if err = checkTitle(c.Args[1]); err != nil {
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
	if _, err = w.startsIn(task.Project); err != nil {
		return "", refuse("%v\nor the full folder of a project that is open in another window with agterm-hub", err)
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
	if w.opened(project) {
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
	having := slices.DeleteFunc(slices.Clone(of), func(w *Window) bool { return !w.opened(project) || !w.IsThere(ctx) })
	if len(having) == 0 {
		return nil
	}
	return slices.MinFunc(having, func(a, b *Window) int {
		byHub := func(o *Window) int {
			if o.known.Load().homes[project].workspace == o.Settings().NewProjects {
				return 1
			}
			return 0
		}
		return cmp.Or(byHub(a)-byHub(b), cmp.Compare(a.last.Load().name, b.last.Load().name), cmp.Compare(a.id, b.id))
	})
}

// opened tells whether a project has a session in this window that a new one can go under.
func (w *Window) opened(project string) bool {
	_, ok := w.known.Load().homes[project]
	return ok
}

// IsThere tells whether the window still has its hub. What the last round saw outlives a window that was closed.
func (w *Window) IsThere(ctx context.Context) bool {
	l, err := w.read(ctx)
	return err == nil && l.sessions[w.Hub.Session] != nil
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
			return "", refuse("A picture of that text is gone")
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
func (w *Window) typedTo(ctx context.Context, c Call, copied string) (string, error) {
	part, err := textOf(copied, sayMax)
	if err != nil {
		return "", err
	}
	// a \n is a line break of the command, or the user typed it so
	forms := []string{part}
	if broken, failed := prose(copied, sayMax); failed == nil && broken != part {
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
	return "", refuse("WORDS is one part, copied exactly, of a text the user typed for this task after its first one. " +
		"The history command prints them")
}

// startsIn is a project that work can start in, given by its folder.
func (w *Window) startsIn(folder string) (string, error) {
	all := w.Sessions.Projects(w.last.Load().projects)
	if !slices.Contains(all, folder) {
		called, listed := w.called(all), slices.Clone(all)
		for i, project := range listed {
			if name := called[project]; name != "" {
				listed[i] += " (called " + name + ")"
			}
		}
		return "", refuse("PROJECT is one of these folders:\n%s", strings.Join(listed, "\n"))
	}
	return folder, nil
}

// tellTask brings a text to the session of another task.
func (w *Window) tellTask(ctx context.Context, c Call) (string, error) {
	from, err := w.Store.Reports(ctx, c.Caller)
	if err != nil {
		return "", err //nolint:wrapcheck // Command says it
	}
	id, err := numberOf(c.Args[0])
	if err != nil {
		return "", err
	}
	text, err := textOf(c.Args[1], sayMax)
	if err != nil {
		return "", err
	}
	if id == from.ID {
		return "", refuse("Task %d is your own", id)
	}
	to, l, err := w.taskNow(ctx, id)
	if err != nil {
		return "", err
	}
	if _, ok := w.live(to, l); !ok {
		return "", refuse("The session of task %d is not at work, so nothing was sent", id)
	}
	m := store.Message{Task: &to.ID, Kind: store.MailTell, Session: to.Session, Pane: to.Pane, Conversation: to.Conversation,
		Text: w.wordsFor(to.Agent).Tell(words.From{Task: from.ID, Title: from.Title, Text: text})}
	if _, err := w.Store.Post(ctx, m); err != nil {
		return "", fmt.Errorf("send it to task %d: %w", id, err)
	}
	return fmt.Sprintf("ok, the session of task %d gets it at its next step. Do not send it again", id), nil
}

var plainTitle = regexp.MustCompile(`^[\p{L}\p{N}_][\p{L}\p{N}_ .,:#/()+-]{0,79}$`)

func checkTitle(value string) error {
	if !plainTitle.MatchString(value) {
		return refuse("TITLE is up to 80 plain characters")
	}
	return nil
}
