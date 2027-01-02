// Package screen reads the dialogs of Claude Code, codex and agy from the text of a terminal, makes the card the page
// shows for them, and answers them with keys.
//
// A key goes out only while the pane shows what the user saw, and never into a text field.
package screen

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

//go:generate moq -out mocks/terminal.go -pkg mocks -skip-ensure -fmt goimports . Terminal
//go:generate moq -out mocks/turns.go -pkg mocks -skip-ensure -fmt goimports . Turns

// Terminal reads and types into the panes of the sessions.
type Terminal interface {
	// Text is what is on the screen of a pane, also under what covers it, without what was scrolled away.
	Text(ctx context.Context, p Pane) (string, error)
	// Tail is the last lines of a pane, wherever its view was scrolled to.
	Tail(ctx context.Context, p Pane, lines int) (string, error)
	// Caret is the column of the caret, from 0.
	Caret(ctx context.Context, p Pane) (int, error)
	// Type sends a text as key presses.
	Type(ctx context.Context, p Pane, keys string) error
}

// Turns reads the turn that a pane's Claude is in, or was in last, far enough back to hold its start.
type Turns interface {
	Turn(ctx context.Context, p Pane) (Turn, error)
}

// Left is the slot of the pane that a task's own Claude runs in.
const Left = "left"

// Pane is one terminal of a session.
type Pane struct {
	Window  string
	Session string
	Slot    string // left or right
	ID      string
	Agent   string // the name of the agent there that works on tasks, "" for none and for one that is not known
}

// Agent is what runs in a pane, by the name the page shows for it.
type Agent string

// The agents whose dialogs can be read.
const (
	Claude Agent = "Claude"
	Codex  Agent = "Codex"
	Agy    Agent = "agy"
)

// Named is the agent by the name that the record and the settings have for it. The dialogs of one that is none of the
// above are not read.
func Named(name string) Agent {
	for _, a := range []Agent{Claude, Codex, Agy} {
		if strings.EqualFold(string(a), name) {
			return a
		}
	}
	return Agent(name)
}

func (a Agent) claude() bool { return a == Claude }

// TurnState is how far a turn is.
type TurnState string

// States of a turn. Unknown is one whose start is too far back to be found.
const (
	Running TurnState = "running"
	Ended   TurnState = "ended"
	Stopped TurnState = "stopped" // by Esc, a closed dialog or an error
	Unknown TurnState = "unknown"
)

// Turn is what a conversation says of the current or last turn.
type Turn struct {
	Conversation string // the id of the one it is from
	State        TurnState
	Ended        float64
	AskID        string // the call of the open question dialog, "" for none
	Questions    []Question
	Context      string                 // what was said before that question
	Calls        []Call                 // the other calls with no result yet
	Answered     func(call string) bool // whether a call has its result
}

// Call is a call of a tool.
type Call struct {
	ID      string
	Command string // of a shell call, "" for any other
	About   string // what a prompt about this call asks when its screen does not tell, "" for nothing
	Asks    string // the only question About belongs to, "" for any
}

// Question is one question of a dialog. Notes are the descriptions of its options, as many as those or none.
type Question struct {
	Text    string   `json:"text"`
	Header  string   `json:"-"` // its name in the bar and in the last step of the dialog
	Multi   bool     `json:"multi"`
	Options []string `json:"options"`
	Notes   []string `json:"notes"`
}

// Command is a command that waits for a permission, as a hook reported it.
type Command struct {
	ID     string // another one for each request
	Text   string
	Folder string
	At     float64 // when the hook reported it
}

// Look is a pane to look at for a task, and what is known of it.
type Look struct {
	Task  int64
	Pane  Pane
	Agent Agent // "" for a pane with none
	// Conversation is the id of the one the left pane has to run, "" for a Claude before its first turn. For the right
	// one it only tells one conversation from the next.
	Conversation string
	// Folder is where the session is: before its first turn a Claude can only be asked whether to trust that.
	Folder string
	// Covered is whether a program, a dialog of agterm or the scratch hides the pane from the user. The page over the
	// supervisor does not count.
	Covered bool
	// Commands are all that wait for a permission in this conversation, those of its agents too.
	Commands []Command
}

