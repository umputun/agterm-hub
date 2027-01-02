// Package agents says what the hub wants of a coding agent, whichever one it is.
//
// An agent is a program such as Claude Code that works in a terminal. The hub has to start it there, learn how its
// turns go, send it texts, answer its questions and read what it did. Each agent does all of this in its own way. The
// interface Agent names these wishes without a word about the way, and the other types here are what goes in and out of
// it: a Launch, a Turn, a Question, the Facts of finished work.
//
// # Why it exists
//
// The rest of the hub would otherwise ask at every step which agent it talks to. With this package it asks the
// Registry, and a new agent is a new package under this one that app/hub puts together with the others.
//
// # How it is used
//
// app/hub makes each agent that can work on tasks and puts them into a Registry. The others get that and look up an
// agent in one of these ways:
//
//   - Get and Of take the name that the record has for a task or a supervisor.
//   - Running takes the arguments of a process, to tell who is in a pane.
//   - In takes a pane, to tell whose conversation is there.
//
// An agent that is only asked one question and works on no task needs no Agent. It is a Headless in its package, which
// takes a Prompt of this one.
//
// # What it leaves to others
//
// What is true for one agent alone, such as its config folder or a key of its hooks, stays in its package. What its
// dialogs look like is in agents/screen. Agent is the one interface of the hub that does not stand where it is used,
// since most packages use it whole.
package agents
