package agtermtest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// states of a review. The words are agterm's.
const (
	reviewOpen      = "open"
	reviewSubmitted = "submitted"
	reviewCancelled = "cancelled" //nolint:misspell // agterm's word
)

const (
	keptReviews  = 32
	visitPercent = 95
	// agterm counts the end of a review from 2001
	appleEpoch = 978307200
)

type reviewArgs struct {
	Review struct {
		ID   string `json:"id"`
		Open *struct {
			Kind  string `json:"kind"`
			File  string `json:"file"`
			Path  string `json:"path"`
			Title string `json:"title"`
			Cards string `json:"cards"`
			Fit   bool   `json:"fit"`
			Tag   string `json:"tag"`
		} `json:"open"`
		Anchor  *Anchor        `json:"anchor"`
		Text    *string        `json:"text"`
		Answers *reviewAnswers `json:"answers"`
		Content bool           `json:"content"`
	} `json:"review"`
}

type reviewAnswers struct {
	Revision *int `json:"revision"`
	Cards    map[string]struct {
		Picks []string `json:"picks"`
		Text  string   `json:"text"`
		None  bool     `json:"none"`
	} `json:"cards"`
}

func (a *App) openReviews(s *Session) []*Review {
	var res []*Review
	for _, r := range a.reviews {
		if r.State == reviewOpen && r.Session == s.ID {
			res = append(res, r)
		}
	}
	return res
}

// visitor is the review of another session that lies over this one.
func (a *App) visitor(s *Session) *Review {
	i := slices.IndexFunc(a.reviews, func(r *Review) bool { return r.State == reviewOpen && r.ShownOver == s.ID })
	if i < 0 {
		return nil
	}
	return a.reviews[i]
}

// shownAt is the overlay that shows a review, nil while it waits for its place.
func (a *App) shownAt(r *Review) *Overlay {
	for _, s := range a.sessions {
		for i, o := range s.Overlays {
			if o.Kind == "review" && o.Source == r.ID {
				return &s.Overlays[i]
			}
		}
	}
	return nil
}

func (a *App) takeDown(r *Review) {
	for _, s := range a.sessions {
		before := len(s.Overlays)
		s.Overlays = slices.DeleteFunc(s.Overlays, func(o Overlay) bool { return o.Kind == "review" && o.Source == r.ID })
		if len(s.Overlays) < before {
			a.showWaiting(s)
		}
	}
}

// showWaiting gives the reviews of a session that no screen shows their place, once that is free.
func (a *App) showWaiting(s *Session) {
	for _, r := range a.openReviews(s) {
		if r.ShownOver == "" && a.shownAt(r) == nil && s.overlay(r.Pane) < 0 {
			s.Overlays = append(s.Overlays, Overlay{
				ID:     newID(),
				Pane:   r.Pane,
				Kind:   "review",
				Source: r.ID,
				State:  "loaded",
			})
		}
	}
}

func (a *App) home(r *Review) {
	r.ShownOver = ""
	a.takeDown(r)
	a.showWaiting(must(a.session(r.Session)))
}

func (a *App) reviewNodes(s *Session) []out {
	open := a.openReviews(s)
	res := make([]out, 0, len(open))
	for _, r := range open {
		node := out{"id": r.ID, "title": r.Title, "kind": r.Kind, "open": len(r.unanswered()), "notes": len(r.Notes)}
		node.put("pane", r.Pane)
		node.put("tag", r.Tag)
		node.put("shownOver", r.ShownOver)
		node.put("later", r.Later)
		shown := a.shownAt(r)
		node.put("waiting", shown == nil)
		node.put("hidden", shown != nil && shown.Hidden)
		res = append(res, node)
	}
	return res
}

func (r *Review) unanswered() []Card {
	return slices.DeleteFunc(slices.Clone(r.Cards), func(c Card) bool { return c.Kind != "question" || r.Replies[c.ID].answers() })
}