// Status is a pane in a round, with what its session and the round before say of it.
type Status struct {
	Look
	Turn     Turn   // without a question that is not Drawn
	Blocked  bool   // the status of the session says that this pane waits
	WentOn   bool   // its Claude has gone on since it last asked for a permission
	Works    bool   // something of the session runs, as an agent can after the turn that started it
	Reported bool   // the task has a result or a question, or this is the supervisor
	Waited   bool   // the row said in the last round that this pane waits
	Asked    string // the call of the question that the row showed in the last round
}

const (
	settle     = 500 * time.Millisecond // what a dialog takes to follow a key
	resultWait = 6 * time.Second
	replyWait  = 3 * time.Second
	replyPoll  = 300 * time.Millisecond
	pollResult = 400 * time.Millisecond
	replyMax   = 500
	contextMax = 12000
)

// Driver reads prompts and answers them. It keeps what a screen alone does not tell, such as which pane got a key.
type Driver struct {
	term   Terminal
	turns  Turns
	claims string

	mu      sync.Mutex // guards the maps, never held while a pane is read
	panes   map[string]*sync.Mutex
	pressed map[string]int        // by pane, so that a second press of one button is not for the next prompt
	blocks  map[string]time.Time  // by pane, when its prompt blocks itself
	clear   map[string]float64    // by pane, when it was last seen to ask nothing
	taken   map[string]commandUse // by the id of a command
	midway  map[string]string     // by session, the pane that got a key while its prompt can still be open
	allowed map[string]bool       // calls the user allowed
}

// commandUse is the dialog a reported command was shown for.
type commandUse struct {
	answered bool
	blocks   time.Time // zero for a dialog that does not block itself
}

// New makes a Driver. claims is a folder for the marks of answered dialogs, which may be emptied at any time: they keep
// one from being answered twice, also after a restart in the middle of an answer.
func New(term Terminal, turns Turns, claims string) *Driver {
	return &Driver{term: term, turns: turns, claims: claims, panes: map[string]*sync.Mutex{}, pressed: map[string]int{},
		blocks: map[string]time.Time{}, clear: map[string]float64{}, taken: map[string]commandUse{}, midway: map[string]string{},
		allowed: map[string]bool{}}
}

// hold keeps all other answers out of a pane until its result is called.
func (d *Driver) hold(p Pane) func() {
	d.mu.Lock()
	m := d.panes[p.ID]
	if m == nil {
		m = &sync.Mutex{}
		d.panes[p.ID] = m
	}
	d.mu.Unlock()
	m.Lock()
	return m.Unlock
}

func (d *Driver) allow(call string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.allowed[call] = true
}

// put types into a pane, whose prompt can stay open after it with no status of its session that tells so.
func (d *Driver) put(ctx context.Context, p Pane, keys string) error {
	if err := d.term.Type(ctx, p, keys); err != nil {
		return fmt.Errorf("type into the pane: %w", err)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.midway[p.Session] = p.ID
	return nil
}

// Result is how far an answer was seen to go.
type Result string

// Results of an answer. Sent is one whose session was not seen to go on yet.
const (
	Resolved Result = "resolved"
	Sent     Result = "sent"
)

// RefusedError is an answer that was not given, in words for the user.
type RefusedError struct {
	text  string
	final bool
	err   error
}

func (e *RefusedError) Error() string { return e.text }

// Unwrap is what failed below, nil for a plain refusal.
func (e *RefusedError) Unwrap() error { return e.err }

// Final is whether something may have been typed, so that the same answer must not be offered again.
func (e *RefusedError) Final() bool { return e.final }

func refuse(text string) error { return &RefusedError{text: text} }

func epoch() float64 { return float64(time.Now().UnixNano()) / float64(time.Second) }
