package forge

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

const (
	typeChoice = "choice"
	typeNoul   = "noul" // how likely a yes is
	noneOfThem = "none"
	openingAt  = "the opening post"
)

// sheet is the file with the questions for jev.
type sheet struct {
	Limits struct {
		Opening       int     `yaml:"opening"`
		Newest        int     `yaml:"newest"`
		NewestEntries int     `yaml:"newest_entries"`
		Earlier       int     `yaml:"earlier"`
		Entries       int     `yaml:"entries"`
		Yes           float64 `yaml:"yes"`
		Sure          float64 `yaml:"sure"`
	} `yaml:"limits"`
	Questions map[string]question `yaml:"questions"`
	Notes     map[string]string   `yaml:"notes"`
}

// question is one as jev gets it.
type question struct {
	Type         string   `yaml:"type" json:"type"`
	Instructions string   `yaml:"instructions" json:"instructions"`
	Criteria     criteria `yaml:"criteria" json:"criteria,omitempty"`
}

// criteria are the answers of a question in the order of the file: a model can lean to the first ones.
type criteria []criterion

type criterion struct {
	Name string
	Text string
}

// UnmarshalYAML reads a mapping in its order.
func (c *criteria) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return errors.New("criteria are not a list of NAME: TEXT")
	}
	for i := 0; i < len(node.Content); i += 2 {
		*c = append(*c, criterion{Name: node.Content[i].Value, Text: node.Content[i+1].Value})
	}
	return nil
}

