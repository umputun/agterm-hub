package updates

import (
	"regexp"
	"slices"
	"strconv"
)

var (
	// released is what a build of a release says of itself, such as v1.2.0-abc1234-20260102T150405.
	released = regexp.MustCompile(`^v(\d{1,9}\.\d{1,9}\.\d{1,9})-[0-9a-f]{7,40}-\d{8}T\d{6}$`)
	// tagged is the tag of a release, such as v1.2.0. Both have the numbers as the group.
	tagged  = regexp.MustCompile(`^v(\d{1,9}\.\d{1,9}\.\d{1,9})$`)
	numbers = regexp.MustCompile(`\d+`)
)

// Release is the version of a released build, such as 1.2.0, and "" of any other one.
func Release(revision string) string {
	if m := released.FindStringSubmatch(revision); m != nil {
		return m[1]
	}
	return ""
}

// Newer says whether a build comes after another one. Only releases are compared: a build of somebody's own neither
// takes the place of another one nor is replaced.
func Newer(revision, than string) bool {
	a, b := Release(revision), Release(than)
	return a != "" && b != "" && after(a, b)
}

func after(version, than string) bool { return slices.Compare(parts(version), parts(than)) > 0 }

func parts(version string) []int {
	res := make([]int, 0, 3)
	for _, one := range numbers.FindAllString(version, -1) {
		n, _ := strconv.Atoi(one)
		res = append(res, n)
	}
	return res
}
