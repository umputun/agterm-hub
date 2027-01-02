package hub

import (
	"context"

	"github.com/umputun/agterm-hub/app/inbox/forge"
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
