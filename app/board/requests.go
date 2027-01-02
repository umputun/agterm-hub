package board

// StateQuery is what of the state a page wants beside what every page gets.
type StateQuery struct {
	Chat  int64  // the open chat, whose lines come along
	Find  string // words to look for in the chats
	Whole int64  // the chat whose lines are all wanted
	Every bool   // the completed tasks of all days
	Task  int64  // the open task, whose row comes also when it is an older one
}

// Linked is a PR, an issue or a discussion at GitHub a link on the page leads to.
type Linked struct {
	Repo   string `json:"repo"` // owner/name
	Kind   string `json:"kind"` // as in the address
	Number int    `json:"number"`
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
