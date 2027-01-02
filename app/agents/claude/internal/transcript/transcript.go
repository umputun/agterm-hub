// Package transcript reads the logs Claude Code writes, one file of JSON lines for each conversation.
//
// The hooks say that something happened and not what was said, so the last words of a session, its open question, and
// how long its work took can only be found here.
//
// # How it is used
//
// Reader.Turn gives the current or last turn of a log. A round of the hub asks for it again and again, so Reader keeps
// what it has read and goes on from there. ReadFacts goes over the whole log of finished work and counts: the time, the
// edits, the PRs. Skills and Cwd find the skills of a session and the folder it was in, and Find the file of a
// conversation.
//
// The format is not documented and changes, so a line that is not understood is passed over and never an error. The
// package only reads, and it knows nothing of tasks.
package transcript
