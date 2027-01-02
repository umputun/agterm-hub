package agents

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTurn_ShellIsTheOnlyOpenCall(t *testing.T) {
	shell, other := Call{ID: "a", Command: "make"}, Call{ID: "b"}
	for name, tt := range map[string]struct {
		calls []Call
		ok    bool
	}{
		"none":              {nil, false},
		"a command":         {[]Call{shell}, true},
		"another call":      {[]Call{other}, false},
		"beside it another": {[]Call{shell, other}, false},
		"two commands":      {[]Call{shell, shell}, false},
	} {
		t.Run(name, func(t *testing.T) {
			got, ok := Turn{Calls: tt.calls}.Shell()
			assert.Equal(t, tt.ok, ok)
			if tt.ok {
				assert.Equal(t, shell, got)
			}
		})
	}
}
