package transcript

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
)

var (
	// a row without one of these says nothing here, and most rows are too long to parse for that
	factRows = [][]byte{[]byte(`"assistant"`), []byte(`"tool_result"`), []byte(`"pr-link"`)}
	// its other commands, such as web, name a round too and start none
	revmux = regexp.MustCompile(`(?:^|[\s;&|(/])(?:launch-)?revmux(?:\.sh)?["']?\s+(-[^\n;&|]*)`)
	// of a round, the task and the name of the run
	taskFlag = regexp.MustCompile(`(?:^|\s)--task[= ]\s*(\S+)`)
	runFlag  = regexp.MustCompile(`(?:^|\s)--run[= ]\s*(\S+)`)
	// Claude Code writes a pr-link row only for GitHub. Codex writes none.
	// These commands print the address they made last.
	creates = regexp.MustCompile(`(?:^|[\s;&|(/])(?:tea\s+(?:pulls?|pr)|glab\s+mr|gh\s+pr)\s+create\b`)
	made    = regexp.MustCompile(`https://[\w.-]+/[\w./-]+?/(?:pulls?|merge_requests)/\d+\b`)
	// what a review page prints once it was answered
	reviewed = regexp.MustCompile(`(?m)^webrev: page ([0-9A-F-]{36})\b`)
)

// Span is a time a task was worked on, in seconds since 1970, both ends included.
type Span struct{ Since, Until float64 }

// Work is what ReadFacts looks at.
type Work struct {
	Folders       []string // the config folders of Claude Code and Codex
	Conversations []string
	Spans         []Span // one conversation can have had other tasks before, between and after them
}

// Facts are what the logs of a task say about how it ran. Lists are in the order things came.
type Facts struct {
	Agent    string   // Claude, Codex, or Models when both contributed
	Answered []string // ids of the dialogs and of the review pages the user answered, sorted
	Rounds   int      // review rounds, one started again counts once
	PRs      []string // links of those its sessions opened or wrote to
	Models   []string
	Efforts  []string
	Folders  []string // the config folders its conversations ran with
	Tokens   int      // output tokens
}

// ReadFacts reads the logs of a task as a stream, however long they are. The second result is false when none of its
// conversations left a row in the spans.
func ReadFacts(ctx context.Context, w Work) (Facts, bool, error) {
	c := counter{asks: map[string]bool{}, answered: map[string]bool{}, creates: map[string]bool{}, rounds: map[[2]string]bool{}, tokens: map[string]int{}}
	found := false
	for _, conversation := range w.Conversations {
		for _, folder := range w.Folders {
			for _, path := range logsIn(folder, conversation) {
				there, err := c.read(ctx, path, w.Spans)
				if err != nil {
					return Facts{}, false, fmt.Errorf("read the transcript: %w", err)
				}
				if there {
					agent := "Claude"
					if CodexThread(path) != "" {
						agent = "Codex"
					}
					if found && c.facts.Agent != agent {
						agent = "Models"
					}
					c.facts.Agent = agent
					found = true
					add(&c.facts.Folders, folder)
				}
			}
		}
	}
	return c.told(), found, nil
}

// factRow is a row with the keys that say how the work went.
type factRow struct {
	Type      string `json:"type"`
	Timestamp stamp  `json:"timestamp"`
	PRURL     string `json:"prUrl"`
	Effort    string `json:"effort"`
	Message   struct {
		ID    string `json:"id"`
		Model string `json:"model"`
		Usage struct {
			Output int `json:"output_tokens"`
		} `json:"usage"`
		Content factContent `json:"content"`
	} `json:"message"`
}

// factContent is content with what the calls gave back, which the turn of a session has no use for.
type factContent []factBlock

// UnmarshalJSON reads a list of blocks and leaves a plain text empty.
func (c *factContent) UnmarshalJSON(data []byte) error {
	*c = nil
	var blocks []factBlock
	if len(data) == 0 || data[0] != '[' || !lenient(data, &blocks) {
		return nil
	}
	*c = blocks
	return nil
}

type factBlock struct {
	block
	Content content `json:"content"`
}

