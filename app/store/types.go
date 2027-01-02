package store

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// authors of a line
const (
	AuthorUser       = "user"
	AuthorSupervisor = "supervisor"
	AuthorSession    = "session"
	AuthorServer     = "server"
	AuthorProgram    = "program" // of a text that came through ctl, which is never the user's
)

// views a line stands in
const (
	ViewTasks     = "tasks"
	ViewAttention = "attention"
	ViewChat      = "chat"
	ViewAsked     = "asked" // a question typed in Tasks that became a chat with its answer
)

// kinds of a line
const (
	KindText      = "text"
	KindStage     = "stage"
	KindStep      = "step" // a step of the plan that got done, "3 of 6" as its context
	KindNeed      = "need"
	KindResult    = "result"
	KindDone      = "done"    // under a result: the task was completed, "3 steps" as its context when it had a plan
	KindRenewed   = "renewed" // a completed task went on in a new session
	KindPaused    = "paused"  // context is a Reopen as JSON, reason why it could not go on
	KindContinued = "continued"
	KindSaid      = "said" // what a session said at work and the page showed
	KindAsk       = "ask"
	KindAnswer    = "answer"
	KindPilot     = "pilot"  // an answer autopilot gave
	KindTurn      = "turn"   // a turn that ended without a report
	KindLooked    = "looked" // of old records alone, and shown nowhere
	KindNote      = "note"
	KindOpen      = "open" // a question back or a refusal of the supervisor
)

// states of a line
const (
	StateOpen    = "open"
	StateSettled = "settled"
	StateFailed  = "failed"
	StateDropped = "dropped" // a text the user took back from a task it was offered to
	StateHidden  = "hidden"  // a text of the supervisor that left its place over the box
)

// stages of a task. Those a session reports come first, in the order of work
const (
	StageAnalyzing    = "analyzing"
	StagePlanning     = "planning"
	StageImplementing = "implementing"
	StageReviewing    = "reviewing"
	StageFinalizing   = "finalizing"
	StageWaiting      = "waiting"
	StageOpening      = "opening"
	StageMoved        = "moved"  // another session took it over
	StageHalted       = "halted" // the user stopped or removed it at work; it keeps its session
	StagePaused       = "paused"
	StageStopped      = "stopped" // no session could be opened for it
)

// Stages are the five stages of work, in order.
var Stages = []string{StageAnalyzing, StagePlanning, StageImplementing, StageReviewing, StageFinalizing}

// kinds of a message on its way to a session
const (
	MailUser    = "user"
	MailForward = "forward"
	MailJob     = "job"
	MailAsk     = "ask"
	MailNotice  = "notice"
	MailPilot   = "pilot"
	MailTell    = "tell" // what the session of another task wrote to it
	MailProgram = "program"
	MailNews    = "news" // that others wrote on the item of the task
)

// Hub is the session of one agterm window that has the page.
type Hub struct {
	Window   string `db:"window"`
	Machine  string `db:"machine"`
	Socket   string `db:"socket"`
	Session  string `db:"session"`
	Pane     string `db:"pane"`
	Launcher string `db:"launcher"`
	URL      string `db:"url"`
	Agent    string `db:"agent"` // the name of the one that supervises
}

