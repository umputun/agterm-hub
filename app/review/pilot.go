package review

import (
	"regexp"
	"strings"
)

// what the page shows as the answer to come where no option is one. It compares with these words
const (
	AsItIs  = "submit it as it is"
	Decides = "the session decides itself"
)

// recommended is the mark at the end of a recommended answer: "Keep it (recommended)".
var recommended = regexp.MustCompile(`(?i)\(recommended\)$`)

// Take is what autopilot answers on a review.
type Take struct {
	Answers map[string]Answer
	Choice  string // the same in a few words, for the page and the record
}

// Take is the recommended answer to every question, also to those a card cannot show. itself is the text for a
// question with no option to take, whose session is to decide. It is false for a review that waits for the user: one he
// put aside, one that is open somewhere, one anybody did something on, and one that cannot be read.
func (o Open) Take(itself string) (Take, bool) {
	if o.Text == nil || o.Touched || o.Aside() || o.ShownOver != "" {
		return Take{}, false
	}
	if len(o.Text.questions) == 0 {
		return Take{Answers: map[string]Answer{}, Choice: AsItIs}, true
	}
	res, choices := Take{Answers: map[string]Answer{}}, make([]string, 0, len(o.Text.questions))
	for _, q := range o.Text.questions {
		picks, names := q.best(), []string{}
		for _, label := range picks {
			names = append(names, strings.TrimSpace(recommended.ReplaceAllString(label, "")))
		}
		if len(picks) == 0 {
			res.Answers[q.ID] = Answer{Picks: picks, Text: itself}
			choices = append(choices, Decides)
			continue
		}
		res.Answers[q.ID] = Answer{Picks: picks}
		choices = append(choices, strings.Join(names, ", "))
	}
	res.Choice = strings.Join(choices, " · ")
	return res, true
}

// best is the options to take: the first one that is marked, or all of them where several can be picked.
func (c Card) best() []string {
	res := []string{}
	for _, o := range c.Options {
		if !o.Checked && !o.Recommended && !recommended.MatchString(o.Label) {
			continue
		}
		res = append(res, o.Label)
		if !c.Multi {
			break
		}
	}
	return res
}
