// Package agtermtest is a stand-in for agterm in tests.
//
// It listens on a Unix socket, keeps windows, sessions, panes and reviews in memory, and answers commands as agterm
// does. It draws nothing and starts no program.
//
// It exists because the hub does little without a terminal, and no test may touch the agterm of the user. The tests of
// the packages use it with the real client, and those of the page with the whole program.
//
// Start opens one that ends with its test. A test puts sessions into it, gives a pane a text to show, and looks at what
// was asked of it. A Fault has a command fail. Unlike agterm it refuses an argument it does not know, so that a wrong
// name fails a test.
package agtermtest
