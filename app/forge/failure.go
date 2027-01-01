package forge

import (
	"errors"
	"os/exec"
	"strings"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/forge/program"
)

// shownError is a failure in words the page shows. It never has a word of a forge or a model, since a stranger can have
// written it.
type shownError string

func (e shownError) Error() string { return string(e) }

const (
	errGitHub      = shownError("GitHub could not be read")
	errGitLab      = shownError("GitLab could not be read")
	errRepo        = shownError("It could not be read")
	errThread      = shownError("Its thread could not be read")
	errJudge       = shownError("It could not be judged")
	errBroke       = shownError("The check failed")
	errNoGh        = shownError("The gh command is not installed")
	errGhSignedOut = shownError("gh is not signed in. Run gh auth login")
	errNoGlab      = shownError("The glab command is not installed")
	errGlabLogin   = shownError("glab is not signed in. Run glab auth login")
	errNoList      = shownError("The list could not be read")
	errLimit       = shownError("GitHub takes no more queries for now")
)

// shown is what the page says of a failure, and other when it is none that has words of its own.
func shown(err error, other shownError) string {
	if own, ok := errors.AsType[shownError](err); ok {
		return own.Error()
	}
	return other.Error()
}

// told logs a failure and gives it words for the page: that of a program which is missing or signed out or of a limit
// that is used up, else other.
func told(what string, err error, other shownError) error {
	log.Printf("[WARN] %s: %s", what, program.Tail(err))
	missing, login := errNoGh, errGhSignedOut
	if other == errGitLab {
		missing, login = errNoGlab, errGlabLogin
	}
	if errors.Is(err, exec.ErrNotFound) {
		return missing
	}
	exit, ok := errors.AsType[*program.ExitError](err)
	if !ok {
		return other
	}
	if other != errGitLab && strings.Contains(exit.Errors, "rate limit") {
		return errLimit
	}
	// gh has a code of its own for that, glab only words
	if other != errGitLab && exit.Code == 4 || other == errGitLab && (strings.Contains(exit.Errors, "glab auth login") || strings.Contains(exit.Errors, "401")) {
		return login
	}
	return other
}