// Task is work the user gave, or a session that was added to follow it.
type Task struct {
	ID           int64   `db:"id"`
	Window       string  `db:"window"`
	Machine      string  `db:"machine"`
	Session      string  `db:"session"`      // "" until its session exists and while it is paused
	Pane         string  `db:"pane"`         // id of the pane
	Conversation string  `db:"conversation"` // "" until that of its agent is known, also after a pause
	Agent        string  `db:"agent"`        // the name of the one that works on it, which alone can go on with its conversation
	Project      string  `db:"project"`
	Title        string  `db:"title"`
	Reply        string  `db:"reply"`
	Opened       bool    `db:"opened"` // the hub opened its session, and closes it
	Parent       string  `db:"parent"`
	Created      float64 `db:"created"`
	Assignment   *string `db:"assignment"` // the entry and the part of it that the task came from
	Stage        string  `db:"stage"`
	Line         string  `db:"line"`
	Steps        string  `db:"steps"`  // JSON of Steps, "" for none
	Need         int64   `db:"need"`   // line of the question that waits for the user
	Asked        int64   `db:"asked"`  // line of the last question, answered or not
	Result       int64   `db:"result"` // line of the result
	Seen         int64   `db:"seen"`   // newest line the user has read
	Archived     float64 `db:"archived"`
	Reported     float64 `db:"reported"` // when its session last said where it stands
	Source       string  `db:"source"`   // who added a session that was already there, "" for work given on the page
	Quiet        bool    `db:"quiet"`    // an added one that has not needed the user yet
	Pace         string  `db:"pace"`     // JSON of Pace, "" for none
	PRs          string  `db:"prs"`      // addresses of the PRs its sessions wrote to, a space between them
	Idle         float64 `db:"idle"`     // seconds that do not count as its time, without those since IdleSince
	IdleSince    float64 `db:"idle_since"`
	Pilot        int     `db:"pilot"`  // 1 answers by itself, -1 asks the user, 0 follows the switch of the window
	Origin       string  `db:"origin"` // the source it was added with, which stays when it goes on in a session of the hub
	Item         string  `db:"item"`   // the id of the item it was started from, "" for none
	// ItemVersion is that of the item at the start or in the last news the session got, "" for one whose news it is not told of
	ItemVersion string `db:"item_version"`
	Flew        int    `db:"flew"` // 1 was on autopilot at some time, 0 never was, -1 nobody can tell
}

// Steps is the plan of a task.
type Steps struct {
	Done  int      `json:"done"`
	Items []string `json:"items"`
}

// Entry is one line of the log: everything said, reported or asked.
type Entry struct {
	ID      int64   `db:"id"`
	Window  string  `db:"window"`
	Machine string  `db:"machine"`
	View    string  `db:"view"`
	Task    int64   `db:"task"`
	Author  string  `db:"author"`
	Kind    string  `db:"kind"`
	Text    string  `db:"text"`
	ReplyTo int64   `db:"reply_to"`
	State   string  `db:"state"`
	Reason  string  `db:"reason"`
	Context string  `db:"context"`
	Created float64 `db:"created"`
	Chat    int64   `db:"chat"`
	Pilot   int     `db:"pilot"` // what the tasks made from a text of the user get
}

// About is what an answer of autopilot was for.
type About struct {
	ID    string `json:"id"`
	Asked string `json:"asked"`
}

// About is the question an answer of autopilot was for, empty for any other line.
func (e Entry) About() About {
	var res About
	if e.Kind == KindPilot {
		_ = json.Unmarshal([]byte(e.Context), &res)
	}
	return res
}

// Choices are the likely answers of a question, none for any other line.
func (e Entry) Choices() []string {
	res := []string{}
	if e.Kind == KindNeed && strings.HasPrefix(e.Context, "[") {
		_ = json.Unmarshal([]byte(e.Context), &res)
	}
	return res
}

// WithChoices is a question in words alone, for a text that joins it with another one.
func (e Entry) WithChoices() string {
	lines := append([]string{e.Text}, e.Choices()...)
	return strings.Join(lines, "\n- ")
}

// Reopen is how the conversation of a paused task is opened again.
type Reopen struct {
	Conversation string `json:"conversation"`
	Launcher     string `json:"launcher"`
	Peer         string `json:"peer"` // launcher of the agent beside it, "" for none
	Cwd          string `json:"cwd"`
}

// Draft is the unsent text of one box, with its task as that was when the text was begun.
type Draft struct {
	Window       string `db:"window" json:"window"`
	View         string `db:"view" json:"view"`
	Text         string `db:"text" json:"text"`
	Task         int64  `db:"task" json:"task"` // 0 in the box for new work
	Conversation string `db:"conversation" json:"conversation"`
	Need         int64  `db:"need" json:"need"` // Asked of the task at that time
	Picked       bool   `db:"-" json:"picked"`  // a likely answer sent as it was offered, never kept
	Chat         int64  `db:"chat" json:"chat"`
	Item         string `db:"item" json:"item"` // the id of an item in the view attention, "" for the box over the list
	Pilot        int    `db:"-" json:"pilot"`   // the choice for autopilot that goes with the text
}

// Approval is a draft whose submit went out from the hub.
type Approval struct {
	Review   string  `db:"review"`
	State    string  `db:"state"` // asked, approved or unknown
	Revision int64   `db:"revision"`
	By       string  `db:"by"` // user or autopilot
	At       float64 `db:"at"`
}

