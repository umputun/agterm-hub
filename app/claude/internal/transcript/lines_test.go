package transcript

import (
	"errors"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEachLine(t *testing.T) {
	long := strings.Repeat("x", 200<<10)
	for name, want := range map[string][]string{
		"none": nil, "with a last one that is not whole": {"a\n", "\n", "b"}, "longer than the buffer": {"a\n", long + "\n", "b\n", long + "y\n", "c\n"}, "long and not whole": {"a\n", long},
	} {
		t.Run(name, func(t *testing.T) {
			var got []string
			require.NoError(t, eachLine(strings.NewReader(strings.Join(want, "")), func(line []byte) error {
				got = append(got, string(line))
				return nil
			}))
			assert.Equal(t, want, got)
		})
	}
}

func TestEachLine_Errors(t *testing.T) {
	broken := errors.New("broken")
	require.ErrorIs(t, eachLine(iotest.ErrReader(broken), func([]byte) error { return nil }), broken)
	calls := 0
	require.ErrorIs(t, eachLine(strings.NewReader("a\nb\n"), func([]byte) error { calls++; return broken }), broken)
	assert.Equal(t, 1, calls)
}
