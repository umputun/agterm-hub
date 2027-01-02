package forge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

//go:generate moq -out mocks/doer.go -pkg mocks -skip-ensure -fmt goimports . Doer

// Doer sends a request over HTTP. An *http.Client is one.
type Doer interface {
	Do(req *http.Request) (*http.Response, error)
}

const (
	jevURL   = "https://api.typesafe.ai/v1/systemone"
	jevModel = "jev-1.13.0" // the limits of the questions are tuned for it, and an alias moves
	// goes up with each change of what the code makes of the answers, or kept verdicts would stay as they are
	jevReading = "2"
	jevLimit   = 15 * time.Second
	jevTries   = 2
	jevBytes   = 4 << 20
	keyBytes   = 4 << 10

	statusOverloaded = 529
)

const (
	errNoKey  = shownError("jev has no key. Set jev-key-file to a file that holds it")
	errBadKey = shownError("jev did not take its key")
)

// jev is a service that answers fixed questions about an item. The words of the item are sent there.
type jev struct {
	client  Doer
	keyFile string
	home    string
	model   string
	text    string // the file of the questions
	sheet   sheet
	gitlab  bool // the item is a ticket and not a candidate
}

func (j jev) goesBy() string {
	return strings.Join([]string{judgeJev, jevReading, j.model, j.text, strconv.FormatBool(j.gitlab)}, "\x00")
}

func (j jev) ask(ctx context.Context, payload []byte) (json.RawMessage, error) {
	if j.gitlab {
		var t ticketText
		if err := unmarshal(payload, &t); err != nil {
			return nil, err
		}
		questions, err := j.sheet.ticketQuestions(t)
		if err != nil {
			return nil, err
		}
		answers, err := j.answers(ctx, j.sheet.ticketView(t), questions)
		if err != nil {
			return nil, err
		}
		return written(j.sheet.ticket(t, answers))
	}
	var c candidate
	if err := unmarshal(payload, &c); err != nil {
		return nil, err
	}
	questions, err := j.sheet.questions(c)
	if err != nil {
		return nil, err
	}
	answers, err := j.answers(ctx, j.sheet.view(c), questions)
	if err != nil {
		return nil, err
	}
	return written(j.sheet.verdict(c, answers))
}

func written(value any) (json.RawMessage, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("write an answer of jev: %w", err)
	}
	return data, nil
}

// replies are the answers of jev by the id of the question.
type replies map[string]reply

type reply struct {
	Type       string   `json:"type"`
	Choice     string   `json:"choice"`
	Noul       *float64 `json:"noul"`
	Confidence float64  `json:"confidence"`
}

func (r replies) choice(id string) string { return r[id].Choice }

// likely is how likely a yes is, and other for a question that was not asked.
func (r replies) likely(id string, other float64) float64 {
	if one := r[id].Noul; one != nil {
		return *one
	}
	return other
}

// answers asks all questions about an item in one request, and once more when the service says that it is busy.
func (j jev) answers(ctx context.Context, state view, questions map[string]question) (replies, error) {
	key, err := j.key()
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(struct {
		Model     string              `json:"model"`
		State     view                `json:"state"`
		Questions map[string]question `json:"questions"`
	}{j.model, state, questions})
	if err != nil {
		return nil, fmt.Errorf("write a question for jev: %w", err)
	}
	for try := 1; ; try++ {
		found, wait, err := j.post(ctx, body, key)
		if err == nil {
			return found, check(found, questions)
		}
		if wait == 0 || wait > jevLimit || try == jevTries {
			return nil, err
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, fmt.Errorf("wait for jev: %w", ctx.Err())
		}
	}
}

// HasKey tells whether the setting for the key of jev names a file that can hold one.
func HasKey(file, home string) bool {
	info, err := os.Stat(homed(file, home))
	// anything else, such as a pipe or a device, could be read without an end
	return err == nil && info.Mode().IsRegular() && info.Size() <= keyBytes
}

// key is what stands in the file of the settings.
func (j jev) key() (string, error) {
	if !HasKey(j.keyFile, j.home) {
		return "", errNoKey
	}
	data, err := os.ReadFile(homed(j.keyFile, j.home))
	key := strings.TrimSpace(string(data))
	if err != nil || key == "" {
		return "", errNoKey
	}
	return key, nil
}