// deferred tells whether a note on the whole file says why a question stays open.
func (r *Review) deferred(c Card) bool {
	return slices.ContainsFunc(r.Notes, func(n Note) bool { return n.Anchor.Lines == nil && n.Anchor.Path == c.Anchor.Path })
}

// open puts a review over its session.
func (a *App) open(r Review, percent int) (*Review, error) {
	s := a.session(r.Session)
	if s == nil {
		return nil, refuse("no such session: %s", r.Session)
	}
	if err := a.slotFree(s, r.Pane); err != nil {
		return nil, err
	}
	if r.ID == "" {
		r.ID = newID()
	}
	if r.Kind == "" {
		r.Kind = "document"
	}
	if r.Path == "" {
		r.Path = "/tmp/app/plan.md"
	}
	if r.Title == "" {
		r.Title = filepath.Base(r.Path)
	}
	if r.Replies == nil {
		r.Replies = map[string]Reply{}
	}
	for i := range r.Cards {
		c := &r.Cards[i]
		if c.ID == "" {
			c.ID = "A" + strconv.Itoa(i+1)
		}
		if c.Kind == "" {
			c.Kind = "question"
		}
		if c.Options == nil {
			c.Options = []Option{}
		}
		if picks := c.checked(); len(picks) > 0 && r.Revision == 0 {
			r.Replies[c.ID] = Reply{Picks: picks, Seeded: true}
		}
	}
	r.State = reviewOpen
	a.reviews = append(a.reviews, &r)
	if r.ShownOver == "" {
		s.Overlays = append(s.Overlays, Overlay{
			ID:          newID(),
			Pane:        r.Pane,
			Kind:        "review",
			Source:      r.ID,
			State:       "loaded",
			SizePercent: percent,
		})
	} else {
		over := must(a.session(r.ShownOver))
		over.Overlays = append(over.Overlays, Overlay{
			ID:          newID(),
			Kind:        "review",
			Source:      r.ID,
			State:       "loaded",
			SizePercent: visitPercent,
		})
	}
	return &r, nil
}

func (c Card) checked() []string {
	res := []string{}
	for _, o := range c.Options {
		if o.Checked {
			res = append(res, o.Label)
		}
	}
	return res
}

func (a *App) reviewOpen(c *call, in struct {
	reviewArgs

	Window      string `json:"window"`
	Pane        string `json:"pane"`
	SizePercent int    `json:"sizePercent"`
}) (out, error) {
	const cmd = "review.open"
	given := in.Review.Open
	if given == nil {
		return nil, refuse(cmd + " requires a file")
	}
	s, err := a.find(c, in.Window)
	if err != nil {
		return nil, err
	}
	text, err := os.ReadFile(given.File)
	if err != nil {
		return nil, refuse(cmd+": %v", err)
	}
	r := Review{
		Session: s.ID,
		Pane:    in.Pane,
		Kind:    given.Kind,
		Title:   given.Title,
		Path:    given.Path,
		Tag:     given.Tag,
		Content: string(text),
	}
	if given.Cards != "" {
		if r.Cards, err = readCards(given.Cards); err != nil {
			return nil, refuse(cmd+": %v", err)
		}
	}
	opened, err := a.open(r, in.SizePercent)
	if err != nil {
		return nil, refuse(cmd+": %v", err)
	}
	return a.describe(opened, false), nil
}

