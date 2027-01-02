package screen

import "regexp"

const surveyLines = 10

var (
	// agyAsksRow is the start of a question of agy, "Question 1/3: ".
	agyAsksRow = pattern(`^\s*Question \d+/\d+: `)
	// agySurvey is the row "[1] Good [2] Fine [3] Bad [0] Skip" of a survey. It stands in place of the box, so no rule
	// of a box is under it.
	agySurvey = regexp.MustCompile(`(?m)^ *\[1\] Good +\[2\] Fine +\[3\] Bad +\[0\] Skip *\n[^─]*\z`)
)

// agyAsked is the question right over the options, without its number.
func agyAsked(above []string) string {
	return words(agyAsksRow.ReplaceAllString(lastAsked(above, agyAsksRow), ""))
}

func (v view) agySurvey() bool { return agySurvey.MatchString(string(v)) }
