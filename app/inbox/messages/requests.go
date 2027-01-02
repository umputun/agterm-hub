package messages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/umputun/agterm-hub/app/agents"
)

//go:generate moq -out mocks/asker.go -pkg mocks -skip-ensure -fmt goimports . Asker

const (
	textJudge  = "texts/judge-messages.md"
	judgeLimit = 3 * time.Minute
	textMost   = 4000
)

// how much of a text of the judge is kept
const (
	titleMost   = 200
	summaryMost = 1000
	shortMost   = 300
)

// where the user stands in a request
const (
	actionRespond = "respond"
	actionWork    = "work"
	actionWaiting = "waiting"
	actionDone    = "done"
)

// answerSchema is what the judge answers with.
const answerSchema = `{"type":"object","additionalProperties":false,"required":["requests"],"properties":{"requests":{"type":"array","items":{
"type":"object","additionalProperties":false,
"required":["number","posts","title","summary","action","next","owes","project","complete"],
"properties":{"number":{"type":"integer"},"posts":{"type":"array","items":{"type":"string"}},"title":{"type":"string"},
"summary":{"type":"string"},"action":{"type":"string","enum":["respond","work","waiting","done"]},"next":{"type":"string"},
"owes":{"type":"string"},"project":{"type":"string"},"complete":{"type":"boolean"}}}}}}`

// Asker is an agent of the user that answers one question, with its tools off as far as it lets them be.
type Asker interface {
	// Ask gives the answer as JSON by the schema of the prompt.
	Ask(ctx context.Context, p agents.Prompt) ([]byte, error)
}

// sorter finds the requests in a chat: it writes what the judge is asked, and takes of the answer what the rules of
// docs/messages.md allow. What stays the same request is never up to the judge.
type sorter struct {
	user     string            // what the others call the user
	rules    string            // the text the judge goes by
	model    string            // "" for the default of the agent
	projects map[string]string // folders by the names the judge gets
	since    float64           // what is older makes no new request
}

// change is what is written of one request.
type change struct {
	number    int64 // 0 for a new one
	posts     []string
	title     string
	summary   string
	next      string
	action    string
	owes      string
	suggested string // a folder, "" for none
	complete  bool
	news      bool // others wrote on it
}

// question is what the judge is asked about a chat.
func (s *sorter) question(c chat) (agents.Prompt, error) {
	type message struct {
		ID      string          `json:"id"`
		Thread  string          `json:"thread,omitempty"`
		Author  string          `json:"author"`
		Mine    bool            `json:"mine,omitempty"`
		At      string          `json:"at"`
		Text    string          `json:"text"`
		Files   json.RawMessage `json:"files,omitempty"`
		Settled bool            `json:"settled,omitempty"`
		Deleted bool            `json:"deleted,omitempty"`
	}
	type open struct {
		Number int64    `json:"number"`
		Title  string   `json:"title"`
		Action string   `json:"action"`
		Posts  []string `json:"posts"`
	}
	type place struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
	}
	input := struct {
		User     string    `json:"user"`
		Chat     place     `json:"chat"`
		Projects []string  `json:"projects"`
		Open     []open    `json:"open"`
		Posts    []message `json:"posts"`
	}{User: s.user, Chat: place{Kind: c.Kind, Name: c.Name}, Projects: []string{}, Open: []open{}}
	for name := range s.projects {
		input.Projects = append(input.Projects, name)
	}
	slices.Sort(input.Projects)
	for _, one := range c.open {
		input.Open = append(input.Open, open{Number: one.Number, Title: one.Title, Action: one.Action, Posts: one.posts})
	}
	for _, one := range c.posts {
		own, belongs := c.owned[one.ID]
		said := message{
			ID:      one.ID,
			Thread:  one.Thread,
			Author:  one.Author,
			Mine:    one.Mine,
			At:      moment(one.At).Format("2006-01-02 15:04"),
			Text:    ends(one.Text),
			Settled: belongs && !own,
			Deleted: one.Deleted,
		}
		if one.Files != "[]" {
			said.Files = json.RawMessage(one.Files)
		}
		input.Posts = append(input.Posts, said)
	}
	data, err := json.Marshal(input)
	if err != nil {
		return agents.Prompt{}, fmt.Errorf("write a chat for its judge: %w", err)
	}
	return agents.Prompt{Text: s.rules, Input: data, Schema: answerSchema, Model: s.model, Limit: judgeLimit}, nil
}

