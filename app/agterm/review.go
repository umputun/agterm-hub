package agterm

import (
	"context"
	"encoding/json"
)

// states of a review
const (
	ReviewOpen      = "open"
	ReviewSubmitted = "submitted"
	ReviewCancelled = "cancelled" //nolint:misspell // agterm's word
)

// agterm counts the end of a review from 2001
const appleEpoch = 978307200

// Review is a review as agterm keeps it: its cards and draft while it is open, its answer once it has ended.
type Review struct {
	ID        string  `json:"id"`
	State     string  `json:"state"`
	Kind      string  `json:"kind"` // document, diff or html
	Title     string  `json:"title"`
	Path      string  `json:"path"`
	Tag       string  `json:"tag"`
	Revision  int64   `json:"revision"` // grows with each change, by any number
	Cards     []Card  `json:"cards"`
	Draft     Draft   `json:"draft"`
	ShownOver string  `json:"shownOver"` // the other session it lies over
	Later     float64 `json:"later"`     // when the user put it aside, 0 when he did not
	Unsaved   bool    `json:"unsaved"`
	Content   string  `json:"content"` // only when asked for
	Pictures  bool    `json:"pictures"`
	Answer    Answer  `json:"answer"`
}

// Card is a question or a remark the agent pinned to a place of the text.
type Card struct {
	ID      string   `json:"id"`
	Kind    string   `json:"kind"` // question, remark or change
	Text    string   `json:"text"`
	Anchor  Anchor   `json:"anchor"`
	Multi   bool     `json:"multi"`
	Options []Option `json:"options"`
}

// Option is a likely answer of a card.
type Option struct {
	Label       string `json:"label"`
	Description string `json:"description"`
	Recommended bool   `json:"recommended"`
	Checked     bool   `json:"checked"`
}

// Anchor is a place in the text under review. Without lines it is the whole file.
type Anchor struct {
	Path  string `json:"path"` // the file in a diff
	Side  string `json:"side"` // old or new, for lines in a diff
	Lines *Lines `json:"lines"`
}

// Lines are lines of the source, from 1, the last one included.
type Lines struct {
	First int `json:"first"`
	Last  int `json:"last"`
}

// Draft is what the user has on an open review so far.
type Draft struct {
	Revision int64            `json:"revision"`
	Notes    []Note           `json:"notes"`
	Replies  map[string]Reply `json:"replies"` // by card
}

// Note is a remark of the user on a place of the text.
type Note struct {
	Anchor Anchor `json:"anchor"`
	Text   string `json:"text"`
}

// Reply is what a card holds.
type Reply struct {
	Picks  []string `json:"picks"`
	Text   string   `json:"text"`
	None   bool     `json:"none"`   // every option was turned down
	Seeded bool     `json:"seeded"` // the options that came checked, which nobody has touched
}

// Answer is what a review came back with.
type Answer struct {
	Outcome string        `json:"outcome"`
	By      string        `json:"by"` // user for a screen, control for a command. Any program can say so
	EndedAt float64       `json:"endedAt"`
	Records string        `json:"records"` // the notes as text
	Notes   []AnswerNote  `json:"notes"`
	Replies []AnswerReply `json:"replies"`
}

// AnswerNote is a note of an ended review. Its lines are "4" or "4-6", "" for the whole file.
type AnswerNote struct {
	Path  string `json:"path"`
	Side  string `json:"side"`
	Lines string `json:"lines"`
	Text  string `json:"text"`
}

// AnswerReply is the answer to a card of an ended review.
type AnswerReply struct {
	ID       string   `json:"id"`
	Picks    []string `json:"picks"`
	Text     string   `json:"text"`
	None     bool     `json:"none"`
	Deferred bool     `json:"deferred"` // the user left it open and said why in a note
}

// UnmarshalJSON gives the end in seconds since 1970, as every other time.
func (a *Answer) UnmarshalJSON(b []byte) error {
	type plain Answer
	if err := json.Unmarshal(b, (*plain)(a)); err != nil {
		return err //nolint:wrapcheck // json adds the place itself
	}
	if a.EndedAt != 0 {
		a.EndedAt += appleEpoch
	}
	return nil
}

// Answers are answers to cards of a review as it was at a revision. agterm takes all of them or none, and none once
// anything changed there since.
type Answers struct {
	Revision int64               `json:"revision"`
	Cards    map[string]CardPick `json:"cards"`
}

// CardPick takes the place of what a card holds, an empty one takes that back.
type CardPick struct {
	Picks []string `json:"picks,omitempty"`
	Text  string   `json:"text,omitempty"`
	None  bool     `json:"none,omitempty"`
}

type reviewArgs struct {
	ID      string   `json:"id"`
	Content bool     `json:"content,omitempty"`
	Answers *Answers `json:"answers,omitempty"`
}

// Review reads a review, with content the text under review too, which is there only while it is open.
func (c *Client) Review(ctx context.Context, id string, content bool) (Review, error) {
	return c.review(ctx, "review.show", "", reviewArgs{ID: id, Content: content})
}

// AnswerReview puts answers on the cards of a review.
func (c *Client) AnswerReview(ctx context.Context, id string, answers Answers) (Review, error) {
	return c.review(ctx, "review.answer", "", reviewArgs{ID: id, Answers: answers.whole()})
}

// SubmitReview puts answers on the cards of a review and submits it with what it has already, in one step.
func (c *Client) SubmitReview(ctx context.Context, id string, answers Answers) (Review, error) {
	return c.review(ctx, "review.submit", "", reviewArgs{ID: id, Answers: answers.whole()})
}

// MoveReview shows a review over another session of its window, which takes the mark of later off it. Its own session
// brings it home.
func (c *Client) MoveReview(ctx context.Context, id, session string) (Review, error) {
	if session == "" {
		return Review{}, &RefusedError{Cmd: "review.move", Text: "no session was named"}
	}
	return c.review(ctx, "review.move", session, reviewArgs{ID: id})
}

// PutReviewAside marks a review as one for later and sends it home. Its agent is not told.
func (c *Client) PutReviewAside(ctx context.Context, id string) (Review, error) {
	return c.review(ctx, "review.later", "", reviewArgs{ID: id})
}

func (c *Client) review(ctx context.Context, cmd, target string, a reviewArgs) (Review, error) {
	res, err := ask[struct {
		Review *Review `json:"review"`
	}](ctx, c, request{Cmd: cmd, Target: target, Args: args{Review: &a}})
	if err != nil {
		return Review{}, err
	}
	if res.Review == nil {
		return Review{}, &UnknownError{Cmd: cmd, Err: errBroken}
	}
	return *res.Review, nil
}

// whole has no missing list of cards, which agterm takes for a broken command.
func (a Answers) whole() *Answers {
	if a.Cards == nil {
		a.Cards = map[string]CardPick{}
	}
	return &a
}
