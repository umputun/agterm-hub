// Package inbox has the types of a list of what needs the user in another place, such as the PRs and issues of a forge.
//
// It has no code that reads such a place. It is what the page is given: a List of Items, the thread or the chat of an
// open one, and the numbers of a month and a year.
//
// It exists so that a list looks the same to the page, whatever place it is from. Each place has a package under this
// one that fills these types: forge and messages.
//
// Each package numbers its items by itself, so beyond it an item goes by its ID, which has the name of the package too.
package inbox

import (
	"strconv"
	"strings"
)

// ID names an item of any list, such as forge/12. Only the package of the list knows what the number stands for.
type ID string

// NewID is the id of an item by the package that lists it and the number the item has there.
func NewID(list string, number int64) ID { return ID(list + "/" + strconv.FormatInt(number, 10)) }

// Split gives the package and the number, "" and 0 for a text that is no id.
func (id ID) Split() (list string, number int64) {
	list, text, _ := strings.Cut(string(id), "/")
	number, err := strconv.ParseInt(text, 10, 64)
	if err != nil || list == "" || number <= 0 || NewID(list, number) != id {
		return "", 0
	}
	return list, number
}

// Begin is what a task about an item starts with. No word of a stranger is in it, since the supervisor and other sessions
// read the title.
type Begin struct {
	Title    string // of a task the user typed nothing for
	About    string // the item in short, such as “app PR 5”
	Text     string // the name of the replaceable text it starts with
	Typed    string // the one that goes with words of the user
	NoFolder string // why no task can start while the folder is not known, for the user
}

// Labels is what the page calls a list and its items. It knows no list by name, so a new one needs no change there.
type Labels struct {
	ID      string `json:"id"`      // of its tab, lowercase letters alone
	Name    string `json:"name"`    // GitHub
	Short   string `json:"short"`   // GH, for a narrow window
	Setting string `json:"setting"` // the title of the setting with its judge
	Opens   string `json:"opens"`   // the button that leads to an item in its own place: Open on GitHub
	Start   string `json:"start"`   // the button that starts a task: Review
	Work    string `json:"work"`    // what is started then, for a menu: review
	Thing   string `json:"thing"`   // what Watched counts: project
	Item    string `json:"item"`    // what one of its items is called: ticket
	Kinds   bool   `json:"kinds"`   // its items are of several kinds
	Places  bool   `json:"places"`  // the user can say which project an item belongs to
}

// List is one list as the page shows it, such as that of GitHub.
type List struct {
	Labels
	Checked  float64  `json:"checked"` // when the last check that worked began, 0 for none yet
	Error    string   `json:"error"`
	Watched  int      `json:"watched"` // how many are read, see Labels.Thing
	Tried    float64  `json:"tried,omitempty"`
	Month    *Month   `json:"month"` // nil until it was counted
	Unread   []Unread `json:"unread"`
	Rows     []Item   `json:"rows"` // the newest first
	Checking bool     `json:"checking"`
	Opened   bool     `json:"opened"` // nothing is checked before
	Judge    string   `json:"judge"`  // for the user, with that of private repos where it is another one
}

// Unread is a repo or a chat that could not be read, and why.
type Unread struct {
	Repo  string `json:"repo" db:"repo"`
	Error string `json:"error" db:"error"`
}

// Item is a PR, an issue, a discussion or a request from a chat in the list. Strangers wrote its title and author, and the reason is about their words.
type Item struct {
	ID      ID      `json:"id" db:"-"`
	Row     int64   `json:"-" db:"id"` // its number in the package of the list
	Begin   Begin   `json:"-" db:"-"`
	About   string  `json:"about" db:"-"` // what it is called, such as “PR 5”
	Tag     string  `json:"tag" db:"-"`   // the same in short, beside its repo: “#5”
	Kind    string  `json:"kind" db:"kind"`
	Number  int     `json:"number" db:"number"`
	Title   string  `json:"title" db:"title"`
	Author  string  `json:"author" db:"author"`
	Reason  string  `json:"reason" db:"reason"`
	URL     string  `json:"url" db:"url"`
	Repo    string  `json:"repo" db:"repo"`
	Host    string  `json:"-" db:"host"`
	Cwd     string  `json:"cwd" db:"cwd"` // the checkout, "" when none is known
	Action  string  `json:"action" db:"action"`
	Owes    string  `json:"owes" db:"owes"`
	At      float64 `json:"at" db:"at"`
	Changed string  `json:"changed" db:"changed"` // the version, which hiding and seeing it name
	New     bool    `json:"new" db:"new"`
	Pressed bool    `json:"pressed"` // always false: hiding an item takes effect at once
	Section string  `json:"section" db:"section"`
	Refused string  `json:"refused"` // always empty, for the same reason
	Ref     string  `json:"ref"`
	Task    int64   `json:"task"`
}

