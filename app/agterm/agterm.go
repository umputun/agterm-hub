// Package agterm is the client of agterm, the terminal that the sessions run in.
//
// agterm has a control socket that takes commands in JSON. Client has a method for each one that the hub uses: read the
// tree of windows, sessions and panes, open and close a session, type into a pane, read a screen, show a page, read and
// submit a review. The types are what goes in and comes out.
//
// # Why it exists
//
// It is the one place that knows the protocol, so a change of agterm is made here alone.
//
// # How it is used
//
// New takes the path of the socket, and a Client is safe for use from several places at once. A command that agterm
// turned down is a RefusedError. NotSentError and UnknownError tell apart whether nothing was done or nobody knows,
// which matters before anything is tried again.
//
// One read of the tree holds the thread that draws the windows, so a round of the hub reads it once.
//
// # What it leaves to others
//
// It knows nothing of tasks or agents. What a session is opened for is known to sessions, and what the tree says about
// an agent to board/live. Each of these names the few methods it needs in an interface of its own. The stand-in for
// tests is agtermtest.
package agterm
