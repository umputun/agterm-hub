package forge

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
)

// what the user has to do about an issue at GitLab
const (
	actRespond = "respond"
	actWork    = "work"
	actWaiting = "waiting"
	actDone    = "done"
	actUnknown = "unknown"
)

const ticketSchema = `{"type":"object","additionalProperties":false,"required":["summary","action","owes","next","basis"],"properties":{
"summary":{"type":"string"},"action":{"type":"string","enum":["respond","work","waiting","done","unknown"]},
"owes":{"type":"string"},"next":{"type":"string"},
"basis":{"type":"object","additionalProperties":false,"required":["author","at"],"properties":{"author":{"type":"string"},"at":{"type":"string"}}}}}`

const notSure = "The judge is not sure who has the next step"

// ticketText is an issue at GitLab as its judge gets it.
type ticketText struct {
	Login       string        `json:"maintainer"`
	Ref         string        `json:"ref"`
	Title       string        `json:"title"`
	Author      string        `json:"author"`
	Labels      []string      `json:"labels"`
	Created     string        `json:"created"`
	Assignees   []string      `json:"assignees"`
	Description string        `json:"description"`
	Events      []ticketEntry `json:"events"`
	References  []ticketEntry `json:"references"`
}

type ticketEntry struct {
	Source string `json:"source,omitempty"`
	At     string `json:"at"`
	Author string `json:"author"`
	Kind   string `json:"kind,omitempty"`
	Body   string `json:"body"`
}

// ticket is what a judge says of an issue at GitLab.
type ticket struct {
	Summary string `json:"summary"`
	Action  string `json:"action"`
	Owes    string `json:"owes"`
	Next    string `json:"next"`
}

func validTicket(said json.RawMessage) error {
	var t ticket
	actions := []string{actRespond, actWork, actWaiting, actDone, actUnknown}
	if json.Unmarshal(said, &t) != nil || !slices.Contains(actions, t.Action) {
		return errors.New("no action")
	}
	return nil
}

func (t ticket) section() string {
	if t.Action == actWaiting || t.Action == actDone {
		return sectionWaiting
	}
	return sectionNeeds
}

// ruled is what the rules make of an issue: whoever wrote last waits for the others.
func (t ticketText) ruled() ticket {
	for _, one := range slices.Backward(t.Events) {
		if one.Kind != saidComment || isBot(one.Author) {
			continue
		}
		if one.Author == t.Login {
			return ticket{Action: actWaiting, Next: "You wrote last"}
		}
		return ticket{Action: actRespond, Owes: t.Login, Next: one.Author + " wrote last"}
	}
	return ticket{Action: actWork, Owes: t.Login, Next: "Assigned to you"}
}

func (s sheet) ticketView(t ticketText) view {
	res := view{
		Maintainer: t.Login,
		References: map[string]string{},
		Linked:     []viewChange{},
		Commits:    []commit{},
		Events:     s.events(t.judged(), t.Login),
		Thread: viewThread{
			Kind:     kindIssue,
			Title:    t.Title,
			OpenedBy: t.Author,
			Role:     roleTeam,
			OpenedAt: t.Created,
			Opening:  s.cut(t.Description, s.Limits.Opening),
		},
	}
	about := make([]judged, 0, len(t.References))
	for i, one := range t.References {
		about = append(about, judged{
			ID:     "r" + strconv.Itoa(i+1),
			Kind:   "on " + one.Source,
			Author: one.Author,
			At:     one.At,
			Body:   one.Body,
		})
	}
	res.Mentions = s.events(about, t.Login)
	return res
}

func (t ticketText) judged() []judged {
	res := make([]judged, 0, len(t.Events))
	for i, one := range t.Events {
		res = append(res, judged{
			ID:     "e" + strconv.Itoa(i+1),
			Kind:   one.Kind,
			Author: one.Author,
			At:     one.At,
			Body:   one.Body,
		})
	}
	return res
}

func (s sheet) ticketQuestions(t ticketText) (map[string]question, error) {
	res := map[string]question{}
	var failed error
	for _, name := range []string{"position", "act_maintainer", "act_contributor", "who"} {
		q, err := s.put(name, blanks{})
		failed = errors.Join(failed, err)
		res[name] = q
	}
	who := res["who"]
	who.Criteria = criteria{}
	for _, name := range t.colleagues() {
		who.Criteria = append(who.Criteria, criterion{Name: name, Text: "the colleague with this username"})
	}
	who.Criteria = append(who.Criteria, criterion{Name: noneOfThem, Text: "none of these"})
	res["who"] = who
	return res, failed
}

// colleagues are the others on an issue.
func (t ticketText) colleagues() []string {
	names := append([]string{t.Author}, t.Assignees...)
	for _, one := range slices.Concat(t.Events, t.References) {
		names = append(names, one.Author)
	}
	slices.Sort(names)
	return slices.DeleteFunc(slices.Compact(names), func(name string) bool {
		return name == "" || name == t.Login || name == noneOfThem || isBot(name)
	})
}

func (s sheet) ticket(t ticketText, r replies) ticket {
	unsure := ticket{Action: actUnknown, Owes: t.Login, Next: notSure}
	if r["position"].Confidence < s.Limits.Sure {
		return unsure
	}
	act := r.choice("act_maintainer")
	switch r.choice("position") {
	case "hide":
		return ticket{Action: actDone}
	case "wait":
		res := ticket{Action: actWaiting, Next: capital(steps[r.choice("act_contributor")])}
		if who := r.choice("who"); who != noneOfThem {
			res.Owes = who
		}
		if res.Next == "" {
			res.Next = "Waiting for a colleague"
		}
		return res
	}
	if steps[act] == "" {
		return unsure
	}
	res := ticket{Action: actRespond, Owes: t.Login, Next: capital(steps[act])}
	if act == "fix" || act == "ship" {
		res.Action = actWork
	}
	return res
}

func capital(text string) string {
	for _, first := range text {
		return strings.ToUpper(string(first)) + text[len(string(first)):]
	}
	return ""
}
