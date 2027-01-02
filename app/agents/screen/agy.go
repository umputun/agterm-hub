package screen

import "regexp"

const surveyLines = 10

var (
	agyAsksRow = pattern(`^\s*Question \d+/\d+: `)
	// it stands in place of the box, so no rule of a box is under it
	agySurvey = regexp.MustCompile(`(?m)^ *\[1\] Good +\[2\] Fine +\[3\] Bad +\[0\] Skip *\n[^─]*\z`)
)

// agyAsked is the question right over the options, without its number.
func agyAsked(above []string) string {
	return words(agyAsksRow.ReplaceAllString(lastAsked(above, agyAsksRow), ""))
}

func (v view) agySurvey() bool { return agySurvey.MatchString(string(v)) }
