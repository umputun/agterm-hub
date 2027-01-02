// Package config has the settings of the user and the texts they can replace.
//
// All settings and texts are built in. The file config in the folder of the user has only what differs from that, and a
// file in its folder texts takes the place of the built-in text of its name. So a new version can change a default
// without touching anything of the user.
//
// # How it is used
//
// Load reads the folder once at the start, and Reload again when a file changed. Settings are the values in force, and
// everybody asks for them anew instead of keeping them. Set and SetText write what the user changed on the settings
// screen and leave every other line as it is. Options and Texts describe them for that screen, and Export writes all of
// them into a folder to read.
//
// Origins remembers on which built-in text a text of the user is based, to say when that one has changed since.
//
// It also takes command lines apart, since many settings are one: Command, NameOf and Program find the program in a
// line with variables, options and quotes.
//
// # What it leaves to others
//
// What a setting does is known to the package that uses it. What is in a text, and what its parts in braces stand for,
// is known to words.
package config