// post is one request, with the time after which it can be sent again, 0 for never.
func (j jev) post(ctx context.Context, body []byte, key string) (found replies, wait time.Duration, err error) {
	ctx, cancel := context.WithTimeout(ctx, jevLimit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, jevURL, bytes.NewReader(body))
	if err != nil {
		return nil, 0, fmt.Errorf("ask jev: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := j.client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("ask jev: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, 0, errBadKey
	case http.StatusTooManyRequests, statusOverloaded:
		wait = time.Second / 2
		if after, parseErr := strconv.ParseFloat(resp.Header.Get("Retry-After"), 64); parseErr == nil && after > 0 {
			wait = time.Duration(after * float64(time.Second))
		}
		return nil, wait, fmt.Errorf("jev is busy: %d", resp.StatusCode)
	default:
		// the body can repeat the item, which must not get into the log
		return nil, 0, fmt.Errorf("jev answered %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, jevBytes))
	if err != nil {
		return nil, 0, fmt.Errorf("read the answer of jev: %w", err)
	}
	var answer struct {
		Answers replies `json:"answers"`
	}
	if json.Unmarshal(data, &answer) != nil {
		return nil, 0, errors.New("the answer of jev is no JSON")
	}
	return answer.Answers, 0, nil
}

// check refuses an answer that is missing or out of range, or it would count as a no.
func check(found replies, questions map[string]question) error {
	for _, id := range sorted(questions) {
		q, one := questions[id], found[id]
		ok := one.Type == q.Type
		if q.Type == typeChoice {
			ok = ok && q.Criteria.has(one.Choice)
		} else {
			ok = ok && one.Noul != nil && *one.Noul >= 0 && *one.Noul <= 1
		}
		if !ok {
			return fmt.Errorf("jev gave no answer to %s", id)
		}
	}
	return nil
}

// words of the next step by the name jev gives it.
var steps = map[string]string{
	"answer": "answer", "decide": "decide", "review": "review", "fix": "investigate or fix", "ship": "merge or release",
	"submit": "submit the promised change", "update": "update the PR", "verify": "test or confirm",
}

const cannotTell = "The judge could not tell what is next"

// lacking is what a judge would have to know, by the name jev gives it.
var lacking = map[string]string{
	"cut_off": "A post is cut off where it matters", "reference": "What became of an item it names is not known", "addressee": "It is not clear who is asked",
}

var (
	openKinds    = []string{"request", "failure", "decision"}
	pendingKinds = []string{"promise", "delegates"}
	closedBy     = []string{"settled", "declined", "delegated"}
	endedBy      = []string{"settled", "declined"} // handing work on does not end it
)

const onHold = "hold"

// owner is who makes the next move. An unanswered request to the user or a promise of his comes first, then what a
// contributor still owes, then what the kind of item and the whole thread say.
func (s sheet) owner(c candidate, r replies) string {
	if r.choice("owner") == "cannot_tell" {
		return "cannot_tell"
	}
	if c.updateDue() && r.likely("separate_ask", 1) < s.Limits.Yes {
		return byContributor
	}
	humans := c.humans()
	mine := c.mine(humans)
	last := mine >= 0 && mine == len(humans)-1
	// "I will merge it after 2.0" reads as a promise too, but it is a hold
	promised := last && r.likely("maint_promise", 0) > s.Limits.Yes && r.choice("hold") != "held"
	if promised || s.asked(c, r) {
		return byMaintainer
	}
	if c.Bucket == ownPRs {
		return s.ofOwnPR(c, r)
	}
	if r["effect"].Confidence > s.Limits.Yes {
		switch r.choice("effect") {
		case "needs_followup":
			return byMaintainer
		case "contributor_work":
			return byContributor
		}
	}
	pending := r.likely("contributor_pending", 0) > s.Limits.Yes && r.stands(pendingKinds, endedBy, func(string) bool { return true })
	if c.updateDue() || pending {
		return byContributor
	}
	return s.byThread(c, r)
}

// byThread is who has the next step when no entry by itself says so: what the kind of item says, unless the thread as a
// whole says something else. Answers to questions of the user ask nothing, and still the next step can be his.
func (s sheet) byThread(c candidate, r replies) string {
	who, whole := s.byBucket(c, r), r.choice("owner")
	sure := r["owner"].Confidence >= s.Limits.Sure && !c.Truncated
	if c.Bucket == authorUpdates && whole == byContributor && sure {
		return whole
	}
	if who != "nobody" || !c.othersLast() {
		return who
	}
	if whole != byMaintainer && !sure {
		return "cannot_tell"
	}
	return whole
}

// asked is whether somebody still waits for an answer of the user.
func (s sheet) asked(c candidate, r replies) bool {
	humans := c.humans()
	since := []string{openingID}
	for _, one := range humans {
		since = append(since, one.ID)
	}
	mine := c.mine(humans)
	if mine < 0 && s.older(r) {
		return true
	}
	// what came before his latest entry is covered by the question about the replies to it. Counted again, each new
	// comment would open every old proposal
	since = since[mine+1:]
	return r.stands(openKinds, closedBy, func(id string) bool { return slices.Contains(since, id) && !c.wrote(id) })
}

// older is whether something in the part of the thread that jev does not get is still open.
func (s sheet) older(r replies) bool { return r.likely("older_open", 0) > s.Limits.Yes }

// wrote is whether an entry is of the user himself.
func (c candidate) wrote(id string) bool {
	if id == openingID {
		return c.ownOpening()
	}
	return slices.ContainsFunc(c.humans(), func(one judged) bool { return one.ID == id && one.Author == c.Login })
}

// ofOwnPR is who has the next step on a PR of the user that nobody waits for his answer on.
func (s sheet) ofOwnPR(c candidate, r replies) string {
	held := r.choice("hold") == "held"
	// a hold written after a request does not answer it
	asks := s.older(r) || r.stands(openKinds, closedBy, func(id string) bool { return !c.wrote(id) })
	switch {
	case r.choice("hold") == "own_work" || held && asks:
		return byMaintainer
	case r.stands([]string{"delegates"}, endedBy, c.wrote):
		return byContributor
	case held:
		return onHold
	}
	return byMaintainer
}

// byBucket is who has the next step when nothing in the thread says so.
func (s sheet) byBucket(c candidate, r replies) string {
	switch c.Bucket {
	case unreviewedPRs, authorUpdates, approvedOpen, reviewedCommits:
		return byMaintainer
	case unreviewed, assignedIssues:
		if c.Bucket == unreviewed && c.role() == roleTeam || r.likely("resolved", 0) > s.Limits.Yes {
			return "nobody"
		}
		return byMaintainer
	default:
		return "nobody"
	}
}

// stands is whether one of these entries is of such a kind and nothing later ended it in one of these ways.
func (r replies) stands(kinds, ends []string, which func(id string) bool) bool {
	for name, one := range r {
		id, ok := strings.CutPrefix(name, "kind_")
		if ok && which(id) && slices.Contains(kinds, one.Choice) && !slices.Contains(ends, r.choice("handled_"+id)) {
			return true
		}
	}
	return false
}

func (s sheet) verdict(c candidate, r replies) verdict {
	unsettled := func(reason string) verdict { return verdict{Verdict: "uncertain", Reason: reason, Unsettled: reason} }
	var act string
	owner := s.owner(c, r)
	switch owner {
	case "cannot_tell":
		if fact := lacking[r.choice("missing")]; fact != "" {
			return unsettled(fact)
		}
		return unsettled(cannotTell)
	case "nobody":
		basis := r.choice("basis")
		if basis == noneOfThem {
			return unsettled(cannotTell)
		}
		evidence := openingID
		if humans := c.humans(); len(humans) > 0 {
			evidence = humans[len(humans)-1].ID
		}
		// it holds only for the entry that names what landed, and the user can have written after that
		if basis == dropHandoff {
			evidence, _ = c.latest()
		}
		return verdict{Verdict: "drop", Reason: basis, DropBasis: basis, Evidence: evidence}
	case onHold:
		return verdict{
			Verdict: "keep",
			OwedBy:  byContributor,
			Action:  "merge once the wait is over",
			Reason:  "you put it on hold: merge once the wait is over",
		}
	case byMaintainer:
		act = steps[r.choice("act_maintainer")]
		if c.Bucket == reviewedCommits {
			return verdict{
				Verdict: "keep",
				OwedBy:  owner,
				Action:  "review",
				Reason:  "review new commits since your last comment or review",
			}
		}
		// to finish an own PR is what is left when nothing else is
		if c.Bucket == ownPRs && act == "" {
			act = steps["ship"]
		}
	default:
		act = steps[r.choice("act_contributor")]
		if c.updateDue() {
			act = steps["update"]
		}
	}
	if act == "" {
		return unsettled(cannotTell)
	}
	if owner == byMaintainer {
		return verdict{Verdict: "keep", OwedBy: owner, Action: act, Reason: act}
	}
	return verdict{Verdict: "keep", OwedBy: owner, Action: act, Reason: "waiting on contributor: " + act}
}
