// Package screen reads the dialogs of coding agents from the text of a terminal, and answers them with keys.
//
// Some questions come with no hook: whether to trust a folder, most permissions, a plan to approve, all dialogs of an
// agent the hub has no hooks in. They stand only on the screen. This package finds them there, tells the page what is
// asked, and gives the answer of the user with keys.
//
// # How it is used
//
// There is one Driver for a window. Read says what an agent in a pane asks, as a Prompt: a question, a command to
// permit, or any other dialog, which can come with a card. Answer, Permit and Press give the answer, and Close closes a
// dialog without one. Typing tells whether somebody has words in the box of the agent, so that its session is not
// closed over them.
//
// The danger is a key that reaches something else than what the user saw. So each answer names the dialog it is for,
// and the screen is read again before it is given. A reply in words is typed only into the field of that dialog, when
// it is empty, and sent only when the field holds exactly that reply.
//
// # What it leaves to others
//
// It gets the terminal and the turns through the interfaces Terminal and Turns, and knows neither agterm nor the log of
// an agent. Most of what is about one agent alone is in the file named after it. Who may give an answer is decided by
// board/questions.
package screen
