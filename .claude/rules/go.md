# Go

- Private by default: types, fields, methods. Export only what another package uses.
- Constructors are `New`. Four and more parameters go into a struct.
- A function that only methods of one type call is a method of it.
- Early returns, no `else if` chains. Short names in short scopes.
- An `if` holds the call and its error, or a short condition. A struct or a list that goes into the call and makes the line
  longer than 120 columns, or breaks it, is made in a variable before it.
- A struct that does not fit on a line of 120 columns has one field on each line, never several packed on a few lines.
- Errors are returned and wrapped with what was being done: `fmt.Errorf("read settings: %w", err)`.
- Logging is `log "github.com/go-pkgz/lgr"`, `log.Printf("[WARN] ...")`, all lowercase.
- The documentation of a package stands in the file named after it, such as `tasks.go` in `tasks`: what the package does, why
  it exists, how it is used, and what it leaves to others. When that file has a lot of code of its own, it stands in `doc.go`
  instead, so that the two do not mix. Never in both, and no `doc.go` beside a file that is small.
- Comments say why, never what, in lowercase. Godoc on everything exported, a line or two, starting with the name.
  Nothing about history, plans or tickets. Wrap at about 100 columns.
- A regular expression is the exception: its comment says what it matches, with an example, and what its groups are. None
  for one that reads like a word. A private name that says it all gets no comment.
- A list that goes to the page is never nil: the page calls `.length` on it.
- Cut text by runes, never by bytes.

# Tests

- One test file for each source file. Table-driven with testify, names like `TestStore_ForwardKeepsTheQuestion`.
- The tests in `app/board` are the exception: most drive a whole window with its parts, a real record and the stand-in for
  agterm, and are in files named by what they are about. What a part does without the others is tested beside its source.
- No comments in tests but one line for the defect a regression test pins.
- Mocks only by moq, into `mocks/`, never by hand and never edited.
- No fixed sleeps: wait for the state, with `require.Eventually` or `testing/synctest`.
- Made-up data only, see `public.md`. A struct of it can have several fields on a line.
- Tests are light. `make test` and `make e2e` each end within 30 s where that can be done and within 60 s always, on four
  cores at most, since the user works on the same Mac. Never get there with more tests at once: `time` shows the processor
  time as user and sys, and that is what has to go down.
- A test is there for what would hurt the user when it breaks. None for a look, a wording, a line that only passes a call
  on, or what another test goes through already.
- The cheapest way to a state is the right one: `b.task` in `app/board` gives a task that works without the rounds that
  open its session. Minutes of a made-up clock are steps of minutes, never a round for each second.
- All output of a failing run is kept. A flaky test is a defect to find, never one to run again.
