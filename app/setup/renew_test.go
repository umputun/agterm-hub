package setup

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/config"
)

func TestSetup_RenewAsksEachAgentWhateverItsRole(t *testing.T) {
	d := newDesk(t)
	d.Version = "1.2.0"
	d.install()
	require.NoError(t, d.Renew(t.Context()))
	d.settings, d.Program, d.Version = config.Settings{}, d.Program+"-2", "1.3.0"
	require.NoError(t, d.Renew(t.Context()))
	assert.Equal(t, "for "+d.Program, d.text(d.robot.path()))

	d.put(d.robot.path(), "mine")
	d.Program, d.Version = d.Program+"-3", "1.4.0"
	require.NoError(t, d.Renew(t.Context()))
	assert.Equal(t, "mine", d.text(d.robot.path()))
	assert.Equal(t, []string{d.robot.path()}, d.Edited())
	require.NoError(t, d.Keep())
	assert.Empty(t, d.Edited())
}
