package review

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

// DraftTag marks a review whose submit approves its text.
const DraftTag = "draft"

// states of a review
const (
	StateOpen      = "open"
	StateSubmitted = "submitted"
)

// kinds of the text under review
const (
	kindDiff = "diff"
	kindHTML = "html"
)

const cardQuestion = "question"

// Shown is the `review` of a reply to `review.show`, or of any other command about a review.
type Shown struct {
	ID       string  `json:"id"`
	State    string  `json:"state"`
	Kind     string  `json:"kind"`
	Path     string  `json:"path"`
	Revision int64   `json:"revision"`
	Unsaved  bool    `json:"unsaved"` // it has a change that is not on disk yet
	Cards    []Card  `json:"cards"`
	Draft    *Work   `json:"draft"`    // nil once it ended
	Pictures bool    `json:"pictures"` // comes with the content
	Content  *string `json:"content"`  // nil unless it was asked for
}

// Card is what the agent pinned to a review.
type Card struct {
	ID      string   `json:"id"`
	Kind    string   `json:"kind"`
	Text    string   `json:"text"`
	Anchor  Anchor   `json:"anchor"`
	Multi   bool     `json:"multi"`
	Options []Option `json:"options"`
}

// Anchor is the place of a card, without lines for the whole file.
type Anchor struct {
	Lines *Lines `json:"lines"`
}

// Lines are the first and the last line of a place, from 1.
type Lines struct {
	First int `json:"first"`
	Last  int `json:"last"`
}

// Option is one answer a question offers.
type Option struct {
	Label       string `json:"label"`
	Description string `json:"description"`
	Recommended bool   `json:"recommended"`
	Checked     bool   `json:"checked"`
}

// Work is what the user has put on an open review so far. Both parts are there in every reply, also when empty.
type Work struct {
	Notes   []Note           `json:"notes"`
	Replies map[string]Reply `json:"replies"` // by the id of the card
}

// Note is a note of the user.
type Note struct {
	Text string `json:"text"`
}

// Reply is the answer that stands on a card. A seeded one came ticked, and nobody has touched it.
type Reply struct {
	Answer
	Seeded bool `json:"seeded"`
}

// Answer is the answer to one question, as the page gives it and agterm takes it.
type Answer struct {
	Picks []string `json:"picks"` // the labels of the options
	Text  string   `json:"text"`
	None  bool     `json:"none"` // none of the options
}

func (a Answer) given() bool { return a.None || len(a.Picks) > 0 || strings.TrimSpace(a.Text) != "" }

func (a Answer) same(b Answer) bool {
	return a.None == b.None && a.Text == b.Text && slices.Equal(a.Picks, b.Picks)
}

// Listed is an open review as agterm's tree has it under its session.
type Listed struct {
	ID        string
	Title     string
	Tag       string
	Pane      string  // the pane it covers, "" for the whole session
	Later     float64 // when the user put it aside, 0 for one he did not
	Notes     int
	ShownOver string // the session it visits, "" at home
}

// Next is the review the user is to answer next. Those he put aside come last, the newest of them at the end.
func Next(reviews []Listed) (Listed, bool) {
	if len(reviews) == 0 {
		return Listed{}, false
	}
	return slices.MinFunc(reviews, func(a, b Listed) int { return cmp.Compare(a.Later, b.Later) }), true
}

// Aside tells whether the user put it aside, so that it asks for nothing.
func (l Listed) Aside() bool { return l.Later != 0 }

// Draft tells whether a submit approves its text.
func (l Listed) Draft() bool { return l.Tag == DraftTag }

// Line is what the row of its task says.
func (l Listed) Line() string { return cmp.Or(l.Title, "A page to review") }

// Unread is the review when agterm did not give what is on it: it can only be opened.
func (l Listed) Unread() Open { return Open{Listed: l, Did: l.Notes} }

// Read is the review with what is on it now, false for one that ended since the tree was read. The text is that of
// NewText, nil when it could not be read. A reply without the parts of an open review gives Unread.
func (l Listed) Read(now Shown, text *Text) (Open, bool) {
	if now.State != "" && now.State != StateOpen {
		return Open{}, false
	}
	if now.State == "" || text == nil || now.Draft == nil || now.Draft.Notes == nil || now.Draft.Replies == nil {
		return l.Unread(), true
	}
	res := Open{
		Listed:   l,
		Text:     text,
		Noted:    len(now.Draft.Notes),
		Did:      len(now.Draft.Notes),
		replies:  now.Draft.Replies,
		revision: now.Revision,
		Touched:  now.Revision != 0 || now.Unsaved,
	}
	for _, r := range now.Draft.Replies {
		if !r.Seeded && r.given() {
			res.Did++
		}
	}
	return res, true
}

// Open is an open review with what is on it.
type Open struct {
	Listed
	Text    *Text // nil when it cannot be read here
	Noted   int   // the user's notes alone
	Did     int   // his notes and answers, without the options that came ticked
	Touched bool  // somebody did something on it, also when nothing of that is left

	replies  map[string]Reply
	revision int64
}

// Seen is the revision it was read at, as the page sends it back, "" for one that cannot be read.
func (o Open) Seen() string {
	if o.Text == nil {
		return ""
	}
	return strconv.FormatInt(o.revision, 10)
}