// readCards reads the file with the cards of an agent, where the lines are a text such as 4-6.
func readCards(path string) ([]Card, error) {
	type item struct {
		Kind    string   `json:"kind"`
		Text    string   `json:"text"`
		Lines   *string  `json:"lines"`
		Path    string   `json:"path"`
		Side    string   `json:"side"`
		Multi   bool     `json:"multi"`
		Options []Option `json:"options"`
	}
	data, err := os.ReadFile(path) //nolint:gosec // an agent names its own file
	if err != nil {
		return nil, fmt.Errorf("read the cards: %w", err)
	}
	var items []item
	if err := json.Unmarshal(data, &items); err != nil || len(items) == 0 {
		return nil, refusal("cards must be a non-empty JSON array")
	}
	if err := known(data, reflect.TypeOf(items)); err != nil {
		return nil, err
	}
	res := []Card{}
	for _, it := range items {
		card := Card{
			Kind:    it.Kind,
			Text:    it.Text,
			Multi:   it.Multi,
			Options: it.Options,
			Anchor:  Anchor{Path: it.Path, Side: it.Side},
		}
		if it.Lines != nil {
			first, last, ranged := strings.Cut(*it.Lines, "-")
			if !ranged {
				last = first
			}
			from, ferr := strconv.Atoi(first)
			to, terr := strconv.Atoi(last)
			if ferr != nil || terr != nil {
				return nil, refusal(`lines must be "N", "N-M" or null`)
			}
			card.Anchor.Lines = &Lines{First: from, Last: to}
		}
		res = append(res, card)
	}
	return res, nil
}

// named is the review a command is about.
func (a *App) named(c *call, in reviewArgs) (*Review, error) {
	all := lookup(a.reviews, func(r *Review) string { return r.ID }, in.Review.ID)
	if len(all) != 1 {
		return nil, refuse("%s: no such review: %s", c.about.Cmd, in.Review.ID)
	}
	found := all[0]
	if s := a.session(found.Session); s != nil {
		c.about.Window, c.about.Session = s.Window, s.ID
	}
	return found, nil
}

func (r *Review) ended() error {
	if r.State == reviewOpen {
		return nil
	}
	return refuse("the review was already %s", r.State)
}

func (a *App) reviewShow(c *call, in reviewArgs) (out, error) {
	r, err := a.named(c, in)
	if err != nil {
		return nil, err
	}
	if in.Review.Content && r.State != reviewOpen {
		return nil, refuse("review.show: an ended review keeps no text")
	}
	return a.describe(r, in.Review.Content), nil
}

func (a *App) reviewNote(c *call, in reviewArgs) (out, error) {
	r, err := a.named(c, in)
	if err != nil {
		return nil, err
	}
	if in.Review.Anchor == nil || in.Review.Text == nil {
		return nil, refuse("review.note requires a place and a text")
	}
	if err := r.ended(); err != nil {
		return nil, err
	}
	at, text := *in.Review.Anchor, strings.TrimSpace(*in.Review.Text)
	before := len(r.Notes)
	r.Notes = slices.DeleteFunc(r.Notes, func(n Note) bool { return n.Anchor.String() == at.String() })
	if text != "" {
		r.Notes = append(r.Notes, Note{Anchor: at, Text: text})
	}
	if text != "" || len(r.Notes) != before {
		r.Revision++
	}
	return a.describe(r, false), nil
}

// String is the place as an answer names it.
func (n Anchor) String() string { return strings.Join([]string{n.Path, n.Side, n.Lines.String()}, ":") }

func (l *Lines) String() string {
	if l == nil {
		return ""
	}
	if l.First == l.Last {
		return strconv.Itoa(l.First)
	}
	return fmt.Sprintf("%d-%d", l.First, l.Last)
}

// put takes all answers or none, and makes a new revision with each card that changes.
func (r *Review) put(answers reviewAnswers) error {
	if answers.Revision != nil && *answers.Revision != r.Revision {
		return refuse("the review changed meanwhile")
	}
	next := r.clone()
	for id, given := range answers.Cards {
		i := slices.IndexFunc(r.Cards, func(c Card) bool { return c.ID == id })
		if i < 0 {
			return refuse("no card %s", id)
		}
		card, reply := r.Cards[i], Reply{Picks: append([]string{}, given.Picks...), Text: given.Text, None: given.None}
		if !card.takes(reply) {
			return refuse("%s does not take that answer", id)
		}
		old := next.Replies[id]
		if slices.Equal(old.Picks, reply.Picks) && old.Text == reply.Text && old.None == reply.None {
			continue
		}
		next.Revision++
		if reply.answers() {
			next.Replies[id] = reply
		} else {
			delete(next.Replies, id)
		}
	}
	r.Replies, r.Revision = next.Replies, next.Revision
	return nil
}

