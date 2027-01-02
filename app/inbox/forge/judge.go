package forge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"text/template"
	"time"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/proc"
)

// who judges
const (
	judgeSame   = "same"
	judgeClaude = "claude"
	judgeCodex  = "codex"
	judgeAgy    = "agy"
	judgeLocal  = "local"
	judgeJev    = "jev"
	judgeRules  = "rules"
)

// names of the texts the judges go by
const (
	textGitHub = "texts/judge-github.md"
	textGitLab = "texts/judge-gitlab.md"
	textJev    = "texts/judge-jev.yaml"
)

//go:generate moq -out mocks/asker.go -pkg mocks -skip-ensure -fmt goimports . Asker

const (
	agentLimit = 3 * time.Minute
	jevAtOnce  = 16
	// after so many failures in a row the rest of a check is not asked for: the judge is missing, signed out or down
	judgeGivesUp = 3
)

// assessor answers with JSON about an item on its input. Its tools are off as far as it lets them be: strangers wrote
// what it reads.
type assessor interface {
	ask(ctx context.Context, payload []byte) (json.RawMessage, error)
	// goesBy is all an answer depends on beside the item: who judges, with which model and by which texts
	goesBy() string
}

// Asker is an agent of the user that answers one question, with its tools off as far as it lets them be.
type Asker interface {
	// Ask gives the answer as JSON by the schema of the prompt.
	Ask(ctx context.Context, p agents.Prompt) ([]byte, error)
}

// agent has an agent of the user judge by a text and a schema.
type agent struct {
	asker  Asker
	name   string
	model  string // "" for its default
	prompt string
	schema string
}

func (a agent) goesBy() string {
	return strings.Join([]string{a.name, a.model, a.prompt, a.schema}, "\x00")
}

func (a agent) ask(ctx context.Context, payload []byte) (json.RawMessage, error) {
	said, err := a.asker.Ask(ctx, agents.Prompt{
		Text:   a.prompt,
		Input:  payload,
		Schema: a.schema,
		Model:  a.model,
		Limit:  agentLimit,
	})
	if err != nil {
		return nil, fmt.Errorf("ask %s: %w", a.name, err)
	}
	return said, nil
}

// judge asks one assessor about items for as long as a check runs. An answer is kept until the item or what the judge goes
// by changes.
type judge struct {
	items  *items
	name   string   // for the user
	model  assessor // nil for the rules, which need none
	places chan struct{}
	failed atomic.Int32 // in a row
}

// answer is what a judge said of an item.
type answer struct {
	JSON   json.RawMessage
	Failed error // why this is an earlier answer, or none
	Same   bool  // the earlier answer is about exactly this item, only by another judge or other rules
}

// assess is what the judge says of an item, in answer.Failed why it could not, then with what it said last if that is
// kept. valid tells why an answer cannot be used.
func (j *judge) assess(ctx context.Context, item string, payload any, valid func(json.RawMessage) error) (answer, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return answer{}, fmt.Errorf("write an item for its judge: %w", err)
	}
	text, rules := checksum(string(data)), checksum(j.model.goesBy())
	last, err := j.items.verdict(ctx, item)
	if err != nil {
		return answer{}, err
	}
	if last.Text == text && last.Rules == rules {
		return answer{JSON: json.RawMessage(last.Verdict)}, nil
	}
	said, err := j.asked(ctx, data, valid)
	if ctx.Err() != nil {
		return answer{}, fmt.Errorf("ask the judge: %w", ctx.Err())
	}
	if err != nil {
		log.Printf("[WARN] %s was not judged: %s", item, proc.Tail(err))
		res := answer{Failed: err, Same: last.Text == text}
		// the text of a judge can be of another version
		if last.Verdict != "" && valid(json.RawMessage(last.Verdict)) == nil {
			res.JSON = json.RawMessage(last.Verdict)
		}
		return res, nil
	}
	return answer{JSON: said}, j.items.keepVerdict(ctx, kept{
		Item:    item,
		Text:    text,
		Rules:   rules,
		Verdict: string(said),
	})
}

func (j *judge) asked(ctx context.Context, data []byte, valid func(json.RawMessage) error) (json.RawMessage, error) {
	select {
	case j.places <- struct{}{}:
		defer func() { <-j.places }()
	case <-ctx.Done():
		return nil, fmt.Errorf("wait for the judge: %w", ctx.Err())
	}
	if j.failed.Load() >= judgeGivesUp {
		return nil, errJudge
	}
	said, err := j.model.ask(ctx, data)
	if err != nil {
		j.failed.Add(1)
		return nil, fmt.Errorf("ask the judge: %w", err)
	}
	j.failed.Store(0)
	if err = valid(said); err != nil {
		return nil, fmt.Errorf("the answer of the judge cannot be used: %w", err)
	}
	return said, nil
}

func checksum(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// filled is a replaceable text with these values in it.
func filled(text string, values any) (string, error) {
	parsed, err := template.New("").Option("missingkey=error").Parse(text)
	if err != nil {
		return "", fmt.Errorf("read a text for the judge: %w", err)
	}
	var out strings.Builder
	if err = parsed.Execute(&out, values); err != nil {
		return "", fmt.Errorf("fill a text for the judge: %w", err)
	}
	return out.String(), nil
}
