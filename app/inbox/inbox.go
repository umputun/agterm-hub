// Package inbox has the types of a list of what needs the user in another place, such as the PRs and issues of a forge.
//
// It has no code that reads such a place. It is what the page is given: a List of Items, the thread of an open one, and
// the numbers of a month and a year.
//
// It exists so that the page and the board know only these types. Each place has a package under this one that fills
// them, now only forge, and another place can show its list in the same way.
package inbox

// List is one forge as the page shows it.
type List struct {
	Forge    string   `json:"forge"`
	Checked  float64  `json:"checked"` // when the last check that worked began, 0 for none yet
	Error    string   `json:"error"`
	Watched  int      `json:"watched"` // how many repos are read, at GitLab hosts
	Tried    float64  `json:"tried,omitempty"`
	Month    *Month   `json:"month"` // nil until it was counted
	Unread   []Unread `json:"unread"`
	Rows     []Item   `json:"rows"` // the newest first
	Checking bool     `json:"checking"`
	Opened   bool     `json:"opened"` // nothing is checked before
	Judge    string   `json:"judge"`  // for the user, with that of private repos where it is another one
}

// Unread is a repo that could not be read, and why.
type Unread struct {
	Repo  string `json:"repo" db:"repo"`
	Error string `json:"error" db:"error"`
}

// Item is a PR, an issue or a discussion in the list. Strangers wrote its title and author, and the reason is about their words.
type Item struct {
	ID      int64   `json:"id" db:"id"`
	Review  bool    `json:"-"` // it asks the user for a review, else for work on it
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
	ID       int64    `json:"id"`
	Changed  string   `json:"changed"`
	URL      string   `json:"url"`
	More     string   `json:"more"`
	Thread   *Thread  `json:"thread"`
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