func (c Card) takes(r Reply) bool {
	for _, pick := range r.Picks {
		if !slices.ContainsFunc(c.Options, func(o Option) bool { return o.Label == pick }) {
			return false
		}
	}
	if c.Multi {
		return !r.None || len(r.Picks) == 0
	}
	return !r.None && len(r.Picks) <= 1 && (len(r.Picks) == 0 || strings.TrimSpace(r.Text) == "")
}

func (a *App) reviewAnswer(c *call, in reviewArgs) (out, error) {
	r, err := a.named(c, in)
	if err != nil {
		return nil, err
	}
	if in.Review.Answers == nil || len(in.Review.Answers.Cards) == 0 {
		return nil, refuse("review.answer requires a card and an answer")
	}
	if err := r.ended(); err != nil {
		return nil, err
	}
	if err := r.put(*in.Review.Answers); err != nil {
		return nil, err
	}
	return a.describe(r, false), nil
}

func (a *App) reviewSubmit(c *call, in reviewArgs) (out, error) { return a.finish(c, in, true) }

func (a *App) reviewCancel(c *call, in reviewArgs) (out, error) { return a.finish(c, in, false) }

func (a *App) finish(c *call, in reviewArgs, submit bool) (out, error) {
	r, err := a.named(c, in)
	if err != nil {
		return nil, err
	}
	if err := a.end(r, submit, "control", in.Review.Answers); err != nil {
		return nil, refuse("%s: %v", c.about.Cmd, err)
	}
	return a.describe(r, false), nil
}

// end submits or cancels a review. A submit that is refused leaves it as it was.
func (a *App) end(r *Review, submit bool, by string, answers *reviewAnswers) error {
	if err := r.ended(); err != nil {
		return err
	}
	if submit {
		if err := r.submit(answers); err != nil {
			return err
		}
	}
	r.State = map[bool]string{true: reviewSubmitted, false: reviewCancelled}[submit]
	r.By, r.EndedAt, r.ShownOver, r.Later = by, now(), "", 0
	a.takeDown(r)
	a.forgetReviews()
	return nil
}

// forgetReviews keeps the newest of the reviews that have ended.
func (a *App) forgetReviews() {
	ended := 0
	for _, r := range a.reviews {
		if r.State != reviewOpen {
			ended++
		}
	}
	a.reviews = slices.DeleteFunc(a.reviews, func(r *Review) bool {
		if r.State == reviewOpen || ended <= keptReviews {
			return false
		}
		ended--
		return true
	})
}

// submit takes the last answers, and refuses while a question is open and no note says why.
func (r *Review) submit(answers *reviewAnswers) error {
	next := r.clone()
	if answers != nil {
		if err := next.put(*answers); err != nil {
			return err
		}
	}
	open := []string{}
	for _, c := range next.unanswered() {
		if !next.deferred(c) {
			open = append(open, c.ID)
		}
	}
	if len(open) > 0 {
		return refuse("%s not answered: answer %s, or leave a file note saying why not", strings.Join(open, ", "),
			map[bool]string{true: "it", false: "them"}[len(open) == 1])
	}
	r.Replies, r.Revision = next.Replies, next.Revision
	return nil
}

