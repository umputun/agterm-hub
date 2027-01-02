package ctl

import (
	"errors"

	"github.com/jessevdk/go-flags"
)

// Adding is the command line of add.
type Adding struct {
	Source  string `long:"from" value-name:"PROGRAM" description:"the program that opened the session. Its task stays out of sight until it needs the user"`
	Session string `long:"session" value-name:"ID" description:"the session in agterm, the calling one by default"`
	Handoff bool   `long:"handoff" description:"the session is a companion made for this work just now, and closes after its result"`
	Args    struct {
		Title string `positional-arg-name:"TITLE" description:"a short name of the work"`
	} `positional-args:"yes" required:"yes"`
}

// ParseAdding reads the command line of add. A call for help is a flags.Error with the usage in it.
func ParseAdding(args []string) (Adding, error) {
	var opts Adding
	parser := flags.NewNamedParser("agterm-hub", flags.HelpFlag|flags.PassDoubleDash)
	command, err := parser.AddCommand(Add, "Put a session on the page as a task", "", &opts)
	if err != nil {
		return opts, err //nolint:wrapcheck // the tags are fixed
	}
	command.ArgsRequired = true
	rest, err := parser.ParseArgs(append([]string{Add}, args...))
	if err == nil && len(rest) > 0 {
		err = errors.New("the title is one word for a shell, so put it in quotes")
	}
	return opts, err
}
