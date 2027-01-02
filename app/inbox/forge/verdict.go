package forge

import (
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
)

// verdictSchema is flat, with a value for each field, since not every model takes a choice between shapes.
const verdictSchema = `{"type":"object","additionalProperties":false,
"required":["verdict","reason","dropBasis","evidence","owedBy","action","unsettled"],"properties":{
"verdict":{"type":"string","enum":["keep","drop","uncertain"]},"reason":{"type":"string"},
"dropBasis":{"type":"string","enum":["","thanks","informational","already_handled","completed_handoff","no_request"]},
"evidence":{"type":"string"},"owedBy":{"type":"string","enum":["","maintainer","contributor"]},
"action":{"type":"string"},"unsettled":{"type":"string"}}}`

const (
	byMaintainer  = "maintainer"
	byContributor = "contributor"
	dropHandoff   = "completed_handoff"
	openingID     = "opening"
)

var ordinaryDrops = []string{"thanks", "informational", "already_handled", "no_request"}

// verdict is what a judge says of an item at GitHub.
type verdict struct {
	Verdict   string `json:"verdict"`
	Reason    string `json:"reason"`
	DropBasis string `json:"dropBasis"`
	Evidence  string `json:"evidence"` // the entry a drop rests on
	OwedBy    string `json:"owedBy"`
	Action    string `json:"action"`
	Unsettled string `json:"unsettled"`
}

// verdictOn reads an answer about a candidate, and says why one cannot be used.
func verdictOn(c candidate, answer json.RawMessage) (verdict, error) {
	var v verdict
	if err := json.Unmarshal(answer, &v); err != nil {
		return verdict{}, errors.New("no verdict")
	}
	switch v.Verdict {
	case "keep":
		return v, v.checkKeep()
	case "uncertain":
		if strings.TrimSpace(v.Unsettled) == "" {
			return v, errors.New("uncertain names no unsettled fact")
		}
		return v, v.checkReason()
	case "drop":
		return v, v.checkDrop(c)
	}
	return v, errors.New("invalid verdict")
}

func (v verdict) checkKeep() error {
	if v.OwedBy != byMaintainer && v.OwedBy != byContributor {
		return errors.New("keep names no owner")
	}
	if strings.TrimSpace(v.Action) == "" {
		return errors.New("keep names no action")
	}
	return v.checkReason()
}

func (v verdict) checkReason() error {
	if strings.TrimSpace(v.Reason) == "" {
		return errors.New("missing reason")
	}
	if strings.Contains(v.Reason, "\n") {
		return errors.New("multiline reason")
	}
	return nil
}

func (v verdict) checkDrop(c candidate) error {
	if !slices.Contains(c.AllowedDrops, v.DropBasis) {
		return errors.New("drop basis not allowed for candidate")
	}
	text := c.Body
	if v.Evidence != openingID {
		at := slices.IndexFunc(c.Events, func(e judged) bool { return e.ID == v.Evidence })
		if at < 0 {
			return errors.New("drop evidence not found")
		}
		text = c.Events[at].Body
	}
	if v.DropBasis != dropHandoff {
		return nil
	}
	for token, state := range c.References {
		number := token[strings.LastIndex(token, "#")+1:]
		if state.Status == statusLanded && regexp.MustCompile(`\b`+number+`\b`).MatchString(text) {
			return nil
		}
	}
	return errors.New("handoff not verified complete")
}

const toClose = "decide whether to close it"

// orClose is what is left of a drop when the item is an issue or a PR that somebody else had the last word on: open
// with nothing to do for anybody, it is done or stuck. A discussion is not there to be closed.
func (v verdict) orClose(c candidate) verdict {
	if v.Verdict != "drop" || c.Kind == kindDiscussion || !c.othersLast() {
		return v
	}
	return verdict{
		Verdict: "keep",
		OwedBy:  byMaintainer,
		Action:  toClose,
		Reason:  "nobody has the next step: " + toClose,
	}
}

// next is the step that is owed, for the open item, "" when the reason says it already.
func (v verdict) next() string {
	action := strings.TrimSpace(v.Action)
	if v.Verdict != "keep" || strings.Contains(strings.ToLower(v.Reason), strings.ToLower(action)) {
		return ""
	}
	if v.OwedBy == byMaintainer {
		return "You: " + action
	}
	return "Contributor: " + action
}
