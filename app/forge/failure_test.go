package forge

import (
	"errors"
	"fmt"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/umputun/agterm-hub/app/proc"
)

func TestTold_AMissingOrSignedOutProgramIsNamed(t *testing.T) {
	for _, tc := range []struct {
		err   error
		other shownError
		want  shownError
	}{
		{fmt.Errorf("gh: %w", exec.ErrNotFound), errGitHub, errNoGh},
		{fmt.Errorf("glab: %w", exec.ErrNotFound), errGitLab, errNoGlab},
		{&proc.ExitError{Code: 4}, errRepo, errGhSignedOut},
		{&proc.ExitError{Code: 4}, errGitLab, errGitLab},
		{&proc.ExitError{Code: 1, Errors: "run glab auth login"}, errGitLab, errGlabLogin},
		{&proc.ExitError{Code: 1, Errors: "401 Unauthorized"}, errGitLab, errGlabLogin},
		{&proc.ExitError{Code: 1, Errors: "401"}, errGitHub, errGitHub},
		{&proc.ExitError{Code: 1, Errors: "gh: API rate limit already exceeded for user ID 1."}, errRepo, errLimit},
		{errors.New("merge it"), errRepo, errRepo},
	} {
		assert.Equal(t, error(tc.want), told("x", tc.err, tc.other))
	}
}