func (a *App) reviewMove(c *call, in reviewArgs) (out, error) {
	const cmd = "review.move"
	r, err := a.named(c, in)
	if err != nil {
		return nil, err
	}
	if c.target == "" {
		return nil, refuse(cmd + " requires a session")
	}
	if err = r.ended(); err != nil {
		return nil, refuse(cmd+": %v", err)
	}
	over, err := a.find(c, "")
	if err != nil {
		return nil, refuse(cmd+": %v", err)
	}
	home := must(a.session(r.Session))
	switch {
	case over.ID == r.ShownOver || over == home && r.ShownOver == "":
		if shown := a.shownAt(r); shown != nil {
			shown.Hidden = false
		}
		return a.describe(r, false), nil
	case over == home:
		a.home(r)
		return a.describe(r, false), nil
	case r.ShownOver != "":
		return nil, refuse(cmd + ": the review is over another session: move it back to its own one first")
	case over.Window != home.Window:
		return nil, refuse(cmd + ": the session is not in the window of the review")
	case over.RemoteHost != "":
		return nil, refuse(cmd + ": a session of another host cannot show a review kept here")
	case over.Content == "page":
		return nil, refuse(cmd + ": a page companion shows only its own page")
	case over.overlay("") >= 0:
		return nil, refuse(cmd + ": overlay already open")
	}
	r.ShownOver, r.Later = over.ID, 0
	a.takeDown(r)
	over.Overlays = append(over.Overlays, Overlay{
		ID:          newID(),
		Kind:        "review",
		Source:      r.ID,
		State:       "loaded",
		SizePercent: visitPercent,
	})
	return a.describe(r, false), nil
}

func (a *App) reviewLater(c *call, in reviewArgs) (out, error) {
	r, err := a.named(c, in)
	if err != nil {
		return nil, err
	}
	if err := r.ended(); err != nil {
		return nil, refuse("review.later: %v", err)
	}
	r.Later = now()
	if r.ShownOver != "" {
		a.home(r)
	}
	return a.describe(r, false), nil
}

// describe is a review as every reply has it.
func (a *App) describe(r *Review, content bool) out {
	res := out{"id": r.ID, "state": r.State, "title": r.Title, "path": r.Path, "revision": r.Revision}
	res.put("tag", r.Tag)
	if r.State != reviewOpen {
		res["answer"] = r.answer()
		return out{"id": r.ID, "review": res}
	}
	res["kind"] = r.Kind
	res["cards"] = append([]Card{}, r.Cards...)
	replies := map[string]Reply{}
	for id, reply := range r.Replies {
		reply.Picks = append([]string{}, reply.Picks...)
		replies[id] = reply
	}
	res["draft"] = out{"revision": r.Revision, "notes": append([]Note{}, r.Notes...), "replies": replies}
	res.put("shownOver", r.ShownOver)
	res.put("later", r.Later)
	res.put("unsaved", r.Unsaved)
	if content {
		res["content"], res["pictures"] = r.Content, r.Pictures
	}
	return out{"id": r.ID, "review": res}
}

func (r *Review) answer() out {
	notes, replies := []out{}, []out{}
	res := out{
		"id":       r.ID,
		"title":    r.Title,
		"path":     r.Path,
		"outcome":  r.State,
		"by":       r.By,
		"revision": r.Revision,
		"hasCards": len(r.Cards) > 0,
		"records":  "",
		"endedAt":  r.EndedAt - appleEpoch,
	}
	res.put("tag", r.Tag)
	// a review without a submit gives nothing of what the user wrote
	if r.State == reviewSubmitted {
		for _, n := range r.Notes {
			notes = append(notes, n.Anchor.describe(out{"text": n.Text}))
		}
		for _, c := range r.Cards {
			reply, ok := r.Replies[c.ID]
			if c.Kind != "question" && !ok {
				continue
			}
			one := c.Anchor.describe(out{"id": c.ID, "picks": append([]string{}, reply.Picks...), "text": reply.Text})
			one.put("none", reply.None)
			if !reply.answers() {
				one["text"], one["deferred"] = "no choice yet, see the file note", true
			}
			replies = append(replies, one)
		}
	}
	res["notes"], res["replies"] = notes, replies
	return res
}

func (n Anchor) describe(res out) out {
	res.put("path", n.Path)
	res.put("side", n.Side)
	res["lines"] = nil
	if n.Lines != nil {
		res["lines"] = n.Lines.String()
	}
	return res
}
