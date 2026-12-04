package store

// DefaultOutcome is what `yardr bead done` reports without --outcome, and
// what a stage with a single way out offers without naming it.
const DefaultOutcome = "done"

// questionOutcome is the outcome that asks a person: a bead it brings to a
// stage may move back to the stage that asked (see askingStage).
const questionOutcome = "question"

// failedOutcome is the outcome a session reports when its step went wrong, whose note says what.
const failedOutcome = "failed"

// DoneCommand is the command that reports outcome for bead id, as the brief
// lists it: without --outcome for done, with it for any other.
func DoneCommand(id, outcome string) string {
	if outcome == DefaultOutcome {
		return "yardr bead done " + id
	}
	return "yardr bead done " + id + " --outcome " + outcome
}
