package review

import (
	"errors"
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
)

var (
	markdownPath = regexp.MustCompile(`(?i)\.(?:md|markdown)$`)
	// picture is the start of a picture in markdown, ![text]( or ![text][.
	picture = regexp.MustCompile(`!\[[^\]\n]*\][(\[]`)
	// dataPicture is a picture in markdown that has its bytes in its address, as data:image/png;base64,....
	dataPicture = regexp.MustCompile(`!\[[^\]\n]*\]\(<?data:[^)\n]*\)`)
	// markup is a tag of HTML, or a script or a style with all that is in it.
	markup = regexp.MustCompile(`(?is)<script\b.*?</script>|<style\b.*?</style>|<[^>]*>`)
	// sizeCard is a card whose first word is "size", with any signs before it such as **.
	sizeCard = regexp.MustCompile(`(?i)^[^\p{L}\p{N}_]*size\b`)
	// sizeLine is a line of a card about the size of a change: of "tests: +59 -0 in 1 file" the groups are tests and +59 -0.
	sizeLine = regexp.MustCompile("(?i)\\b(code|tests|total)[*`]*:[*`\\s]*(\\+\\d+(?: [-\u2212]\\d+)?)")
)

// Text is what a review is about, which never changes while it is open: its text and the cards pinned to it. So it is
// made once for each review, and what it gives is shared and not to be changed.
type Text struct {
	// Words is the text under review: a document as it is, a page without its markup, of a diff the changed lines.
	Words string
	// Pinned are the texts of all cards.
	Pinned []string

	cards     int
	questions []Card
	asks      []Ask // the questions a card on the page can show in full
	size      string
}

// NewText takes the reply of `review.show` that was asked for with the content.
func NewText(s Shown) (*Text, error) {
	if s.Kind == "" || s.Content == nil {
		return nil, errors.New("the reply has no text under review")
	}
	res := &Text{cards: len(s.Cards), Pinned: make([]string, 0, len(s.Cards))}
	for _, c := range s.Cards {
		if err := c.check(); err != nil {
			return nil, err
		}
		res.Pinned = append(res.Pinned, c.Text)
		if c.Kind == cardQuestion {
			res.questions = append(res.questions, c)
		}
	}
	changed := []file{}
	switch s.Kind {
	case kindDiff:
		changed = filesIn(*s.Content)
		res.Words = wordsOf(changed)
	case kindHTML:
		res.Words = strings.Join(strings.Fields(html.UnescapeString(markup.ReplaceAllString(*s.Content, " "))), " ")
	default:
		source := strings.ReplaceAll(*s.Content, "\r\n", "\n")
		// a document can hold its pictures as data
		res.Words = dataPicture.ReplaceAllString(source, "")
		// a question about a picture is judged by the picture, which the card does not have
		if markdownPath.MatchString(s.Path) && !s.Pictures && !picture.MatchString(source) {
			res.asks = asksOn(source, res.questions)
		}
	}
	res.size = res.sizeOf(changed)
	return res, nil
}

func (c Card) check() error {
	if c.ID == "" || c.Kind == "" {
		return errors.New("the reply has a card without id or kind")
	}
	for _, o := range c.Options {
		if o.Label == "" {
			return fmt.Errorf("the reply has an option without a label on card %s", c.ID)
		}
	}
	return nil
}

func asksOn(source string, questions []Card) []Ask {
	res := make([]Ask, 0, len(questions))
	for _, q := range questions {
		ask := Ask{
			ID:      q.ID,
			Text:    q.Text,
			About:   contextOf(source, q.Anchor.Lines),
			Multi:   q.Multi,
			Options: make([]Choice, 0, len(q.Options)),
		}
		for _, o := range q.Options {
			ask.Options = append(ask.Options, Choice{Text: o.Label, Note: o.Description, Best: o.Recommended})
		}
		res = append(res, ask)
	}
	return res
}

// sizeOf is the size of the work a draft would ship, as its size card has it, else that of the diff or of the text.
func (t *Text) sizeOf(changed []file) string {
	for _, text := range t.Pinned {
		if size := shippedSize(text); size != "" {
			return size
		}
	}
	if len(changed) > 0 {
		added, removed := 0, 0
		for _, f := range changed {
			for _, line := range f.lines {
				if line[0] == '+' {
					added++
				} else {
					removed++
				}
			}
		}
		return fmt.Sprintf("%s, +%d \u2212%d", counted(len(changed), "changed file"), added, removed)
	}
	if words := len(strings.Fields(t.Words)); words > 0 {
		return counted(words, "word")
	}
	return ""
}

// shippedSize is the size a card tells, "" for a card about something else.
func shippedSize(card string) string {
	if !sizeCard.MatchString(card) {
		return ""
	}
	sizes, order := map[string]string{}, []string{}
	for _, m := range sizeLine.FindAllStringSubmatch(card, -1) {
		kind, lines := strings.ToLower(m[1]), strings.ReplaceAll(m[2], "-", "\u2212")
		if !strings.ContainsAny(lines, "123456789") {
			continue
		}
		if _, ok := sizes[kind]; !ok && kind != "total" {
			order = append(order, kind)
		}
		sizes[kind] = lines
	}
	if len(order) == 0 {
		// a total of code and tests together says little, so it stands only for a change with neither, as of docs
		return sizes["total"]
	}
	parts := make([]string, 0, len(order))
	for _, kind := range order {
		parts = append(parts, kind+" "+sizes[kind])
	}
	return strings.Join(parts, ", ")
}

func counted(n int, what string) string {
	if n > 1 {
		what += "s"
	}
	return strconv.Itoa(n) + " " + what
}
