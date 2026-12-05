package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"yardr.dev/yardr/internal/store"
)

// TakeThisWork is take_this_work: the person takes a piece of work that waits
// for their pick on its stage's card of moves, to do it on the machine their
// agent runs on (design yardr-w0wz 3.3). The yard records the take and moves
// nothing; the answer is the piece as what_is_happening shows it, the words of
// the checkout, and the card to answer when the work is done, the one the take
// found and no other. No git runs here: the words are built from the take.
func (s *Service) TakeThisWork(ctx context.Context, work string) (*Result, error) {
	if err := s.requireUser(); err != nil {
		return nil, err
	}
	work = strings.TrimSpace(work)
	switch {
	case work == "":
		return nil, errors.New(sayWhich)
	case strings.IndexFunc(work, unicode.IsSpace) >= 0:
		return nil, refusal("that is no work id: say the id of the piece, from what_waits_for_me")
	}
	ctx = s.ctx(ctx)
	taken, err := s.Yard.TakeBead(ctx, work, s.User)
	if err != nil {
		return nil, err
	}
	now := s.now()
	piece, err := s.onePiece(ctx, work, now)
	if err != nil {
		return nil, err
	}
	id, _ := piece.Structured["work"].(string)
	title, _ := piece.Structured["title"].(string)
	view, err := s.Yard.Bead(ctx, id, s.User)
	if err != nil {
		return nil, err
	}
	var out strings.Builder
	if taken.Repeat {
		fmt.Fprintf(&out, "You took this before, on %s at %s", taken.At.Local().Format("01-02"), taken.At.Local().Format("15:04"))
		if taken.Via != "" {
			fmt.Fprintf(&out, " through %s", taken.Via)
		}
		out.WriteString(".")
		if taken.Branch != "" {
			fmt.Fprintf(&out, " Its branch is %s.", taken.Branch)
		}
	} else {
		fmt.Fprintf(&out, "You have taken %q (%s). It was waiting for you in %s.", title, id, view.Stage)
	}
	fmt.Fprintf(&out, "\n\n%s\n\n", piece.Text)
	out.WriteString(checkoutWords(taken))
	out.WriteString(closingWords(taken))
	structured := map[string]any{"work": id, "title": title, "question": taken.Card, "earlier": taken.Earlier, "repeat": taken.Repeat}
	if taken.Branch != "" {
		structured["branch"], structured["base"], structured["remote"] = taken.Branch, taken.Base, taken.Remote
	}
	return &Result{Text: out.String(), Structured: structured}, nil
}

// checkoutWords are the words that tell the agent where to make the piece's
// code and how to send it back: the one place a slip costs a person's work,
// so the tests pin them character for character. A first take starts the
// branch from the base. A take after an earlier one (the same person's
// again, or anyone's once the piece was given back) may find work pushed on
// the branch, which a fresh clone's fetch leaves as the remote's branch and
// no local one, so the words try the clone's branch, then the remote's, and
// only then the base. "" for a piece with no branch (a dir depot), whose
// work is done where the person does it.
func checkoutWords(t *store.Taken) string {
	if t.Branch == "" {
		return ""
	}
	var b strings.Builder
	clone := fmt.Sprintf("your own clone of %s, the remote of it that reads as that repository (usually origin)", t.Remote)
	switch {
	case !t.Earlier:
		fmt.Fprintf(&b, "Work in %s, and then:\n", clone)
		b.WriteString("  git fetch <remote name>\n")
		fmt.Fprintf(&b, "  git worktree add -b %s <dir> %s\n", t.Branch, t.Base)
	default:
		if !t.Repeat {
			fmt.Fprintf(&b, "This piece was worked before, and work on it may be pushed on its branch %s.\n", t.Branch)
		}
		fmt.Fprintf(&b, "Carry on from its branch in %s:\n", clone)
		b.WriteString("  git fetch <remote name>\n")
		fmt.Fprintf(&b, "If your clone has the branch %s:\n", t.Branch)
		fmt.Fprintf(&b, "  git worktree add <dir> %s\n", t.Branch)
		fmt.Fprintf(&b, "Else, if the remote has it:\n")
		fmt.Fprintf(&b, "  git worktree add -b %s <dir> <remote name>/%s\n", t.Branch, t.Branch)
		b.WriteString("Else nothing was pushed: start it from the base:\n")
		fmt.Fprintf(&b, "  git worktree add -b %s <dir> %s\n", t.Branch, t.Base)
	}
	fmt.Fprintf(&b, "Commit on %s and push it:\n", t.Branch)
	fmt.Fprintf(&b, "  git push <remote name> %s\n", t.Branch)
	b.WriteString("If git cannot find the base commit after the fetch, the yard's base is not on the remote yet: tell the person, who can write to the yardmaster.\n")
	return b.String()
}

// closingWords end the answer with the card the take found: the person, not
// the agent, says how the work ended, by picking on it (questionRule).
func closingWords(t *store.Taken) string {
	lead := "When it is pushed"
	if t.Branch == "" {
		lead = "Do the work. When it is done"
	}
	return fmt.Sprintf("%s, show the person question %d with its choices, say which one you would pick (done), and answer it with what they pick, and nothing else.", lead, t.Card)
}