// MarshalJSON writes an object in that order.
func (c criteria) MarshalJSON() ([]byte, error) {
	var out bytes.Buffer
	out.WriteByte('{')
	for i, one := range c {
		if i > 0 {
			out.WriteByte(',')
		}
		name, nameErr := json.Marshal(one.Name)
		text, textErr := json.Marshal(one.Text)
		if err := errors.Join(nameErr, textErr); err != nil {
			return nil, fmt.Errorf("write criteria: %w", err)
		}
		out.Write(name)
		out.WriteByte(':')
		out.Write(text)
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}

func (c criteria) has(name string) bool {
	return slices.ContainsFunc(c, func(one criterion) bool { return one.Name == name })
}

// needed are the answers the code goes by, so a file that lacks one is refused before anything is asked.
var needed = map[string][]string{
	"owner": {"maintainer", "contributor", "nobody", "cannot_tell"}, "missing": {"cut_off", "reference", "addressee", noneOfThem},
	"basis":    {"thanks", "informational", "already_handled", dropHandoff, "no_request", noneOfThem},
	"resolved": nil, "contributor_pending": nil, "maint_promise": nil, "separate_ask": nil, "older_open": nil,
	"act_maintainer": {"answer", "decide", "review", "fix", "ship", "other"}, "act_contributor": {"submit", "update", "verify", "answer", "other"},
	"effect": {"needs_followup", "contributor_work", "finished", "information_only", "missing_fact"}, "hold": {"held", "own_work", "lifted", noneOfThem},
	"kind":     {"request", "failure", "decision", "information", "thanks", "others", "promise", "delegates"},
	"handled":  {"settled", "declined", "delegated", "unsettled", "untouched"},
	"position": {"show", "wait", "hide"}, "who": nil,
}

func readSheet(text string) (sheet, error) {
	var res sheet
	dec := yaml.NewDecoder(strings.NewReader(text))
	dec.KnownFields(true)
	if err := dec.Decode(&res); err != nil {
		return sheet{}, fmt.Errorf("read the questions for jev: %w", err)
	}
	for _, name := range sorted(needed) {
		q, ok := res.Questions[name]
		if !ok || q.Instructions == "" || q.Type != typeChoice && q.Type != typeNoul {
			return sheet{}, fmt.Errorf("the questions for jev lack %s", name)
		}
		for _, one := range needed[name] {
			if !q.Criteria.has(one) {
				return sheet{}, fmt.Errorf("the questions for jev lack %s of %s", one, name)
			}
		}
	}
	if l := res.Limits; min(l.Opening, l.Newest, l.NewestEntries, l.Earlier, l.Entries) < 1 || l.Yes <= 0 || l.Sure <= 0 {
		return sheet{}, errors.New("the questions for jev lack a limit")
	}
	return res, nil
}

// CheckText says what is wrong with a text of the user for a judge, named as in config. Other names pass.
func CheckText(name, text string) error {
	switch name {
	case textGitHub, textGitLab:
		_, err := filled(text, struct{ Login string }{"someone"})
		return err
	case textJev:
		s, err := readSheet(text)
		if err != nil {
			return err
		}
		for _, one := range sorted(s.Questions) {
			if _, err = s.put(one, blanks{}); err != nil {
				return err
			}
		}
	}
	return nil
}

// blanks are the values of a question.
type blanks struct{ Entry, After, By string }

// put fills a question and puts notes behind its words.
func (s sheet) put(name string, values blanks, notes ...string) (question, error) {
	q := s.Questions[name]
	text, err := filled(q.Instructions, values)
	if err != nil {
		return question{}, fmt.Errorf("the question %s for jev: %w", name, err)
	}
	parts := append(make([]string, 0, 1+len(notes)), text)
	for _, note := range notes {
		parts = append(parts, s.Notes[note])
	}
	q.Instructions = strings.Join(parts, " ")
	return q, nil
}

func (s sheet) cut(text string, limit int) string {
	if runes := []rune(text); len(runes) > limit {
		return string(runes[:limit]) + " [CUT OFF]"
	}
	return text
}

// text is an entry of a thread, the newest ones nearly whole and earlier ones shorter. A cut is marked, so that jev can
// say that it cannot tell.
func (s sheet) text(body string, n, of int) string {
	if n >= of-s.Limits.NewestEntries {
		return s.cut(body, s.Limits.Newest)
	}
	return s.cut(body, s.Limits.Earlier)
}

// view is what jev sees of an item.
type view struct {
	Maintainer string            `json:"maintainer"`
	Thread     viewThread        `json:"thread"`
	Events     []viewEvent       `json:"events"`
	References map[string]string `json:"references"`
	Linked     []viewChange      `json:"linked_pull_requests"`
	Commits    []commit          `json:"commits"`
	Mentions   []viewEvent       `json:"mentions_in_other_issues,omitempty"`
	Pushed     int               `json:"commits_after_maintainer_last_wrote"`
}

type viewThread struct {
	Kind     string `json:"kind"`
	Title    string `json:"title"`
	OpenedBy string `json:"opened_by"`
	Role     string `json:"opened_by_role"`
	OpenedAt string `json:"opened_at"`
	Opening  string `json:"opening"`
}

type viewEvent struct {
	ID           string `json:"id"`
	Author       string `json:"author"`
	At           string `json:"at"`
	ByMaintainer bool   `json:"by_maintainer"`
	Automated    bool   `json:"automated"`
	Kind         string `json:"kind"`
	Review       string `json:"review,omitempty"`
	Text         string `json:"text"`
}

type viewChange struct {
	Number     int         `json:"number"`
	State      string      `json:"state"`
	Title      string      `json:"title"`
	Review     string      `json:"review"`
	Interacted bool        `json:"maintainer_interacted"`
	Entries    []viewEvent `json:"maintainer_entries"`
}

func (s sheet) events(all []judged, login string) []viewEvent {
	res := make([]viewEvent, 0, len(all))
	for i, one := range all {
		res = append(res, viewEvent{
			ID:           one.ID,
			Author:       one.Author,
			At:           one.At,
			ByMaintainer: one.Author == login,
			Automated:    isBot(one.Author),
			Kind:         one.Kind,
			Review:       one.State,
			Text:         s.text(one.Body, i, len(all)),
		})
	}
	return res
}

func (s sheet) view(c candidate) view {
	res := view{
		Maintainer: c.Login,
		Events:     s.events(c.Events, c.Login),
		References: map[string]string{},
		Linked:     []viewChange{},
		Commits:    append([]commit{}, c.Commits...),
		Thread: viewThread{
			Kind:     c.Kind,
			Title:    c.Title,
			OpenedBy: c.Author,
			Role:     c.role(),
			OpenedAt: c.CreatedAt,
			Opening:  s.cut(c.Body, s.Limits.Opening),
		},
	}
	for token, own := range c.References {
		res.References[token] = own.Kind + " " + own.Status
		// a stranger can name an item of a private repo, whose title is none of the service's business
		if strings.HasPrefix(token, "#") {
			res.References[token] += ": " + own.Title
		}
	}
	for _, one := range c.Linked {
		res.Linked = append(res.Linked, viewChange{
			Number:     one.Number,
			State:      statusOpen,
			Title:      one.Title,
			Review:     one.ReviewState,
			Interacted: len(one.Entries) > 0,
			Entries:    s.events(one.numbered(), c.Login),
		})
	}
	wrote := ""
	for _, one := range c.Events {
		if one.Author == c.Login {
			wrote = max(wrote, one.At)
		}
	}
	for _, one := range c.Commits {
		if one.At > wrote {
			res.Pushed++
		}
	}
	return res
}

// numbered are the entries of a linked PR with ids that no entry of the thread has.
func (c change) numbered() []judged {
	res := slices.Clone(c.Entries)
	for i := range res {
		res[i].ID = fmt.Sprintf("pr%d-%d", c.Number, i+1)
	}
	return res
}

// questions asks all at once, and the verdict takes what applies. Who has the next step is read for each entry: what it
// does, and whether anything later dealt with it.
func (s sheet) questions(c candidate) (map[string]question, error) {
	res := map[string]question{}
	var failed error
	ask := func(id, name string, values blanks, notes ...string) {
		q, err := s.put(name, values, notes...)
		failed = errors.Join(failed, err)
		res[id] = q
	}
	for _, name := range []string{"owner", "missing", "basis", "resolved", "contributor_pending", "act_maintainer", "act_contributor"} {
		ask(name, name, blanks{})
	}
	allowed := res["basis"]
	allowed.Criteria = slices.DeleteFunc(slices.Clone(allowed.Criteria), func(one criterion) bool {
		return one.Name != noneOfThem && !slices.Contains(c.AllowedDrops, one.Name)
	})
	res["basis"] = allowed

	var onOwn []string
	if c.Bucket == ownPRs {
		onOwn = []string{"own_kind"}
		ask("maint_promise", "maint_promise", blanks{}, "own_promise")
		ask("hold", "hold", blanks{})
	} else {
		ask("maint_promise", "maint_promise", blanks{})
	}
	if c.updateDue() {
		ask("separate_ask", "separate_ask", blanks{})
	}

	humans := c.humans()
	// what the replies did to his latest one is judged as one exchange: the decisive one need not be the last
	if mine := c.mine(humans); mine >= 0 && mine < len(humans)-1 {
		ask("effect", "effect", blanks{Entry: humans[mine].ID, After: ids(humans[mine+1:])})
	}
	recent := humans[max(0, len(humans)-s.Limits.Entries):]
	if len(recent) < len(humans) {
		ask("older_open", "older_open", blanks{Entry: recent[0].ID})
	}

	var opening []string
	if c.ownOpening() {
		opening = append(opening, "own_opening")
	}
	opening = append(opening, onOwn...)
	if c.role() == roleTeam {
		opening = append(opening, "team_opening")
	}
	entry := func(id, where, at string, later bool, notes []string) {
		ask("kind_"+id, "kind", blanks{Entry: where}, notes...)
		var by, linked []string
		if later {
			by = append(by, "the later human entries in `events`")
		}
		// an answer on a PR that is older than a request cannot have dealt with it
		if after := c.linkedAfter(at); len(after) > 0 {
			by = append(by, fmt.Sprintf("the maintainer's entries %s in `linked_pull_requests`, all dated after it", ids(after)))
			linked = append(linked, "linked")
		}
		if len(by) > 0 {
			ask("handled_"+id, "handled", blanks{Entry: where, By: strings.Join(by, " and ")}, linked...)
		}
	}
	entry(openingID, openingAt, c.CreatedAt, len(humans) > 0, opening)
	for i, one := range recent {
		entry(one.ID, "entry `"+one.ID+"` in `events`", one.At, i < len(recent)-1, onOwn)
	}
	return res, failed
}

func ids(all []judged) string {
	res := make([]string, 0, len(all))
	for _, one := range all {
		res = append(res, "`"+one.ID+"`")
	}
	return strings.Join(res, ", ")
}
