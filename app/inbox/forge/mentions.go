package forge

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/umputun/agterm-hub/app/inbox"
)

// mentions tells if a text on an issue of a project names another issue, "group/project#5". A bare #5 only counts in
// its own project.
func mentions(text, source string, target glIssue, host string) bool {
	project, number := target.project(), strconv.Itoa(target.IID)
	for _, part := range []string{"issues", "work_items"} {
		for _, scheme := range []string{"https", "http"} {
			if names(text, scheme+"://"+host+"/"+project+"/-/"+part+"/"+number, false) {
				return true
			}
		}
	}
	return names(text, project+"#"+number, true) || source == project && names(text, "#"+number, true)
}

var (
	// inPath is a text that ends inside a path or a word, so a name right after it is only a part of a longer one.
	inPath = regexp.MustCompile(`[\w./-]$`)
	// digit is a text that goes on with a digit, so the #1 before it is the start of #12.
	digit = regexp.MustCompile(`^\d`)
)

// names tells if a text has a name that ends with a number, not as the start of a longer one and, with apart, not as
// the end of one either.
func names(text, name string, apart bool) bool {
	for at := 0; ; {
		n := strings.Index(text[at:], name)
		if n < 0 {
			return false
		}
		start, end := at+n, at+n+len(name)
		if !digit.MatchString(text[end:]) && (!apart || !inPath.MatchString(text[:start])) {
			return true
		}
		at = end
	}
}

// references is, for each issue, what was written about it on the user's other issues, by time.
func references(threads []glThread, host string) [][]inbox.Reference {
	res := make([][]inbox.Reference, len(threads))
	for t, target := range threads {
		res[t] = []inbox.Reference{}
		for s, source := range threads {
			if s == t {
				continue
			}
			for _, one := range source.texts() {
				if mentions(one.Body, source.issue.project(), target.issue, host) {
					res[t] = append(res[t], inbox.Reference{
						Source: source.issue.References.Full,
						URL:    source.issue.url(host),
						At:     one.At,
						Author: one.Author,
						Body:   one.Body,
					})
				}
			}
		}
		slices.SortStableFunc(res[t], func(a, b inbox.Reference) int { return byStamp(a.At, b.At) })
	}
	return res
}
