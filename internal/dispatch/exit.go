package dispatch

import (
	"context"
	"errors"
	"fmt"

	"yardr.dev/yardr/internal/store"
)

// Exit is how the process of a session ended, as its runner recorded it.
type Exit struct {
	Code int    // the exit status; 128 plus the signal for a process a signal ended, as sh reports it
	Tail string // the end of what it printed: stallTail lines, cut as a pane's tail is
}

// Exiter is implemented by runners that can say how a session's process
// ended once it is gone (an exec script's exit status), and what it printed
// last. A group that sets exit=outcome has a session whose process exited
// without moving its bead ended by that exit instead of as died. ok is false
// where nothing was recorded of this process: the group did not have the
// setting when the session started, or the process ended where no daemon of
// this yard's could wait for it (a restart under another pid, which leaves
// the process to init). Such a session ends as died, as it always has.
type Exiter interface {
	Exit(ctx context.Context, handle map[string]any, lines int) (x Exit, ok bool)
}

// exitOf is how the process of s ended, where its group has its sessions
// ended by the exit and its runner knows. It is asked in a reap worker, as
// the pane's tail is, once the runner reports the work gone.
func (d *Dispatcher) exitOf(ctx context.Context, r Runner, s store.Session, cfg map[string]any) (x Exit, ok bool) {
	e, can := r.(Exiter)
	if !can || cfg[store.GroupExit] != store.ExitOutcome {
		return Exit{}, false
	}
	done := askTimer(ctx, askStatus)
	defer done()
	return e.Exit(ctx, s.Handle, stallTail)
}

// endByExit ends s, whose process is gone with the exit x, through its bead's
// outcome: done on status 0, failed on any other, as the script's own
// `yardr bead done` would have, from the yard and with the end of its log as
// the note. The move is the one a session's agent makes, so the session ends
// with it and the bead goes where its flow sends the outcome.
//
// A script that moved its own bead as it exited has ended the session
// already, and its move stands: the bead is read first, and a session that
// no longer owns it has nothing left to move. The move names the stage and
// revision read, so one that changed in between is refused as stale and left
// as it is. Neither is a session's own move, which is why the move names no
// session: a refusal would be logged against the session's agent as a move
// it made. A move the store refuses for another reason (a stage whose flow
// has no failed outcome) ends the session as died, with the store's words,
// as it ended before the setting. A store that cannot be asked leaves the
// session as it is, for the next pass.
func (d *Dispatcher) endByExit(ctx context.Context, s store.Session, x Exit) {
	b, err := d.Store.GetBead(ctx, s.Bead)
	if err != nil {
		d.Log.Warn("session exit not applied; asking again", "session", s.ID, "bead", s.Bead, "err", err)
		return
	}
	if b.Session == nil || *b.Session != s.ID {
		return // ended meanwhile, by the script's own move or by a person
	}
	outcome := "done"
	if x.Code != 0 {
		outcome = "failed"
	}
	note := fmt.Sprintf("Session %s: its command exited with status %d, so the yard reported %s for it (the group's exit setting).", s.ID, x.Code, outcome)
	if x.Tail != "" {
		note += " The end of its log:\n" + x.Tail
	}
	moved, err := d.Store.Done(ctx, s.Bead, outcome, note, store.Expect{Stage: b.Stage, Revision: b.Revision}, actor)
	switch {
	case err == nil:
		d.Log.Info("session ended by its exit", "session", s.ID, "bead", s.Bead, "status", x.Code, "outcome", outcome, "stage", moved.Stage)
		d.forget(s.ID)
	case errors.Is(err, store.ErrConflict):
		// The bead changed between the read above and the move: whoever did
		// it is the move that stands.
		d.Log.Info("session exit left to the move that came first", "session", s.ID, "bead", s.Bead, "status", x.Code)
	default:
		d.end(ctx, s, "died", fmt.Sprintf("runner reports the work is gone, and its exit status %d could not move the bead: %v", x.Code, err))
	}
}
