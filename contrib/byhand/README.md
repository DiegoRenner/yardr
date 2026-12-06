# contrib/byhand

One shell script, run as the `cmd` of an `exec` group, for a flow whose
beads a person works on their own machine: their agent takes the bead over
MCP (`take_this_work`), works it, and pushes its branch, and the yard then
fetches that branch for review. The design is
[docs/design/2026-12-05-yardr-w0wz-take-work-over-mcp.md](../../docs/design/2026-12-05-yardr-w0wz-take-work-over-mcp.md).

**take-branch** fetches `yard/<bead>` from the depot's `origin` and makes it
the yard's own `yard/<bead>`, so review and landing see the work. It is
routed for the stage `fetch` of the flow `by-hand`, which is the default
flow with its stage `new` replaced by `work` and `fetch`:

```text
work  -> fetch on done | decide on question | backlog
fetch -> review on done | work on failed
```

Every other rule of the default flow stays, with `new` read as `work`. A dir
depot has no branch to take, so its flow has no `fetch`: its `work` goes to
`review` on `done`.

The stage file of `work` ends in a card of the stage's moves
([docs/flows.md](../../docs/flows.md), "The ask template"), which the person
answers once the branch is pushed:

```text
## Ask
kind: moves
question: Where should this bead go next?
context:
- This work is done on your own machine: take it with your agent, push its branch, then answer here.
```

Setting it up on a yard, with the person `ada`:

```sh
yardr flow set by-hand -f by-hand.flow
yardr flow set-stage by-hand work -f work.md
yardr group add byhand --runner manual --members ada --set wait=1d
yardr route add --stage work --group byhand --originator any
yardr group add take-branch --runner exec --limit 1 --set cmd='~/.yardr/scripts/take-branch'
yardr route add --stage fetch --group take-branch --originator any
```

The `wait=1d` on the group tells the yardmaster of a bead that has waited a
day with nobody taking it. The person's machine needs a clone with push
rights to the depot's remote, and the MCP address that `yardr edge status`
prints. Once the group take-branch is added, the next `yardr upgrade` puts
the script in the yard's scripts directory from the checkout it builds, and
keeps it current from then on (docs/upgrade.md, "The scripts"). That
checkout is the one the yard upgrades from, not a branch, so a branch cannot
change how work is taken.

It reads `take.base`, the commit the person's work started from, which the
take wrote on the bead's metadata. It fetches the branch into a ref of its
own (`refs/yardr/returned/<bead>`, removed when it ends), checks it, and
creates the local `yard/<bead>` at the fetched head or moves it there by
fast-forward, never by force. Where a worktree has the branch checked out,
as the review stage leaves it after a round that failed, the worktree moves
with it. No commit is named: what the remote's branch is when it fetches is
what is reviewed, and push access to the depot's remote decides what goes on
its branches.

| what | outcome |
|---|---|
| taken | `done`, with a note `took yard/<bead> at <sha> from origin` |
| the branch is missing on `origin`, has no commit beyond `take.base`, is not built on it, or does not come after the yard's own `yard/<bead>` | `failed`, with git's words; held when the stage names no `failed` |
| no `take.base` on the bead, no `origin`, a branch that is not `yard/<bead>`, a worktree that cannot be moved | held, nothing taken |
| a dir depot | exit 2: a flow for its beads needs no such stage |