// Details is what the open item shows beside its row.
type Details struct {
	ID       ID       `json:"id"`
	Changed  string   `json:"changed"`
	URL      string   `json:"url"`
	More     string   `json:"more"`
	Thread   *Thread  `json:"thread"`
	Talk     *Talk    `json:"talk"`     // in place of Thread for what came from a chat
	Pictures []string `json:"pictures"` // the addresses in the thread that Picture has a copy of
}

// Thread is all that was said on an item.
type Thread struct {
	Opening    Post        `json:"opening"`
	Events     []Event     `json:"events"`
	References []Reference `json:"references,omitzero"` // what the user's other issues say about this one, at GitLab alone
	Truncated  bool        `json:"truncated"`           // its start is missing
}

// Post is the text an item was opened with.
type Post struct {
	Author   string `json:"author"`
	At       string `json:"at"`
	Body     string `json:"body"`
	IsViewer bool   `json:"isViewer"`
}

// Event is one entry of a thread: something said, or a push, a review, a label.
type Event struct {
	Kind     string `json:"kind"`
	Author   string `json:"author"`
	At       string `json:"at"`
	Body     string `json:"body"`
	URL      string `json:"url"`
	IsViewer bool   `json:"isViewer"`
}

// Reference is an entry of another issue that names this one.
type Reference struct {
	Source   string `json:"source"`
	URL      string `json:"url"`
	At       string `json:"at"`
	Author   string `json:"author"`
	Body     string `json:"body"`
	IsViewer bool   `json:"isViewer"`
}

// Talk is the part of a chat around a request.
type Talk struct {
	Title     string  `json:"title"` // of the request, as the judge calls it
	Chat      string  `json:"chat"`
	Kind      string  `json:"kind"`      // direct, group or channel
	Checked   float64 `json:"checked"`   // when the chat was last read
	Posts     []Said  `json:"posts"`     // the oldest first
	Truncated bool    `json:"truncated"` // some between the request and the newest ones are missing
}

// Said is one message of a chat.
type Said struct {
	ID     string   `json:"id"`
	Thread string   `json:"thread"` // the message it answers, which can be missing here
	Author string   `json:"author"`
	Text   string   `json:"text"`
	URL    string   `json:"url"`
	Files  []string `json:"files"` // their names
	At     float64  `json:"at"`
	Mine   bool     `json:"mine"` // the user wrote it
	Own    bool     `json:"own"`  // it belongs to the request
}

// Month is what happened at a forge in the last 30 days, and the merges of a year. It has numbers, dates and the names
// of repos and tags, and no word of a stranger.
type Month struct {
	Days   []float64 `json:"days"`   // the start of each day
	Merged [][]int   `json:"merged"` // for each day; at GitHub the user's own, those of others and those of bots
	Year   *Year     `json:"year"`
	Closed int       `json:"closed"`
	Opened int       `json:"opened"`
	*GitHubMonth
	*GitLabMonth
}

// Year is how much was done on each day of a year.
type Year struct {
	First string   `json:"first"` // the first day, a Sunday
	Done  []int    `json:"done"`  // for each day from it to today
	Start float64  `json:"start"` // when the first day began here
	Repos []string `json:"repos"` // what was counted
}

// GitHubMonth is what only the month of GitHub has.
type GitHubMonth struct {
	People   int       `json:"people"`
	Releases []Release `json:"releases"`
	Failed   []Failed  `json:"failed"`
}

// GitLabMonth is what only the month of GitLab has.
type GitLabMonth struct {
	Open int `json:"open"` // the user's open merge requests
}

// Release is a repo with commits that are in no release yet.
type Release struct {
	Repo    string  `json:"repo"`
	Cwd     string  `json:"cwd"`
	Commits int     `json:"commits"`
	Tag     string  `json:"tag"`
	At      float64 `json:"at"`
	URL     string  `json:"url"`
}

// Failed is a repo with a failed build on its main branch.
type Failed struct {
	Repo string `json:"repo"`
	Cwd  string `json:"cwd"`
	URL  string `json:"url"`
}
