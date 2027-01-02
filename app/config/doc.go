// Package config has the settings of the user and the texts they can replace.
//
// All settings and texts are built in. The file config in the folder of the user has the settings they changed, and a
// file in its folder texts takes the place of the built-in text of its name. So a new version can change a default
// without touching anything of the user.
//
// # How it is used
//
// Load reads the settings at the start, and Reload again when the file changed. Settings are the values in force, so
// ask for them each time instead of keeping them. Text reads a text when it is asked for. Set writes one setting that
// the user changed and leaves the other lines of the file as they are, and SetText writes one text. Options and Texts
// describe them for that screen, and Export writes the built-in ones into a folder to read.
//
// Origins remembers on which built-in text a text of the user is based, to say when that one has changed since. For a
// text written by hand that is the one of the time it was first seen.
//
// It also takes command lines apart, since many settings are one: Command, NameOf and Program find the program in a
// line with variables, options and quotes.
//
// # What it leaves to others
//
// What a setting does is known to the package that uses it. What the parts in braces of a text stand for is known to
// the package that fills it: words for what sessions are told, forge for its judge.
package config
