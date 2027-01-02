package rows

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/umputun/agterm-hub/app/review"
)

func TestMaker_KeepTextsForgetsTheReviewsThatEnded(t *testing.T) {
	m := New(Params{})
	m.texts["open"], m.texts["ended"] = &review.Text{}, &review.Text{}
	m.KeepTexts(map[string]bool{"open": true})
	assert.Contains(t, m.texts, "open")
	assert.NotContains(t, m.texts, "ended")
}
