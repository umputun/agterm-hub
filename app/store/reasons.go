package store

// why a text or an answer went nowhere, the reason on its line
const (
	ReasonOffered   = "Is this for this task?" // an offered text, which waits for the user
	ReasonLost      = "Its session was gone before it could read this"
	ReasonHalted    = "You stopped the task before it read this"
	ReasonPaused    = "You paused the task before it read this"
	ReasonTakenOver = "Another session took this work over before your text got there"
	ReasonBusy      = "That session works on another task now"
	ReasonStale     = "The task moved on before this was read. Read it again, then send"
	ReasonCutOff    = "The page was restarted while this answer was on its way"
	ReasonUnstarted = "Its Claude did not start"
	ReasonFinished  = "The task finished before it read this"
)

// other reasons on a line
const (
	ReasonGood   = "good"   // a result of work that is done, merged or approved
	ReasonBad    = "bad"    // a result of work that failed, or a review that asks for changes
	ReasonAnswer = "answer" // a report that answers a text of the user
	ReasonRuns   = "runs"   // a turn that ended while something its session started still ran, and what was settled for it
)

// contexts of a line, beside those that hold a question's likely answers or a brief
const (
	ContextPick     = "pick"     // a text of the user that is a likely answer and nothing else
	ContextSeparate = "separate" // a text the user chose as separate work, so it is offered to no task
)

const (
	// TextRestarted is the line from when on a task was to start in a new session.
	TextRestarted = "Started again in a new session"
	// TextHalted is where a task stands that the user stopped.
	TextHalted = "You stopped it"

	textPaused    = "Paused"
	textContinued = "Continued"
	textUnpaused  = "Not continued"
	// textBefore stands before what the supervisor says of a turn that ended before the last text of the user was read,
	// and textEarlier before one that ended before a later report
	textBefore  = "Before your last message:"
	textEarlier = "Earlier:"
	// textBeforeProgram is textBefore for the text of a program
	textBeforeProgram = "Before the last message of a program:"
)

// refusals that more than one write gives
const (
	// ErrLetGo is a report on a task the user stopped or took off the page at work.
	ErrLetGo = RefusedError("The user took this task off the page")
	// ErrSeparate is a text the user chose as separate work, for an existing task.
	ErrSeparate = RefusedError("The user chose separate work. Do not offer this entry to an existing task. " +
		"Ask what to do if the words alone are insufficient.")

	errUnseen    = RefusedError("It said something that is not on the page yet. Press again once you see it")
	errNoOffer   = RefusedError("That text is not waiting any more")
	errAnswered  = RefusedError("An answer to it is on its way already")
	errMoved     = RefusedError("The task finished or moved on meanwhile, so nothing was done")
	errNoTask    = RefusedError("This conversation has no task from agterm-hub")
	errNoWork    = RefusedError("This conversation has no open task from agterm-hub")
	errManyTasks = RefusedError("This conversation has more than one open task")
)
