// Package messages is the list of what people want from the user in their chats.
//
// A request in a chat is easily lost: it scrolls away, and it can be spread over several messages between others. This
// package finds the requests and lists them as the forges list their items, so that a task can be made of one.
//
// It knows no messaging app. A program of the user, the adapter, reads the chats and prints what is new as JSON, in the
// format of docs/messages.md. A judge, which is an agent of the user with its tools off as far as it lets them be, is then asked about each conversation
// with something new: what is wanted there, and what of it is settled. What it says is checked and kept in a database of
// its own with the messages.
//
// A Manager serves all windows. Tick starts a check in the background when one is due, State gives the list of a window,
// and Version tells when others wrote on a request again. Try runs an adapter by hand, twice, to
// check its format and its cursor.
//
// It sends no message and starts no task. The board does the latter, and a reply is for the session of a task. It starts
// the adapter only through a Runner and asks the judge only through an Asker.
package messages