// leftOut stands in a long text for what the judge does not get of it, see judge-messages.md.
const leftOut = "\n[… left out …]\n"

// ends is a text as the judge gets it: of a long one its start and its end, where a question about a pasted log stands.
func ends(text string) string {
	all := []rune(text)
	if len(all) <= textMost {
		return text
	}
	half := (textMost - utf8.RuneCountInString(leftOut)) / 2
	rest := textMost - utf8.RuneCountInString(leftOut) - half
	return string(all[:half]) + leftOut + string(all[len(all)-rest:])
}

// verdict is what the judge says of one request.
type verdict struct {
	Number   int64    `json:"number"`
	Posts    []string `json:"posts"`
	Title    string   `json:"title"`
	Summary  string   `json:"summary"`
	Action   string   `json:"action"`
	Next     string   `json:"next"`
	Owes     string   `json:"owes"`
	Project  string   `json:"project"`
	Complete bool     `json:"complete"`
}

// apply is what an answer changes. An error is an answer that cannot be used, and has no word of the chat.
func (s *sorter) apply(c chat, answer json.RawMessage) ([]change, error) {
	var said struct {
		Requests []verdict `json:"requests"`
	}
	if err := json.Unmarshal(answer, &said); err != nil {
		return nil, errors.New("it is not of the form that was asked for")
	}
	if said.Requests == nil {
		return nil, errors.New("it has no list of requests")
	}
	given := make(map[string]post, len(c.posts))
	for _, one := range c.posts {
		given[one.ID] = one
	}
	had := make(map[int64][]string, len(c.open))
	for _, one := range c.open {
		had[one.Number] = one.posts
	}
	var res []change
	for _, one := range said.Requests {
		if err := s.check(one, given); err != nil {
			return nil, err
		}
		next := s.change(one)
		if one.Number == 0 {
			// what is settled never comes back by its old messages, nor does the start of an old thread. An edit can add a
			// request to a message of one that is open
			fresh := func(id string) bool {
				open, belongs := c.owned[id]
				return (!belongs || open && given[id].News) && !given[id].Mine && !given[id].Deleted && given[id].At > s.since
			}
			if one.Action == actionDone || !slices.ContainsFunc(one.Posts, fresh) {
				continue
			}
			if next.title == "" {
				return nil, errors.New("a new request has no title")
			}
			res = append(res, next)
			continue
		}
		own, ok := had[one.Number]
		if !ok {
			return nil, errors.New("it names a request that is not open, or one twice")
		}
		delete(had, one.Number)
		next.news = slices.ContainsFunc(slices.Concat(one.Posts, own), func(id string) bool { return given[id].News && !given[id].Mine })
		res = append(res, next)
	}
	return res, nil
}

func (s *sorter) check(one verdict, given map[string]post) error {
	if !slices.Contains([]string{actionRespond, actionWork, actionWaiting, actionDone}, one.Action) {
		return errors.New("it has an unknown action")
	}
	for _, id := range one.Posts {
		if _, ok := given[id]; !ok {
			return errors.New("it names a message it was not given")
		}
	}
	return nil
}

func (s *sorter) change(one verdict) change {
	return change{
		number:    one.Number,
		posts:     one.Posts,
		title:     line(one.Title, titleMost),
		summary:   cut(strings.TrimSpace(one.Summary), summaryMost),
		next:      line(one.Next, shortMost),
		action:    one.Action,
		owes:      line(one.Owes, nameMost),
		suggested: s.projects[one.Project],
		complete:  one.Complete,
	}
}