// Place is where the user was on the page.
type Place struct {
	Window      string  `db:"window" json:"window"`
	View        string  `db:"view" json:"view"`
	Task        int64   `db:"task" json:"task"`
	Chat        int64   `db:"chat" json:"chat"`
	Sorted      bool    `db:"sorted" json:"sorted"`
	TasksSorted Order   `db:"tasks_sorted" json:"tasks_sorted"`
	FullNames   bool    `db:"full_names" json:"full_names"`
	SortedLists Names   `db:"sorted_lists" json:"sorted_lists"` // the lists of items that stand by project
	Split       float64 `db:"split" json:"split"`
}

// Order is how the list of tasks stands.
type Order int

// The orders of the list of tasks. The first two were a bool in the record once, so their numbers stay.
const (
	ByNumber Order = iota
	ByProject
	ByStatus
)

// Names are names in one column.
type Names []string

// Scan reads them from their column.
func (n *Names) Scan(from any) error {
	text, ok := from.(string)
	if !ok {
		return fmt.Errorf("names of the type %T", from)
	}
	res := Names{}
	if err := json.Unmarshal([]byte(text), &res); err != nil {
		return fmt.Errorf("read names: %w", err)
	}
	*n = res
	return nil
}

// Value is their text in the column.
func (n Names) Value() (driver.Value, error) {
	text, err := json.Marshal(append([]string{}, n...))
	if err != nil {
		return nil, fmt.Errorf("write names: %w", err)
	}
	return string(text), nil
}

// NewPlace is the place in a window where the page was never open.
func NewPlace(window string) Place {
	return Place{Window: window, View: ViewTasks, TasksSorted: ByProject, FullNames: true, SortedLists: Names{}, Split: 0.5}
}

// Message is one text for the agent in one pane.
type Message struct {
	ID           string   `db:"id"`
	Machine      string   `db:"machine"`
	Task         *int64   `db:"task"`
	Kind         string   `db:"kind"`
	Text         string   `db:"text"`
	Session      string   `db:"session"`
	Pane         string   `db:"pane"`
	Conversation string   `db:"conversation"`
	Created      float64  `db:"created"`
	Delivered    *float64 `db:"delivered"`
	Routes       *int64   `db:"routes"` // for a notice: the task of the companion it is about
	Brief        string   `db:"brief"`  // instructions that go with it, for a notice its short form
	About        string   `db:"-"`      // what its text is about, which its line keeps and only Claim fills in
	Log          int64    `db:"log"`
	Need         int64    `db:"need"` // the last question the task had asked when the text was begun, 0 for a forwarded one
	// Out tells whether its session may have it, which a round of the board decides. See LetOut
	Out bool `db:"out"`
	// Version is that of the item in MailNews, which the task has known since its session got it
	Version string `db:"version"`
}

// Chat is a talk of the user with the supervisor.
type Chat struct {
	ID      int64  `db:"id"`
	Window  string `db:"window"`
	Cleared bool   `db:"cleared"`
	Seen    int64  `db:"seen"`
	Agent   string `db:"agent"` // the supervisor's conversation and the id of the subagent that answers there
}

// RefusedError is a write that does not fit the record as it is now. Its text says why, in words for the user.
type RefusedError string

func (r RefusedError) Error() string { return string(r) }

// ErrNotListed is a task that is not in the window or that the user removed.
const ErrNotListed = RefusedError("That task is not in the list any more")

// Refuse is a RefusedError with its words put together.
func Refuse(format string, args ...any) error { return RefusedError(fmt.Sprintf(format, args...)) }

// IsRefused tells whether an error says to the user why something cannot be.
func IsRefused(err error) bool {
	var refused RefusedError
	return errors.As(err, &refused)
}

// IgnoreLate takes a write that came too late for no failure: what it was about is gone or went on meanwhile.
func IgnoreLate(err error) error {
	if err == nil || errors.Is(err, ErrNotFound) || IsRefused(err) {
		return nil
	}
	return fmt.Errorf("write the record: %w", err)
}

// IgnoreMissing takes what is not in the record for no failure.
func IgnoreMissing(err error) error {
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return fmt.Errorf("read the record: %w", err)
}

// ForUser passes on what the record refused in words for the user as it is.
func ForUser(err error) error {
	if err == nil || IsRefused(err) {
		return err
	}
	return fmt.Errorf("record the text: %w", err)
}

// IsStage tells whether a word is one of the five stages of work.
func IsStage(s string) bool { return slices.Contains(Stages, s) }
