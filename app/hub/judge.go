package hub

import (
	"cmp"
	"context"
	"errors"
	"strings"

	"github.com/umputun/agterm-hub/app/inbox/forge"
	"github.com/umputun/agterm-hub/app/inbox/messages"
)

// Judge tries the rules of the user on one item and says what a check would make of it. It needs no server and changes
// nothing.
func Judge(ctx context.Context, p Params, link string) (string, error) {
	opts := forge.Options{
		Run:      p.Run,
		Client:   p.Client,
		Settings: p.forgeSettings(),
		Text:     p.Config.Text,
	}
	said, err := forge.Try(ctx, opts, link)
	if err != nil {
		return "", err //nolint:wrapcheck // for the user
	}
	judge, answer := said.Judge, "It needs nobody"
	if judge == "" {
		judge = "none, since it is clear without one"
	}
	if said.Needs {
		answer = "It needs you"
	}
	if said.Waiting {
		answer = "It waits for others"
	}
	res := "Judge: " + judge + "\n" + answer + ": " + said.Reason
	if said.More != "" {
		res += "\n" + said.More
	}
	return res, nil
}

// TryMessages runs the program that reads the chats, that of the settings when none is given, and says what it brings and
// what is wrong with it. It needs no server, saves nothing and quotes no message.
func TryMessages(ctx context.Context, p Params, program string) (string, error) {
	program = cmp.Or(program, p.Config.Settings().MessagesCommand)
	if program == "" {
		return "", errors.New("no program is set. Name one, or put it into the setting messages-command")
	}
	said, err := messages.Try(ctx, p.Run, program)
	if err != nil {
		return "", errors.New(strings.TrimSpace(said + "\n" + err.Error()))
	}
	return strings.TrimSpace(said), nil
}
