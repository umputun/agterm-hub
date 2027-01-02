// Package agtermtest is a stand-in for agterm: it listens on a Unix socket, keeps windows, sessions, panes and reviews
// in memory and answers commands as agterm does. It draws nothing and starts no program.
//
// Unlike agterm it refuses an argument it does not know, so that a wrong name fails a test.
package agtermtest
