package inbox

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestID_Split(t *testing.T) {
	tests := []struct {
		id     ID
		list   string
		number int64
	}{
		{NewID("forge", 12), "forge", 12},
		{"messages/1", "messages", 1},
		{"", "", 0}, {"forge", "", 0}, {"forge/", "", 0}, {"/5", "", 0}, {"forge/0", "", 0}, {"forge/-5", "", 0},
		{"forge/05", "", 0}, {"forge/5/6", "", 0}, {"forge/five", "", 0}, {"12", "", 0}, {"forge/99999999999999999999", "", 0},
	}
	for _, tt := range tests {
		list, number := tt.id.Split()
		assert.Equal(t, tt.list, list, tt.id)
		assert.Equal(t, tt.number, number, tt.id)
	}
}
