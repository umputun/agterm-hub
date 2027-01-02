// Package transcript reads the logs Claude Code writes, files of JSON lines that are named by their conversation.
//
// The hooks say that something happened and not what was said, so the last words of a session and what a task cost are
// only here.
//
// # How it is used
//
// Reader.Turn gives the current or last turn of a log. A round of the hub asks for it again and again, so Reader keeps
// what it has read and goes on from there. ReadFacts goes over whole logs for the time of one task and collects how it
// went: the PRs, the rounds of review, the models, the tokens. Skills and Cwd find the skills of a session and the
// folder it was in, and Find the file of a conversation.
//
// The format is not documented and changes, so a line that is not understood is passed over and never an error. The
// package only reads, and it knows nothing of the record.
package transcript
