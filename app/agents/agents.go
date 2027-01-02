// Package agents is what the hub wants of a coding agent, whichever it is: the interface Agent with its types, and the
// Registry that finds an agent by its name or by the program that runs in a pane.
//
// Each agent is a package of its own under this one. How it is started, where it keeps its conversations
// and how a message gets to it is known only there.
package agents

import "context"

//go:generate moq -out mocks/agent.go -pkg mocks -skip-ensure -fmt goimports . Agent
//go:generate moq -out mocks/terminal.go -pkg mocks -skip-ensure -fmt goimports . Terminal

// Agent is a coding agent that works on tasks and supervises them. A conversation is named by the id the agent gave it,
// a pane by its id in agterm, and a launcher is the line for a shell that starts the agent. It is safe for concurrent use.
type Agent interface {
	identity
	prompter
	starter
	history
	live
}

// identity tells an agent from the others.
type identity interface {
	// Name is what the record and the settings call it, such as claude.
	Name() string
	// Runs tells whether a process is this agent, by its arguments with the program first. None are a shell alone.
	Runs(args []string) bool
	// Interactive tells whether a command that says it came from this entrypoint is from an agent that somebody can see at
	// work, and not from one that runs without a terminal.
	Interactive(entrypoint string) bool
}

// prompter says what only this agent has to know, beside the texts that all of them read.
type prompter interface {
	// AddPrompt stands at the end of what an agent reads for a role, "" for nothing.
	AddPrompt(role Role) string
	// SkillUse tells whether a text calls a skill in the way of this agent, and how it runs one, "" when it knows that.
	SkillUse(text string) (how string, calls bool)
}

// Role is what an agent works as.
type Role int

// roles of an agent
const (
	Working     Role = iota // on a task
	Supervising             // the tasks of a window
	Chatting                // as the subagent of a supervisor that answers in one chat
)

// starter starts an agent, for new work or to go on with a conversation.
type starter interface {
	// Command is the line for a shell that starts the agent.
	Command(l Launch) string
	// Launcher is what starts new work beside the process of a pane, by its arguments, none for no process. limits is asked
	// only when it can change the choice, and nil without any.
	Launcher(ctx context.Context, args []string, limits func(ctx context.Context) (Limits, error)) (string, error)
	// Again is the command that starts anew what runs in a pane with these arguments, "" when that is not this agent. It
	// begins a new conversation, and the one in the pane only helps to tell which command it was.
	Again(pane string, args []string) string
	// Instead is where new work goes for each account that is full, by their names.
	Instead(l Limits) map[string]string
	// Supervisor is how to start one that supervises, with its instructions. had is the launcher of the one before.
	Supervisor(had string, b Brief) (Supervisor, error)
	// Readiness is how far an agent that was just started has come, by its terminal.
	Readiness(ctx context.Context, t Terminal) (Readiness, error)
	// AsksTrust tells whether the text of a screen is its question whether to trust its folder.
	AsksTrust(text string) bool
}

// history is what the conversations of an agent say.
type history interface {
	// Turn is the last turn of a conversation, an empty one before the first. typed is for when it matters what the user
	// wrote last, which can take a longer look back.
	Turn(conversation string, typed bool) (Turn, error)
	// SubagentSeen is when a subagent of a conversation last did something, in seconds since 1970, 0 when nobody knows.
	SubagentSeen(conversation, subagent string) float64
	// Skills are those of the first of these conversations that has any. When none has, those of the conversation before
	// the last one count.
	Skills(conversations ...string) ([]Skill, error)
	// Facts are how the work in the spans went, false when these conversations have nothing from then.
	Facts(ctx context.Context, conversations []string, spans []Span) (Facts, bool, error)
	// Record is a file with all of a conversation, for another agent to search, "" when it is gone.
	Record(conversation string) string
	// Launchers are those that can go on with a conversation later, none when that is not possible.
	Launchers(conversation string) []string
	// Folder is the one a conversation was in last, "" when it names none.
	Folder(conversation string) (string, error)
}

// live is what the running agents say, and the way a message or an answer gets to one. Which message goes out, and when
// it is tried again, is for the hub to decide.
type live interface {
	// Conversation is the one in a pane, "" while none is known.
	Conversation(pane string) string
	// Listens tells whether a pane that was just started takes its first message.
	Listens(pane string) bool
	// Takes tells whether something will read the mail of a pane, whose last turn this is, also while that runs.
	Takes(pane string, turn Turn) bool
	// CutOff tells whether only a turn that was cut off holds back a text the user typed after that.
	CutOff(pane string, turn Turn, typed float64) bool
	// Notify says that a message is in the record for a pane, which delivers nothing yet. wake is for words of the user
	// after a turn that CutOff found to be cut off. A turn that began since is left alone.
	Notify(pane string, wake bool)
	// Pending is the question of a conversation that waits for an answer from here, and Answer gives it, with one answer for
	// each of its questions. That returns ErrNotHeld when the session does not get it. Drop lets go of one that is over.
	Pending(conversation string) (Pending, bool)
	Answer(id string, answers []Answer) error
	Drop(id string)
	// Permissions are the commands that wait for one in a conversation, the newest first.
	Permissions(conversation string) []Permission
	// Prompted is when the agent of a conversation last asked for a permission itself, 0 when that is not known or a subagent
	// can ask.
	Prompted(conversation string) float64
	// Status is what the agent in the left pane of a session does: active, blocked, completed or idle, "" while nobody knows.
	Status(session string) string
}

// Launch is what an agent is started for.
type Launch struct {
	Launcher       string // the command of the settings, which can have arguments
	ConversationID string // the one to go on with, "" for a new one
}

// Limits is how much of its week each account has used.
type Limits struct {
	Used map[string]float64 // percent by the name of the account, none for one that nobody knows of
	Full float64            // the percent from which an account counts as full
}

// Brief is what a supervisor is told.
type Brief struct {
	Rules string
	Chats string // for the subagents that answer in the chats
}

// Supervisor is how a supervisor is started. Two that are equal need no new start.
type Supervisor struct {
	Command string            `json:"command"`
	Files   map[string]string `json:"files"` // the texts it finds in its folder, by their path there with slashes
}

// Terminal is the pane an agent runs in.
type Terminal interface {
	Text(ctx context.Context) (string, error)
	Caret(ctx context.Context) (column int, err error)
}

// Readiness is how far an agent has come after its start.
type Readiness int

// steps of a start
const (
	Starting  Readiness = iota
	AsksTrust           // it asks the user whether to trust its folder
	Ready               // its input box is empty and takes a text
)

// Permission is a shell command that waits for one.
type Permission struct {
	ID     string // another one for each request
	Text   string
	Folder string
	At     float64 // when the agent asked
}

// Skill is one a session can run.
type Skill struct {
	Name  string `json:"name"`
	About string `json:"about"`
}

// Span is a time a task was worked on, in seconds since 1970, both ends included.
type Span struct{ Since, Until float64 }

// Facts are how the work on a task went. Lists are in the order things came.
type Facts struct {
	Answered []string // ids of the dialogs and of the review pages the user answered, sorted
	Rounds   int      // review rounds, one started again counts once
	PRs      []string // links of those its sessions opened or wrote to
	Models   []string
	Efforts  []string
	Accounts []string // names of the commands its conversations ran with
	Tokens   int      // that the agent wrote
}