// counter adds up the rows of one task.
type counter struct {
	facts    Facts
	asks     map[string]bool // calls of a dialog
	answered map[string]bool
	creates  map[string]bool // calls that open a PR
	rounds   map[[2]string]bool
	tokens   map[string]int // of each message
}

func (c *counter) told() Facts {
	res := c.facts
	res.Rounds = len(c.rounds)
	for id := range c.answered {
		res.Answered = append(res.Answered, id)
	}
	slices.Sort(res.Answered)
	for _, n := range c.tokens {
		res.Tokens += n
	}
	return res
}

func (c *counter) read(ctx context.Context, path string, spans []Span) (there bool, err error) {
	f, err := os.Open(path) //nolint:gosec // the path of a log
	if err != nil {
		return false, err //nolint:wrapcheck // the caller says what was read
	}
	defer f.Close()
	if id := CodexThread(path); id != "" {
		return c.rollout(ctx, f, id, spans)
	}
	err = eachLine(f, func(line []byte) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !slices.ContainsFunc(factRows, func(kind []byte) bool { return bytes.Contains(line, kind) }) {
			return nil
		}
		var r factRow
		if !decode(line, &r) || r.Timestamp == 0 {
			return nil
		}
		at := float64(r.Timestamp)
		if slices.ContainsFunc(spans, func(s Span) bool { return s.Since <= at && at <= s.Until }) {
			there = true
			c.add(&r)
		}
		return nil
	})
	return there, err
}

func (c *counter) add(r *factRow) {
	if r.Type == rowPRLink {
		if link := itemLink.FindString(r.PRURL); link != "" && strings.HasPrefix(r.PRURL, link) {
			add(&c.facts.PRs, link)
		}
		return
	}
	// a row that Claude Code wrote itself, such as one about an error, has a model in angle brackets
	if m := r.Message; r.Type == rowAssistant && m.Model != "" && !strings.HasPrefix(m.Model, "<") {
		add(&c.facts.Models, m.Model)
		if r.Effort != "" {
			add(&c.facts.Efforts, r.Effort)
		}
		// each block of a message is a row with the usage of all of it so far
		c.tokens[m.ID] = max(c.tokens[m.ID], m.Usage.Output)
	}
	for _, b := range r.Message.Content {
		switch b.Type {
		case blockCall:
			c.call(b.block)
		case blockResult:
			c.result(b)
		}
	}
}

func (c *counter) call(b block) {
	switch b.Name {
	case toolAsk:
		c.asks[b.ID] = true
	case toolBash:
		command := b.Input.call(b.ID, b.Name).Command()
		c.command(b.ID, command)
	}
}

func (c *counter) result(b factBlock) {
	if b.Failed {
		return
	}
	if c.asks[b.CallID] {
		c.answered[b.CallID] = true
	}
	text := b.Content.text
	if !b.Content.plain {
		text = strings.Join(texts(b.Content.blocks), "\n")
	}
	c.output(b.CallID, text)
}

func (c *counter) output(id, text string) {
	for _, m := range reviewed.FindAllStringSubmatch(text, -1) {
		c.answered[m[1]] = true
	}
	if !c.creates[id] {
		return
	}
	if links := made.FindAllString(text, -1); len(links) > 0 {
		add(&c.facts.PRs, links[len(links)-1])
	}
}

func flag(name *regexp.Regexp, args string) string {
	m := name.FindStringSubmatch(args)
	if m == nil {
		return ""
	}
	return strings.Trim(m[1], `'"`)
}

// add puts a value into a list that does not have it yet.
func add(list *[]string, value string) {
	if !slices.Contains(*list, value) {
		*list = append(*list, value)
	}
}

func (c *counter) command(id, command string) {
	for _, m := range revmux.FindAllStringSubmatch(strings.ReplaceAll(command, "\\\n", " "), -1) {
		if round := [2]string{flag(taskFlag, m[1]), flag(runFlag, m[1])}; round[0] != "" && round[1] != "" {
			c.rounds[round] = true
		}
	}
	if creates.MatchString(command) {
		c.creates[id] = true
	}
}
