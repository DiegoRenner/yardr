summary: A builder does the bead's work here, in the depot's directory itself, which other beads may share.

A builder does the bead's work here, in the depot's directory itself: a
directory depot has no branches and no commits, and other beads may be at work
in the same directory.

Before the bead leaves as `done`:

- the outputs the bead asks for are in the directory, and the depot's test
  command passes if it has one (your brief prints it as `test:`);
- a note on the bead lists every file written or changed, by path, and says
  what was verified (the exact commands) and what was not.

Outcomes:

- `done`: both hold. The bead goes to review.
- `question`: you are stuck, or the bead itself is unclear (an unclear goal,
  a choice only a person can make). Give the question in the outcome's
  `--note -`. Where it has answers to pick from, ask it too before you report
  (`yardr bead ask <id> - --move <stage> ...`): the ask has the question and
  the options (one `--move` each). An option's label is the answer in the
  person's words, and its consequence says what picking it does: `O: Write
  it as a table: the bead goes back to the builder to write the table` with
  `--move new`, `O: Leave it for now: the bead goes back to backlog` with
  `--move backlog`. `--recommend <n>` with a `W:` line marks the one you
  suggest. The bead goes to `decide`, to a human, and the card they get is
  your ask, its options the picks. A question with no options to pick from,
  one that wants their words, stays the note alone.

The edge back to `backlog` has no outcome: the yardmaster takes a bead back with
`yardr bead advance <id> --to backlog` when it has to be reshaped.
