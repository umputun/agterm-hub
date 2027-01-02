package forge

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func ticketAt(project, number string, iid int) glIssue {
	one := glIssue{IID: iid}
	one.References.Full = project + "#" + number
	return one
}

func TestMentions_NameExactlyThatIssue(t *testing.T) {
	target := ticketAt("group/app", "5", 5)
	for text, want := range map[string]bool{
		"see group/app#5": true, "see group/app#50": false, "other-group/app#5": false, "see #5": false,
		"https://git.example.com/group/app/-/issues/5": true, "https://git.example.com/group/app/-/work_items/5#note_1": true,
		"https://git.example.com/group/app/-/issues/51": false, "https://other.example.com/group/app/-/issues/5": false,
		"group/app#50 and group/app#5": true,
	} {
		assert.Equal(t, want, mentions(text, "group/site", target, "git.example.com"), text)
	}
	assert.True(t, mentions("see #5", "group/app", target, "git.example.com"))
	assert.False(t, mentions("see site#5", "group/app", target, "git.example.com"))
}
