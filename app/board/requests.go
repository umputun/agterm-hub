package board

import (
	"github.com/umputun/agterm-hub/app/store"
)

// StateQuery is what of the state a page wants beside what every page gets.
type StateQuery struct {
	Chat  int64  // the open chat, whose lines come along
	Find  string // words to look for in the chats
	Whole int64  // the chat whose lines are all wanted
	Every bool   // the completed tasks of all days
	Task  int64  // the open task, whose row comes also when it is an older one
}

// Send is a text the user sends from a box.
type Send struct {
	store.Draft
	After    int64 `json:"after"`    // the result of moved work the text goes on from
	Separate bool  `json:"separate"` // a new task, whatever is open
}

// Stop is a task to end, as its row was when the user chose to.
type Stop struct {
	Task         int64  `json:"task"`
	Session      string `json:"session"`
	Conversation string `json:"conversation"`
	Parent       string `json:"parent"`
}

// Done is a completed task to file, with the result its row showed.
type Done struct {
	Task   int64 `json:"task"`
	Result int64 `json:"result"`
}

// Answer is an answer to a dialog. Picks are those of a question dialog, else Choice is the option of a permission.
type Answer struct {
	Task   int64  `json:"task"`
	Key    string `json:"key"` // the prompt the user saw
	Picks  []Pick `json:"picks"`
	Choice *int   `json:"choice"`
}

// Pick is the answer to one question of a dialog: places of options from 0, or words of the user's own.
type Pick struct {
	Choices []int  `json:"choices"`
	Text    string `json:"text"`
}

// Close is a card the user closes without an answer.
type Close struct {
	Task int64  `json:"task"`
	Need int64  `json:"need"` // the reported question, 0 for a prompt
	Key  string `json:"key"`
}

// OnReview is what the user does with a review on its card.
type OnReview struct {
	Task    int64                 `json:"task"`
	Review  string                `json:"review"`
	Answers map[string]CardAnswer `json:"answers"` // by the id of the question
	Seen    string                `json:"seen"`    // the revision the card showed
}

// CardAnswer is the answer to one question of a review.
type CardAnswer struct {
	Picks []string `json:"picks"`
	Text  string   `json:"text"`
	None  bool     `json:"none"`
}

// Linked is a PR, an issue or a discussion at GitHub a link on the page leads to.
type Linked struct {
	Repo   string `json:"repo"` // owner/name
	Kind   string `json:"kind"` // as in the address
	Number int    `json:"number"`
}

// Refusal is why one of several tasks or items was left out.
type Refusal struct {
	Task  int64  `json:"task,omitempty"`
	Item  int64  `json:"item,omitempty"`
	Error string `json:"error"`
}

// Skill is one the open task's agent can run.
type Skill struct {
	Name  string `json:"name"`
	About string `json:"about"`
}

// Picture is the content of a picture and its type.
type Picture struct {
	Data []byte
	Type string
}

// MissingError is a task that is on no list of the window.
type MissingError string

func (e MissingError) Error() string { return string(e) }
