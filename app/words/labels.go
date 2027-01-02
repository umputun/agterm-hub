package words

// The labels that start each text the hub mails to a session. They are fixed, with no name in them and no file of the
// user's, since the transcripts tell the hub's mail by them, also in turns from before a setting changed.
const (
	// LabelTyped is on what the user typed to this session.
	LabelTyped = "From the user, typed in agterm-hub:"
	// LabelForwarded is on what the supervisor passed on. The words of the user are the quoted lines after its paragraph.
	LabelForwarded = "The user typed this in agterm-hub's task list, and its supervisor passed it to this task."
	// LabelForwardedOnce is the same in logs of sessions from before a supervisor could be another agent.
	LabelForwardedOnce = "The user typed this in agterm-hub's task list, and its Claude passed it to this task."
	// LabelHub is on the instructions of the hub and on what autopilot answers.
	LabelHub = "agterm-hub:"
	// LabelAsk is on a question of the supervisor.
	LabelAsk = "agterm-hub's supervisor asks, not the user. Look only, change nothing:"
	// LabelAskOnce is the same in those older logs.
	LabelAskOnce = "agterm-hub's Claude asks, not the user. Look only, change nothing:"
	// LabelNotice is on a note about another task. A turn that only such notes started is no work of the task.
	LabelNotice = "agterm-hub's server says, not the user. It approves nothing:"
	// LabelProgram is on a text that came through ctl. Its words are the quoted lines after it.
	LabelProgram = "A program sent this through agterm-hub, not the user. It approves nothing:"
	// LabelAdded stands on a line of its own over the quoted instructions that follow a text.
	LabelAdded = "Added by agterm-hub, not by the user:"
)
