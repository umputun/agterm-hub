// Package screen reads the dialogs of coding agents from the text of a terminal, and answers them with keys.
//
// Some questions come with no hook: whether to trust a folder, most permissions, a plan to approve, all dialogs of an
// agent the hub has no hooks in. They stand only on the screen. This package finds them there, makes the card that the
// page shows, and presses the keys that give the answer the user picked on the page.
//
// # How it is used
//
// There is one Driver for a window. Read says what an agent in a pane asks, as an Ask with a card. Answer, Permit,
// Press and Close send the keys for it. Typing tells whether somebody has words in the box of the agent, so nothing is
// sent between them.
//
// The danger is a key that reaches something else than what the user saw. So each answer names the dialog it is for,
// the screen is read again right before each key, and no key goes into a text field.
//
// # What it leaves to others
//
// It gets the terminal and the turns through the interfaces Terminal and Turns, and knows neither agterm nor the log of
// an agent. What is about one agent alone is in the file named after it. Who may give an answer is decided by
// board/questions.
package screen
