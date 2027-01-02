package words

import (
	"errors"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"text/template"
	"unicode"
	"unicode/utf8"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	folder    = "texts/"
	extension = ".md"
	// filledMax ends a text that includes itself.
	filledMax = 1 << 20
	// CallerFlag stands before a command of the hub and names the agent that runs it.
	CallerFlag = "--caller"
	// Usual is the agent of a command that names none.
	Usual = "claude"

	dialogMax = 500 // characters a dialog takes as an answer
)

// common are the placeholders every text has.
type common struct {
	User  string // the name of the user, or "the user"
	Hub   string // the command of the hub, ready for a shell
	Typed string // the label on what the user types to a session
}

// Item is what a task from a forge or from a chat is about.
type Item struct {
	Link  string // "" for a message of a chat that gives no links
	About string // "app PR 5", "Message 17"
}

// Neighbor is another task at work in the window, as the session of task Own is told of it.
type Neighbor struct {
	Joins   bool   // it started just now, else it was there before
	Project string // the name of its project, empty when it is the one of task Own
	Title   string
	Task    int64
	Session string
	Own     int64
}

// From is the task whose session wrote to another one, or opened it.
type From struct {
	Task  int64
	Title string
	Text  string // what it wrote, "" for a task it opened
}

type fromText struct {
	common
	From
}

type itemText struct {
	common
	Item
}

type neighborText struct {
	common
	Neighbor
}

// Words fills the texts for one agent. A change of a setting or of a file counts from the next text on.
type Words struct {
	cfg  *config.Config
	hub  string
	to   agents.Agent // who reads them, nil for nobody in particular
	told *told
}

// told are the last errors that were logged, by the name of the text.
type told struct {
	mu sync.Mutex
	of map[string]string
}

// plain is a word no shell reads anything into, such as /home/user/app or a=b. Any other one is quoted.
var plain = regexp.MustCompile(`^[\w@%+=:,./-]+$`)

// New takes the full path of the running program, which the sessions call.
func New(cfg *config.Config, hub string) *Words {
	if !plain.MatchString(hub) {
		hub = "'" + strings.ReplaceAll(hub, "'", `'\''`) + "'"
	}
	return &Words{cfg: cfg, hub: hub, told: &told{of: map[string]string{}}}
}

// For prepares texts with the commands and instructions for this agent.
func (w *Words) For(a agents.Agent) *Words {
	res := *w
	res.to = a
	return &res
}

// Brief is what the supervisor and its subagents are told.
func (w *Words) Brief(a agents.Agent) agents.Brief {
	to := w.For(a)
	return agents.Brief{Rules: to.Supervisor(), Chats: to.Chat()}
}

// tell is a text that an agent works by, with what the agent itself adds for that work.
func (w *Words) tell(role agents.Role, name string, data any) string {
	text := w.fill(name, data)
	if w.to == nil {
		return text
	}
	if more := strings.TrimSpace(w.to.AddPrompt(role)); more != "" {
		text += "\n\n" + more
	}
	return text
}

// Supervisor is the rules of the agent under the page.
func (w *Words) Supervisor() string { return w.tell(agents.Supervising, "supervisor", w.common()) }

// Chat is what the subagent that answers one chat is told.
func (w *Words) Chat() string { return w.tell(agents.Chatting, "chat", w.common()) }

// Report tells the session of a new task how to say where it stands.
func (w *Words) Report() string { return w.tell(agents.Working, "report", w.common()) }

// Joined asks a session that another program opened for its result alone.
func (w *Words) Joined() string { return w.tell(agents.Working, "joined", w.common()) }

// Followed asks a session that was already at work for its progress too.
func (w *Words) Followed() string { return w.tell(agents.Working, "followed", w.common()) }

// Continues is Report for a completed task that goes on in a new session.
func (w *Words) Continues() string { return w.tell(agents.Working, "continues", w.common()) }

