package tasks

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/umputun/agterm-hub/app/store"
)

const (
	lineMax    = 300
	choicesMax = 4
	stepsMax   = 40
	// SayMax is how much a session says at once, which is one argument of a command.
	SayMax = 8000
)

// ErrUsage is a command with other arguments than it takes.
var ErrUsage = errors.New("usage")

// Text is an argument of 1 to limit characters, without what is blank around it.
func Text(value string, limit int) (string, error) {
	if strings.TrimSpace(value) == "" || utf8.RuneCountInString(value) > limit {
		return "", store.Refuse("A text of 1 to %d characters is needed", limit)
	}
	return strings.TrimSpace(value), nil
}

// Prose is a text for the user. A command is one line, so its line breaks come written as \n.
func Prose(value string, limit int) (string, error) {
	return Text(strings.ReplaceAll(value, `\n`, "\n"), limit)
}

// digits is a number of a task or an entry. 18 digits always fit into an int64.
var digits = regexp.MustCompile(`^\d{1,18}$`)

// Number is an argument that names an entry, a task or a part by its number.
func Number(value string) (int64, error) {
	if !digits.MatchString(value) {
		return 0, store.Refuse("%q is not a number", value)
	}
	return strconv.ParseInt(value, 10, 64) //nolint:wrapcheck // 18 digits always fit
}

// Numbers are several of them.
func Numbers(values ...string) ([]int64, error) {
	res := make([]int64, len(values))
	for i, value := range values {
		n, err := Number(value)
		if err != nil {
			return nil, err
		}
		res[i] = n
	}
	return res, nil
}

var (
	// minutesGiven is 1 to 9999 without a zero in front.
	minutesGiven = regexp.MustCompile(`^[1-9]\d{0,3}$`)
	// leftFlag is --left, whose minutes are the next argument, or --left=20.
	leftFlag = regexp.MustCompile(`^--left(=.*)?$`)
)

// minutesIn takes the minutes of work left out of a report's arguments, 0 for none given.
func minutesIn(args []string) (rest []string, minutes int, err error) {
	rest = slices.Clone(args)
	if at := slices.Index(rest, "--left"); at >= 0 {
		given := ""
		if at+1 < len(rest) {
			given = rest[at+1]
		}
		if minutesGiven.MatchString(given) {
			minutes, _ = strconv.Atoi(given)
			rest = slices.Delete(rest, at, at+2)
		}
	}
	// a second one, or --left=25, would else become a step of the plan
	if slices.ContainsFunc(rest, leftFlag.MatchString) {
		return nil, 0, store.Refuse("--left is the whole minutes of work left, 1 or more, given once as --left 25")
	}
	return rest, minutes, nil
}

// Likely is the likely answers of a question as its line keeps them.
func Likely(choices []string) (string, error) {
	res := make([]string, len(choices))
	for i, choice := range choices {
		text, err := Text(choice, lineMax)
		if err != nil {
			return "", err
		}
		res[i] = strings.ReplaceAll(text, "\n", " ")
	}
	data, err := json.Marshal(res)
	if err != nil {
		return "", fmt.Errorf("keep the likely answers: %w", err)
	}
	return string(data), nil
}

// Recommended is the mark at the end of a recommended answer: "Keep it (recommended)".
var Recommended = regexp.MustCompile(`(?i)\(recommended\)$`)

func isRecommended(choice string) bool { return Recommended.MatchString(strings.TrimSpace(choice)) }

// plainTitle is a title of 1 to 80 letters, digits, spaces and . , : # / ( ) + - _, with a letter, a digit or _ first.
var plainTitle = regexp.MustCompile(`^[\p{L}\p{N}_][\p{L}\p{N}_ .,:#/()+-]{0,79}$`)

// CheckTitle refuses a title that is not one short plain line.
func CheckTitle(value string) error {
	if !plainTitle.MatchString(value) {
		return store.Refuse("TITLE is up to 80 plain characters")
	}
	return nil
}
