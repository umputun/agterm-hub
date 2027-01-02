package forge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"text/template"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/proc"
)

// who judges
const (
	judgeSame   = "same"
	judgeClaude = "claude"
	judgeCodex  = "codex"
	judgeAgy    = "agy"
	judgeJev    = "jev"
	judgeRules  = "rules"
)

// names of the texts the judges go by
const (
	textGitHub = "texts/judge-github.md"
	textGitLab = "texts/judge-gitlab.md"
	textJev    = "texts/judge-jev.yaml"
)

const (
	agentsAtOnce = 4
	jevAtOnce    = 16
	// after so many failures in a row the rest of a check is not asked for: the judge is missing, signed out or down
	judgeGivesUp = 3
)

// asker answers with JSON about an item on its input. It has no tools: strangers wrote what it reads.
type asker interface {
	ask(ctx context.Context, payload []byte) (json.RawMessage, error)
	// goesBy is all an answer depends on beside the item: who judges, with which model and by which texts
	goesBy() string
}

// judge asks one asker about items for as long as a check runs. An answer is kept until the item or what the judge goes
// by changes.
type judge struct {
	items  *items
	name   string // for the user
	model  asker  // nil for the rules, which need none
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
	return answer{JSON: said}, j.items.keepVerdict(ctx, kept{Item: item, Text: text, Rules: rules, Verdict: string(said)})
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

// lastJSON is the last line of a stream of JSON that fn takes something from.
func lastJSON[T any](out []byte, fn func(line T) json.RawMessage) json.RawMessage {
	var res json.RawMessage
	for line := range bytes.Lines(out) {
		var event T
		if json.Unmarshal(line, &event) != nil {
			continue
		}
		if said := bytes.TrimSpace(fn(event)); len(said) > 0 && !bytes.Equal(said, []byte("null")) && json.Valid(said) {
			res = said
		}
	}
	return res
}