// PassedOn is Continues for a text that the supervisor passed on.
func (w *Words) PassedOn() string { return w.tell(agents.Working, "passed-on", w.common()) }

// Resumed tells the session of a paused task that it goes on.
func (w *Words) Resumed() string { return w.fill("resumed", w.common()) }

// Past stands before the record of another task.
func (w *Words) Past() string { return w.fill("past", w.common()) }

// ReadAll stands before a record so long that an agent may see only its start.
func (w *Words) ReadAll() string { return w.fill("read-all", w.common()) }

// Decide is what autopilot answers when nothing is recommended.
func (w *Words) Decide() string { return w.fill("decide", w.common()) }

// Pilot is what the user has a session told as autopilot is turned on or off for its task, "" for nothing.
func (w *Words) Pilot(turn store.PilotTurn) string {
	name, turned := "autopilot-on", "on"
	if turn == store.PilotOff {
		name, turned = "autopilot-off", "off"
	}
	c := w.common()
	text := w.fill(name, c)
	if text == "" {
		return ""
	}
	res := fmt.Sprintf("%s %s turned autopilot %s for this task. This is what they tell you with it, in their own words:\n%s",
		LabelHub, capital(c.User), turned, Quoted(text))
	if calls := w.SkillUse(text); calls != "" {
		res += "\n\n" + calls
	}
	return res
}

// ReviewItem is what a task starts with that reviews an item. It stands as the user's own words.
func (w *Words) ReviewItem(it Item) string { return w.fill("review-item", itemText{w.common(), it}) }

// WorkItem is what a task starts with that works on an item. It stands as the user's own words.
func (w *Words) WorkItem(it Item) string { return w.fill("work-item", itemText{w.common(), it}) }

// TypedItem is the brief for words the user typed at an item, with Report in it.
func (w *Words) TypedItem(it Item) string {
	return w.tell(agents.Working, "typed-item", itemText{w.common(), it})
}

// WorkMessage is what a task starts with that deals with a message of a chat. It stands as the user's own words.
func (w *Words) WorkMessage(it Item) string { return w.fill("work-message", itemText{w.common(), it}) }

// TypedMessage is the brief for words the user typed at a message, with Report in it.
func (w *Words) TypedMessage(it Item) string {
	return w.tell(agents.Working, "typed-message", itemText{w.common(), it})
}

// MessageNews tells the session of a task that others wrote more on its message. It is one paragraph, like Neighbor.
func (w *Words) MessageNews() string { return paragraph(w.fill("message-news", w.common())) }

// Neighbor tells one task of another one. It is one paragraph, since a blank line reads as the start of other mail.
func (w *Words) Neighbor(n Neighbor) string {
	for _, field := range []*string{&n.Project, &n.Title, &n.Session} {
		*field = oneLine(*field)
	}
	return paragraph(w.fill("neighbor", neighborText{w.common(), n}))
}

// NeighborAgain is a text of Neighbor cut down to its first line, for the second and later ones in one piece of mail.
// An agent can cut that, Claude Code after 10,000 characters.
func (w *Words) NeighborAgain(text string) string {
	first, _, _ := strings.Cut(text, "\n")
	return paragraph(first + " " + w.fill("neighbor-again", w.common()))
}

// Tell is what the session of one task writes to that of another one, in one paragraph like Neighbor.
func (w *Words) Tell(f From) string {
	f.Title, f.Text = oneLine(f.Title), oneLine(f.Text)
	return paragraph(w.fill("tell", fromText{w.common(), f}))
}

// Handed is Report for a task that the session of another one opened.
func (w *Words) Handed(f From) string {
	return w.tell(agents.Working, "handed", fromText{w.common(), f})
}

// FromProgram is Report for a task that a program opened.
func (w *Words) FromProgram() string { return w.tell(agents.Working, "program", w.common()) }

