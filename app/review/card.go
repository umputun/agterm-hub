package review

// Decisions are the questions of a review with what the user answered so far, for its card on the page.
type Decisions struct {
	Asks   []Ask  `json:"asks"`
	Others int    `json:"others"` // cards that are no question
	Notes  int    `json:"notes"`  // the user's own notes
	Saved  string `json:"saved"`  // the revision, which comes back as seen
	Begun  bool   `json:"begun"`  // he did something on it already
}

// Ask is one question on the card.
type Ask struct {
	ID      string   `json:"id"`
	Text    string   `json:"text"`
	About   string   `json:"about"` // the text it is pinned to, markdown that a stranger can have written
	Multi   bool     `json:"multi"`
	Options []Choice `json:"options"`
	Picks   []string `json:"picks"`
	Own     string   `json:"own"`
	None    bool     `json:"none"`
}

// Choice is one option of an Ask.
type Choice struct {
	Text string `json:"text"`
	Note string `json:"note"`
	Best bool   `json:"best"`
}

// Preview is what the card shows of a review beside its title. One that has Decisions goes without the Glance.
type Preview struct {
	Questions int    `json:"questions"`
	Size      string `json:"size"`
	*Glance
}

// Glance is what the card of a review says that has to be opened, or that is a draft to approve.
type Glance struct {
	Summary *string `json:"summary"` // nil while it is written, "" when there is none
	Approve bool    `json:"approve"`
	Saved   string  `json:"saved"` // the revision, which comes back as seen
}

// Decisions are nil when the card cannot take the answers. A submit of a draft approves its text as well, which the
// card does not show, so its questions stay on the review.
func (o Open) Decisions() *Decisions {
	if o.Text == nil || o.Draft() || len(o.Text.asks) == 0 {
		return nil
	}
	res := &Decisions{
		Asks:   make([]Ask, 0, len(o.Text.asks)),
		Others: o.Text.cards - len(o.Text.asks),
		Notes:  o.Noted,
		Saved:  o.Seen(),
		Begun:  o.Did > 0,
	}
	for _, ask := range o.Text.asks {
		reply := o.replies[ask.ID]
		ask.Picks, ask.Own, ask.None = append([]string{}, reply.Picks...), reply.Text, reply.None
		res.Asks = append(res.Asks, ask)
	}
	return res
}

// Preview is nil for a review that cannot be read. The summary is what Claude says it is about, nil while that is
// written; it is only looked at when there are no Decisions.
func (o Open) Preview(summary *string) *Preview {
	if o.Text == nil {
		return nil
	}
	res := &Preview{Questions: len(o.Text.questions), Size: o.Text.size}
	if o.Decisions() == nil {
		res.Glance = &Glance{Summary: summary, Approve: o.approvable(summary), Saved: o.Seen()}
	}
	return res
}

// approvable tells whether a draft can be approved on its card. With a question on it or a note of the user a submit
// says more than yes, and without a word on what it says he would approve it unread.
func (o Open) approvable(summary *string) bool {
	return o.Draft() && o.Text != nil && len(o.Text.questions) == 0 && o.Did == 0 && summary != nil && *summary != ""
}