// Program is the hub as it stands in a command of a session, with the name of the agent that runs it unless that is the
// usual one.
func (w *Words) Program() string {
	if w.to == nil {
		return w.hub
	}
	return Command(w.hub, w.to.Name())
}

// Command is the program of the hub, ready for a shell, as this agent runs it. For the usual one it is the program alone,
// which the permission rules of the user and their own texts go by.
func Command(program, caller string) string {
	if caller == "" || caller == Usual {
		return program
	}
	return program + " " + CallerFlag + " " + caller
}

// Problems are the errors in the user's own texts by the name of the text. In place of these the built-in ones are used.
func (w *Words) Problems() map[string]string {
	own, failed := w.own()
	good, broken := w.sound(own)
	maps.Copy(failed, broken)
	for name, text := range good {
		if err := w.clash(name, text, good); err != nil {
			failed[name] = err
		}
	}
	res := map[string]string{}
	for name, err := range failed {
		res[folder+name+extension] = err.Error()
	}
	return res
}

// Check says what is wrong with a text the user wants to have in place of the built-in one, named as in config. Names
// of other packages pass.
func (w *Words) Check(file, text string) error {
	name := strings.TrimSuffix(strings.TrimPrefix(file, folder), extension)
	data, ok := w.samples()[name]
	if !ok || path.Join(folder, name+extension) != file {
		return nil
	}
	if _, _, err := w.try(name, data, map[string]string{name: text}); err != nil {
		return err
	}
	own, _ := w.own()
	others, _ := w.sound(own)
	return w.clash(name, text, others)
}

// sound are those of the user's texts that work beside the built-in ones, with the errors of the rest.
func (w *Words) sound(own map[string]string) (good map[string]string, failed map[string]error) {
	good, failed = map[string]string{}, map[string]error{}
	samples := w.samples()
	for name, text := range own {
		if _, _, err := w.try(name, samples[name], map[string]string{name: text}); err != nil {
			failed[name] = err
			continue
		}
		good[name] = text
	}
	return good, failed
}

// clash is the error of a text that has none alone but beside others of the user, such as when two include each other.
func (w *Words) clash(name, text string, others map[string]string) error {
	data := w.samples()[name]
	own := maps.Clone(others)
	delete(own, name)
	if _, _, err := w.try(name, data, own); err != nil {
		return nil //nolint:nilerr // that is the fault of another text
	}
	own[name] = text
	_, _, err := w.try(name, data, own)
	return err
}

func (w *Words) common() common {
	user := strings.TrimSpace(w.cfg.Settings().UserName)
	if user == "" {
		user = "the user"
	}
	return common{User: user, Hub: w.Program(), Typed: LabelTyped}
}

// samples are all texts of this package, each with values like those it gets. A part gets those of
// the texts it stands in.
func (w *Words) samples() map[string]any {
	c := w.common()
	it := itemText{c, Item{Link: "https://example.com/owner/app/pull/5", About: "app PR 5"}}
	res := map[string]any{
		"review-item":   it,
		"work-item":     it,
		"typed-item":    it,
		"work-message":  it,
		"typed-message": it,
		"parts/message": it,
		"tell":          fromText{c, From{Task: 2, Title: "fix the build", Text: "I merge now"}},
		"handed":        fromText{c, From{Task: 2, Title: "fix the build"}},
		"neighbor": neighborText{c, Neighbor{
			Joins:   true,
			Project: "app",
			Title:   "fix the build",
			Task:    2,
			Session: "S2",
			Own:     1,
		}},
	}
	for _, name := range []string{"supervisor", "chat", "report", "joined", "followed", "program", "continues", "passed-on", "resumed",
		"past", "read-all", "neighbor-again", "decide", "autopilot-on", "autopilot-off", "message-news", "forwarded", "answer-first", "own-task", "skill",
		"parts/stage", "parts/left", "parts/plan", "parts/confirm", "parts/other-work", "parts/new-task", "parts/commands",
		"parts/pictures", "parts/outcome", "parts/complete", "parts/answer", "parts/moved"} {
		res[name] = c
	}
	return res
}

// fill gives a text with its placeholders filled. A text or part of the user that fails is left out for the built-in one.
func (w *Words) fill(name string, data any) string {
	own, failed := w.own()
	for one, err := range failed {
		w.report(one, err)
	}
	for {
		res, bad, err := w.try(name, data, own)
		if err == nil {
			return res
		}
		if len(own) == 0 {
			log.Printf("[ERROR] the built-in text %s cannot be filled: %v", name, err)
			return ""
		}
		if _, ok := own[bad]; ok {
			w.report(bad, err)
			delete(own, bad)
			continue
		}
		// nobody can tell which one it was, such as with parts that include each other
		w.report(name, err)
		clear(own)
	}
}

// own are the texts the user has in place of the built-in ones, with the errors of those that cannot be read.
func (w *Words) own() (res map[string]string, failed map[string]error) {
	res, failed = map[string]string{}, map[string]error{}
	for name := range w.samples() {
		file := folder + name + extension
		text, err := w.cfg.Text(file)
		if err != nil {
			failed[name] = err
			continue
		}
		if builtin, err := w.cfg.Builtin(file); err == nil && text != builtin {
			res[name] = text
		}
	}
	return res, failed
}

// try fills one text with all others at hand as its parts. On an error bad is the text that has it, as far as known.
func (w *Words) try(name string, data any, own map[string]string) (res, bad string, err error) {
	set := template.New("").Funcs(template.FuncMap{"cap": capital})
	for _, part := range slices.Sorted(maps.Keys(w.samples())) {
		text, ok := own[part]
		if !ok {
			if text, err = w.cfg.Builtin(folder + part + extension); err != nil {
				return "", part, fmt.Errorf("read the built-in text: %w", err)
			}
		}
		if _, err = set.New(part).Parse(strings.TrimSpace(text)); err != nil {
			return "", part, fmt.Errorf("parse %s: %w", part, err)
		}
	}
	var out limited
	if err := set.ExecuteTemplate(&out, name, data); err != nil {
		if failed, ok := errors.AsType[template.ExecError](err); ok {
			bad = failed.Name
		}
		return "", bad, fmt.Errorf("fill %s: %w", name, err)
	}
	res = strings.TrimSpace(out.String())
	if name == "decide" && (strings.ContainsAny(res, "\r\n") || utf8.RuneCountInString(res) > dialogMax) {
		return "", name, fmt.Errorf("fill %s: a dialog takes one line of up to %d characters", name, dialogMax)
	}
	return res, "", nil
}

// report logs what is wrong with a text once, since a text is filled for each mail.
func (w *Words) report(name string, err error) {
	w.told.mu.Lock()
	defer w.told.mu.Unlock()
	if w.told.of[name] == err.Error() {
		return
	}
	w.told.of[name] = err.Error()
	log.Printf("[WARN] your own text %s%s%s is left out, the built-in one is used: %v", folder, name, extension, err)
}

// limited is a buffer that takes no endless text.
type limited struct{ strings.Builder }

func (l *limited) Write(p []byte) (int, error) {
	if l.Len()+len(p) > filledMax {
		return 0, errors.New("the text has no end, it seems to include itself")
	}
	return l.Builder.Write(p) //nolint:wrapcheck // it never fails
}

// capital is for a name at the start of a sentence, which can be "the user".
func capital(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	if size == 0 {
		return s
	}
	return string(unicode.ToUpper(r)) + s[size:]
}

func oneLine(text string) string { return strings.Join(strings.Fields(breaks.Replace(text)), " ") }

// paragraph leaves the blank lines out.
func paragraph(text string) string {
	return strings.Join(slices.DeleteFunc(splitLines(text), func(line string) bool { return strings.TrimSpace(line) == "" }), "\n")
}
