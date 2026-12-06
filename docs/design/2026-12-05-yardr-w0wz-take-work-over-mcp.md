# Work a bead from another machine over MCP: take it, check it out, get its branch back

Design yardr-w0wz, proposed 2026-12-05. A proposal as it was decided on, not a description of what the code does today; the decision is on the bead.

Words used below:

- A *yard* is one installation of yardr: its store, its crew and its depots.
- A *depot* is a git repository, or a plain directory (a *dir depot*), that work is done in. A *bead* is one piece of that work.
- A bead moves through the *stages* of a *flow*, and a *group* works each stage. A *manual group* is made of people. Nothing runs for it, and its beads wait until a member moves them on.
- A *card* is one question the yard puts to a person on a bead. The code calls it an *ask*. A stage's card of kind `moves`, a *card of moves*, offers the stage's moves as picks, and the pick moves the bead. A question that someone puts on a bead by hand is a card too, and moves nothing.
- A *stay* is one time a bead spends in one stage. It begins when the bead enters the stage and ends when it leaves, and a bead that leaves and comes back begins a new one.
- A *session* is the yard's record that a group holds a bead in a stage. Its *handle* is the part of that record the group's runner fills in.
- A *device* is one program of a user that calls the yard from outside it. The *edge* is the service that stands in front of yards. It gives each yard an *MCP* address, where a person's own AI agent finds the yard as a set of *tools* in the person's words.
- A *take*, new in this design, is a person's claim on a bead that a manual group holds.

Read at yardr main 9e7494f08 and yardr-hosted main 85fe88d. The bead was shaped at yardr 350c10aa3, and nothing this design rests on moved since.

## 1. The question

The bead asks for this: *A person's own agent, on another machine that reaches this yard as a device (through the edge's MCP address, `<edge>/mcp/<handle>/<yard>`), takes a bead that waits for that person in a manual group's stage. The bead shows as taken by that person. The agent works in the person's own clone, pushes `yard/<bead>`, and reports how it ended. This yard takes the branch and reviews and lands it as any other. Where the depot is a dir depot, the person does the work and says done.* It came out of `yd-x2jd`, "Work a bead with your own agent over MCP: where does that agent run?". So the design has to say, in the smallest build, how one person claims a waiting bead, how their agent learns where to start, how its work comes back, and how its end is reported. Two ways were weighed on the bead. In A the laptop is a device of this yard and runs nothing but the agent and git. In B the laptop is a yard of its own, linked as a peer. B reuses the code that gives a bead to a peer and takes its branch back, but it needs a second yard kept running and linked on the laptop. A won because the person keeps nothing running. This document designs A.

## 2. What exists today

Each item was read in the files named.

### 2.1 How the agent reaches the yard

- **The tools are defined once.** `Tools()` in `internal/mcp/mcp.go` lists ten tools with their schemas. The `Service` methods in `internal/mcp/tools.go` and its neighbours serve them, and `yardr mcp` (`server.go`) offers them over stdio. The file says that adding a tool is a contract change: a new `ToolDef`, a `Service` method, and the parity both adapters check. `Service` makes every call as one user and carries the connection's name (`store.WithConnection`).
- **The edge is the other adapter, in another module.** Its address is `<edge>/mcp/<handle>/<yard>`, and `yardr edge status` prints it (docs/edge.md). In the hosted repository, `router/internal/router` has the dispatch (`mcptools.go`), the calls to the yard (`mcpyard.go`) and the words (`mcprender.go`). It cannot import `internal/mcp`. It embeds the contract as `testdata/mcp-tools.json` and `mcp-words.json`, written from `Tools()` by `go test ./internal/mcp -run XXX -args -dump-golden <dir>`, and a parity test (`mcpcontract_test.go`) holds its served list to those bytes. The edge has no `Tools()` of its own, and no golden holds the words a tool prints. `mcprender.go` writes them to read as yardr's do.
- **Over the edge, each tool call is a device call.** It reaches the yard as `POST /user/call/<Method>` on the listener (`internal/rpc/user.go`), or down the edge link, made as the connection's user. Three tables decide what a device may call. `Calls` in `internal/rpc/api.go` lists the methods a program that is not yardr may rely on, and docs/api.md writes them out. `selfArg` in `userself.go` holds the arguments that name who writes to the caller. `Access` in `access.go` gives each method a class on the socket, and `AnswerAsk` is `Admin`, which means a person or a crew member and never a bead's agent. A method added to `store.API` also needs `go generate ./internal/rpc` for the client.
- **A write says how it came in.** The door sets it on the call's context (`internal/store/via.go`): `WithVia` for a device on the listener, `WithConnection` on the socket. `writeVia` carries it into the write, `wtx.viaOf(actor)` reads it, and every event the write logs gets a `via`. The file calls it "a record of the way in, nothing is decided by it", and says it is set "by no argument of the call".
- **What the edge shows of a bead.** `what_is_happening` with `work` set reads the bead with the `Bead` call, looks for it among the person's own beads (`OwnBeads`), and says it cannot find it "among yours" when it is not there (`mcpOnePiece`, `mcptools.go`). The local `onePiece` (`internal/mcp/tools.go`) keeps no such filter, because `ruleSee` in `internal/store/policy.go` lets everyone see every bead. A device's `Bead` call is `UserServer.bead` (`internal/rpc/beadview.go`). For a device that is no operator's it cuts the yard's own words out of notes and cards.

### 2.2 What waits for a person, and how its end is said

- A stage file may end in `## Ask` (docs/flows.md, "The ask template"). When a bead enters a stage that a manual group works, `putStageAsks` in `internal/store/stageasks.go` puts one card on it for each user-member of the group, or for the operator when the group has none. The yard takes the cards back when the bead leaves the stage (`stageaskstakeback.go`).
- Where the group sets `ask_crew_first` and its members name a crew member, the card goes to the first crew member alone. The people are asked only once that member passes it up or stays silent past the group's `wait` (`FallThroughStageAsk`, `stageaskscrew.go`; docs/groups.md, "A crew member asked first").
- A card of kind `moves` offers the stage's moves from the flow, and the card is marked `Moves`. Each stage card also carries the stage it was put for and `Entry`, the number of the event that entered the bead into that stage, so a card belongs to one stay. `latestStayEntry` (`stageasks.go`) names the stay the bead is in, and `FallThroughStageAsk` reads a stay's cards by the stage and the entry.
- A card of moves is not always there. The yard puts it for a bead nobody has asked about. Where another ask that someone put stands open or put aside when the bead enters the stage, `putStageAsks` puts none, unless that ask is the one question of options the card takes over. Where an ask is put later, `AddAsk` takes the card of moves back in the same write (`withdrawMoves`, `stageaskstakeback.go`), and a card taken back is not put back when that ask is answered (docs/flows.md, "The ask template"). So a bead in a manual stage can hold an open question to a member and no card that moves it.
- `what_waits_for_me` lists a person's open cards on both adapters (`UserAsks`), each by its bead and its number, which is the ask's note number. The queue's rows (`OpenAsk`) and a bead's own view (`BeadAsk`), both in `internal/store/decisions.go`, carry none of `Moves`, `Stage` and `Entry`, so a client cannot tell from them which of a bead's asks is its card of moves. `answer` with a pick runs `AnswerAsk` (`internal/store/decisions.go`) as the user, and a pick on a card of moves moves the bead as `yardr bead done` or `advance` would.
- A move out of a stage whose group has members is refused to anyone but a member. The action is `ActMoveOut`, its rule is `checkMembers` in `policy.go`, and docs/peers.md ("Who looks at a bead first") explains it. A group with no members lets anyone move.
- `questionRule` in `internal/mcp/mcp.go` appears in the server's introduction, in `what_waits_for_me` and in `answer`. It says to ask the person about each waiting question, to answer only with what they picked or said, and to "never answer a question they have not been shown". On 5 December the operator settled, on ask 35945 of `yd-7rvz`, that the agent shows the work stage's card and the person picks. Letting the agent answer by itself was left out, so the rule stays.

### 2.3 A manual group's session

- `Claim` (the daemon's, in `internal/store/routing.go`) opens a session in the state `starting` and binds the bead to the group and the session in one write. For a manual group, `Manual.Start` (`internal/runner/notify.go`) starts nothing and returns the handle `{"manual": true}`, with `notify` when the group asks for it. `MarkRunning` then stores that handle whole, `sess.Handle = handle`, and sets `running`. It does so only while the session is still `starting`.
- The card is put when the bead enters the stage. The claim follows on the daemon's next pass, and does not happen while the group is at its `--limit`, which is 50 by default for a manual group (`DefaultLimit`). So a person can be shown a card for a bead that no group holds yet.
- The session names its group and no person. `Session` has no field for one, and `bead show` prints `owned by <group> (session <id>)` (`printBeadFlow` in `internal/cli/beads.go`).
- Every way a bead leaves its group ends the session through one function, `endSession` in `internal/store/beads.go`. That covers a move (`Advance`, `Done`, a card's pick, all through `move`), `CloseBead`, `Release`, `SetHold`, and the holds and releases that the peer code and a group's removal make. `yardr bead release` is only that. The session ends, the daemon claims the bead again with a new one, and the cards stay because the bead is still in its stage.
- A call that is not the daemon's already writes into a live session's handle. `SnoozeSession` writes its two keys on a clone of the handle and never touches the keys the pane checks read (`pid`, `start`, `shell_pid`, `shell_start`). The handle is not served to devices. `BeadSession` in `internal/store/decisions.go` says "the handle and the error are not served", since a handle names the yard's machine.
- `wait` on a manual group raises one `waited` event once a bead has been in a stage longer than that, "whether the group holds the bead or is at its `--limit`". It counts from the bead's entry into the stage and not from any later event. The bead's own log is its memory: a `waited` event since the entry means the stay was told of, and nothing raises it again until the bead leaves the stage and comes back (docs/groups.md, "A bead that waits long"; `waits` in `internal/dispatch/waits.go`). The event carries the group, the stage, `since` and `waited`, and says nothing of who holds the bead.

### 2.4 Where a bead's code comes from, and where it goes

- A git depot has a `Base`, the branch its beads start from and land on. It may be empty, and then the depot's files are read from its working tree (`PutDepot`, `internal/store/depots.go`). A bead's own base is `Family(bead).Base` (`internal/store/trains.go`). That is the depot's base, or the branch of the train the bead is a child of, or the commit a linked yard named for a bead that came from it.
- The herdr runner makes a bead's worktree at `<root>/<depot>/<bead>` on the branch `yard/<bead>`, from `runner.BaseOf(job)`, or opens the branch if it exists (`Start` in `internal/runner/herdr/herdr.go`). So the review stage opens whatever `yard/<bead>` is in the depot's repository. If nothing made it, a reviewer sees a branch with no work on it.
- A yard that worked a bead for a linked yard gives the code back with `contrib/peer/return-branch`. It pushes `yard/<bead>` and writes `result.branch`, `result.commit` and `result.remote` on the bead's metadata, the remote with its credentials cut. The other side takes the branch with `store.TakePeerBranch` (`internal/store/peergit.go`). It fetches into `refs/yardr/returned/<bead>` with `--refmap=`, checks the commit, and creates `yard/<bead>` or moves it by fast-forward only. Where a worktree has the branch checked out, it moves that with `git merge --ff-only`. The daemon calls it only for a peer's return that names a commit, and nothing calls it for a manual stage.
- `RemoteForm` and `remoteForm` in `peergit.go` keep a remote's host and path and leave out the scheme, the login and the port on purpose ("how the host is reached is each yard's own"). No credential can be in that form. A path on the yard's own machine reads `file://…`.
- The exec runner (`internal/runner/exec.go`) gives a script `YARDR_BEAD`, `YARDR_DEPOT`, `YARDR_DEPOT_PATH`, `YARDR_DEPOT_KIND`, `YARDR_BASE`, `YARDR_BRANCH` and `YARDR_BIN`, among others that its comment lists. Of the bead's metadata it reads one key, `model`, which becomes `YARDR_MODEL`, and no other, so `take.base` does not reach a script by itself. `YARDR_BASE` is the branch the bead lands on (the depot's base, or a train's branch), which moves as other beads land, and not the commit a person's branch started from. A script reads the metadata with `yardr bead show <id> --json`. It reports with `yardr bead done <id> --outcome <outcome>`, or holds the bead with a note.
- The upgrade road refreshes the copies of the scripts a yard installed by hand. It reads them from a list in the code, `upgradeScriptSources` in `internal/cli/upgrade_scripts.go` (docs/upgrade.md, "The scripts").

### 2.5 What may not grow

A file at its ceiling may not gain a line (`sh .yardr/test sizes <path>`, and docs/contracts/core.md, "Line ceilings"). At 9e7494f08 these files have no room: `internal/store/routing.go` (2764 of 2764), `internal/store/beads.go` (2557), `internal/store/policy.go` (1164), `internal/cli/beads.go` (1040), `internal/rpc/user.go` (1046), and the package `internal/runner` (2282). Two have little: `internal/mcp/tools.go` (957 of 1000) and `internal/store/decisions.go` (989 of 1000). The packages have room: `internal/store` has 102,201 of 103,959 lines and `internal/rpc` has 7,938 of 8,095. So the take goes in new files, and an edit to a full file replaces lines one for one.

## 3. The proposal

The smallest version adds one record of who took a bead, one store call that writes it, one tool in both adapters, and one exec script. It reuses the card of moves that already waits for the person, the member rule that already guards a move, the session's handle, the remote form the store already makes for peers, and the `answer` tool as it is. Three choices rest on the answers this document recommends to the open questions in section 5: the remote the answer names (question 1), where the take shows (question 2), and a take that has no clock or signal of its own (question 3).

### 3.1 What a person does and sees

```text
the person's agent, on their laptop         this yard
--------------------------------------      -----------------------------------------------
what_waits_for_me                     --->  the card the stage put on the bead
take_this_work                        --->  TakeBead: the claim, take.base, a "taken" event
git worktree add -b yard/<bead> <dir> <base>
(work, commit)
git push <remote> yard/<bead>         --->  the depot's remote
show the person the card; they pick
answer, with their pick (done)        --->  AnswerAsk: the bead moves to the stage "fetch"
                                            take-branch: fetch, check, move yard/<bead>
                                            the bead goes on to review and landing as any other
```

The operator sets the yard up once, by cards and not by beads (3.6). After that, a bead goes to it with `yardr bead update <id> --meta flow=by-hand` in backlog, then `yardr bead advance <id> --to work`. Ada is a member of the group that works `work`, and tells the agent on the laptop which piece of work to take. The agent then calls the tools. The ids, the hash and the repository below are made up, and the answers are abridged.

```text
what_waits_for_me   -> Question 7, on "Fix the footer link" (web-ab12): Where should this bead go next?
                       1. done  2. question  3. backlog     (put it aside, or decline)
take_this_work      -> You have taken "Fix the footer link" (web-ab12). It was waiting for you in work.
  work=web-ab12        <the piece in full: its words and its notes>
                       Work in your own clone of forge.example/acme/web, the remote of it that reads as
                       that repository (usually origin), and then:
                         git fetch <remote name>
                         git worktree add -b yard/web-ab12 <dir> 3f9c2a1d5e7b...
                       Commit on yard/web-ab12 and push it:
                         git push <remote name> yard/web-ab12
                       When it is pushed, show the person question 7 with its choices, say which
                       one you would pick (done), and answer it with what they pick, and nothing else.
```

Ada picks "done", the agent calls `answer` with that pick, and the bead leaves `work`. While Ada has the bead, anyone who looks at the yard reads this:

```text
$ yardr bead show web-ab12
web-ab12  Fix the footer link
  type task · stage work · open · P2
  ...
  owned by byhand (session 7f3a9c), taken by ada via laptop since 12-05 18:02
```

A second member who asks for the same piece is told who has it and since when, and that the person or the yardmaster can give it back. A dir depot has no branch, so the answer ends "Do the work, then show the person question 7 …" and has no git in it.

### 3.2 The take: `store.TakeBead(ctx, bead, actor) (*Taken, error)`

The call lives in a new file, `internal/store/take.go`, of about 145 lines. It joins `store.API` and is implemented on `*Store`. `rpc.Access` gives it `Admin`, as `AnswerAsk` has. `Calls` gets `"TakeBead": {"bead", "actor"}` and `selfArg` gets `"TakeBead": {"actor"}`, so a device can call it only as its own user. `go generate ./internal/rpc` rewrites the client, and the `apiCalls` test in `internal/rpc/api_test.go` writes the call's place in docs/api.md. It takes no `via` argument. The way in comes from the call's context, as it does for every device write.

Git must not run inside a store write, which is why `Claim` and `advance` read their git first. So `TakeBead` reads before it writes. For a bead in a git depot it resolves two things.

- The base commit. That is `Family(bead).Base` resolved to a commit in the depot's repository. Where it is empty, because the depot has no `Base` and the yard reads its files from the working tree, it is the commit the working tree is at.
- The remote. That is the depot's `origin`, in `RemoteForm`. A depot with no `origin`, or one whose form is a `file://` path on the yard's own machine, has no remote another machine can push to. The take reports that after the write's checks pass, so a person who may not take the bead learns nothing of the depot.

Then, in one write made with `writeVia`, it checks five things in this order. Each refusal is a sentence in the person's words, with no yard word the person does not know. The builder fixes the exact text and pins it in tests.

1. The actor has an open card of moves for the stay the bead is in. That is an ask of the bead that is open, is addressed to the actor, has `Moves` set, carries the bead's stage, and has `latestStayEntry` as its `Entry`. `TakeBead` finds it in the write itself, with `ResolveAsks` over the bead's notes, as `FallThroughStageAsk` reads a stay's cards. What the yard offers a person as the move of a stage is what they may take, and nothing else. Any other open ask to the person is no ground. It moves nothing, and it can stand where no card of moves does (2.2): where a question someone put is still open as the bead enters the stage, no card is put, and a question put later takes the card back. A person could then take the piece of work and have no card to report its end by. For the same reason a card put aside, a stage with no card of moves, and a card of another kind give nothing to take. Where the group asks its crew member first, the person has no card until it falls through to them, so nothing can be taken before. If there is none, the person is told that no question waits for them to move that piece of work.
2. A live session holds the bead, the bead's own row names it, as `Claim` binds them, and its group is manual and its state is `running`. A session still `starting` is refused and not written to, because `MarkRunning` would replace the handle and lose the take. If no group holds the bead yet, the person is told to ask again in a moment, and that a group at its limit holds no more. If agents or a script work it, they are told there is nothing to take.
3. The actor may move the bead out of its stage. The store asks `w.may(ctx, actor, ActMoveOut, …)` as `moveBead` does. A member may, anyone may where the group names none, and a crew member's pane counts as that crew member. A take is half of a move, and whoever may not move the bead on may not take it. This reuses an action that exists. A new one would grow `policy.go`, which has no room. The refusal is the move's own sentence, which names the members.
4. The bead did not come from another yard, which is `peerBeadOf` finding no record, and is not a child of a train. Another yard's words would reach an agent on a machine nobody here looked after, and a train child's base is a branch kept on this yard. The person is told the piece is not for taking from another machine.
5. Nobody else has taken it. If the handle carries another user's `taken_by`, the person is told who has it, through which connection and since when, and that they or the yardmaster can give it back. The error does not wrap `ErrTaken`. The socket's client turns that wire code back into the bare sentinel and drops the sentence, and the dispatcher reads it as "a group owns the bead".

If all hold, it writes three keys on a clone of the session's handle, named by constants in `take.go`. `taken_by` is the user. `taken_via` is what `w.viaOf(actor)` says, which is the device on the listener, the connection's name on the socket, or nothing. `taken_at` is the time in RFC 3339. It stores the session with `putSession`, as `SnoozeSession` does. On the first take of a bead in a git depot it also sets `take.base=<base commit>` on the bead's metadata. That key stays after the session ends, as `return-branch`'s `result.*` does. Last, it logs a `taken` event on the bead, with the group and the session. The write marks the event `via` by itself, and a row in `eventDataTold` (`internal/store/eventtold.go`) lists what a device may be told of it.

A second take by the same user changes nothing and answers as the first, whatever connection it comes through. The take is the person's. The way in is only recorded, and the file that records it says nothing is decided by it.

It answers with what the take recorded and what the checkout needs, and none of the bead's words.

```go
type Taken struct {
    By, Via string    // who has it, through which connection
    At      time.Time // since when
    Card    uint64    // the number of the card of moves that check 1 found
    Earlier bool      // take.base was on the bead before this call
    Branch  string    // yard/<bead>; empty for a bead with no git depot
    Base    string    // take.base, the commit the branch starts from
    Remote  string    // the depot's origin as RemoteForm gives it
}
```

`Card` is the one place the number of the card comes from. Neither the queue's rows nor the bead's view say which of a bead's asks is its card of moves (2.2), so the tool cannot find it from the bead, and an agent must not guess it from a list of the person's open questions. A repeat take finds the card again, and is refused if it is gone.

The tool reads the bead's words and notes with the `Bead` call that `what_is_happening` already makes. On a device that call is `UserServer.bead`, which already cuts the yard's own words for a device that is no operator's. So the bead's text never passes through `TakeBead`, the take has nothing to shape, and `internal/rpc/user.go`, which is full, needs no new method. The rpc change is three table rows.

The take goes on the session's handle, not on the bead. The take belongs to one session. A field on the bead would outlive it and need clearing at every end path, in files with no room. The handle has precedent in `SnoozeSession`.

The take ends with the session, and nothing is written to end it. `endSession` is the one function every move, close, release and hold goes through, and the take sits on the session it ends. A take only claims. It holds no one back, so another member's pick on their own card moves the bead as it would without a take, and the take ends with the session. `bead show` reads only the live session, so it never shows an ended take. `take.base` stays on the bead. A later take after a release, or after a send back to `work`, reuses the commit the first one chose, so the person's branch stays one history.

Where the take shows:

- `bead show` already lists the bead's sessions, to total their tokens, so it needs no new call. The owner line gains `, taken by <user> via <connection> since <time>` for a live session that carries a take, with the time in the form the neighbouring lines use. A function in a new file of `internal/cli` builds the line, and an edit of the existing owner line prints it without adding a line to `beads.go`, which is at its ceiling. `bead show --json` has no slot for it without a new line there. `session list --json` carries the take in the session's handle, and `take.base` is in the bead's metadata.
- `session list` adds `taken by <user> via <connection>` to the RUNNER cell of a taken session (`internal/cli/opsession.go`, which has room). A method `Session.TakenBy() (by, via string, at time.Time, ok bool)` in `take.go` reads the three keys for both.
- The event log tells it too. The web view's activity feed words an event it has no case for by its name and what it carries (`default` in `internal/web/feed.go`), so a `taken` entry reads "taken", with its group and session, under the person's name. A three-line case in that file, which has room, would word it better.
- It does not show on a bead's own page, in footplate, or in `what_is_happening`. The handle is not served to a device, and `BeadSession` has no fields for the take. That is open question 2.

### 3.3 The tool: `take_this_work`

The tool has one required input, `work`, the work name from `what_waits_for_me`. It is in the person's words like the other ten, with no yard word in its name or description. The description says that it takes a piece of work for this person, shows it and where its code is made, and moves nothing. It carries `questionRule`, since a question passes through it as it does through `answer`. The structured result has `work`, `title`, `branch`, `base`, `remote`, `earlier` and `question`, which is the number of the card of moves the take found (`Taken.Card`). The closing words name that number and no other, even where the piece's own words list more of the person's open questions (`onePiece` lists every open ask of theirs on the bead).

In yardr it is a `ToolDef` in `Tools()`, which has room, and a method `Service.TakeThisWork` in a new file, `internal/mcp/take.go`, because `tools.go` has 43 lines left. `TakeBead` joins the `Yard` interface, which `store.API` satisfies as it stands. The comments that count ten tools say eleven. On the edge it is the golden `testdata/mcp-tools.json` regenerated from the new `Tools()`, the parity test's count, the constant and dispatch in `mcptools.go`, a `TakeBead` call in `mcpyard.go` made with `"actor": y.user`, and the renderer in `mcprender.go`.

The tool calls `TakeBead`, reads the bead with `Bead`, and prints four things in order. First, that the person has taken it, or for a repeat when and through what. Second, the bead as `onePiece` prints it, through the same renderer, so a piece reads the same in both windows. Third, the words of the checkout. Fourth, the closing words.

The checkout words are the one place where a slip costs a person's work. They are written here once, and each adapter pins them in a test, character for character. The first take reads as in 3.1. A repeat, where `earlier` is true, reads:

```text
You took this before, on 12-05 at 18:02 through laptop. Its branch is yard/web-ab12.
Fetch it and carry on from it, in your clone of forge.example/acme/web:
  git fetch <remote name>
  git worktree add <dir> yard/web-ab12
If git says there is no such branch, the work was never started. Start it from the base:
  git worktree add -b yard/web-ab12 <dir> 3f9c2a1d5e7b...
```

Both forms add one sentence. If git cannot find the base commit after the fetch, the yard's base is not on the remote yet, and the agent tells the person, who can write to the yardmaster. The take does not fetch and does not check that the base is on the remote. That keeps the network out of a store call, and a stale tracking branch cannot cause a false refusal. For a bead with no git depot, the whole answer after the bead's words is the closing words:

```text
Do the work. When it is done, show the person question 7 with its choices, say which one
you would pick (done), and answer it with what they pick, and nothing else.
```

No git runs in either adapter. The words are built from the `Taken` record, and the number in the closing words is its `Card`.

### 3.4 The end of the work: the card, shown to the person

The `answer` tool and `questionRule` stay as they are. The agent ends by showing the person the stage's card, the one `Taken.Card` names, its moves as picks, with its own word as the recommendation. The person's pick reports how the work ended. `done` moves the bead to `fetch`, `question` to `decide`, `backlog` back to backlog. That costs one turn of the person for each bead and no line of code. The agent never reports an end the person did not choose.

The card can be gone by then. If someone puts another question on the bead after the take, the yard takes the card of moves back (`withdrawMoves`, 2.2), and `answer` refuses it as already dealt with (taken back). The agent tells the person. The bead is then moved by hand: the person runs `yardr bead done`, or the yardmaster moves it. No tool of this design moves a bead without a card (section 4).

### 3.5 The branch back: `contrib/byhand/take-branch`

This is an exec stage and a shell script in the shape of `contrib/peer/return-branch`. The exec group `take-branch`, limit 1, is routed for the stage `fetch`. After it comes `review`, and a `failed` outcome sends the bead back to `work`, where the person's next card waits. The script reads `YARDR_BEAD`, `YARDR_DEPOT_PATH`, `YARDR_DEPOT_KIND`, `YARDR_BRANCH` and `YARDR_BIN`. Every run ends in a `done`, a `failed` or a hold, as `return-branch`'s do, because a run with no outcome counts as a failed session and three of those hold the bead.

1. A dir depot has no branch to take. The script exits 2 with the words `return-branch` uses.
2. It reads `take.base` from `yardr bead show <bead> --json`. The value has a rigid shape, 40 or 64 hex digits, so `sed` reads it and `jq` is not assumed. If it is absent the script holds the bead with a note that nobody took it.
3. It fetches `refs/heads/yard/<bead>` from the depot's `origin` into `refs/yardr/returned/<bead>`, with `--refmap=` and `GIT_TERMINAL_PROMPT=0` as `TakePeerBranch` does, and deletes that ref at the end.
4. It reports `failed`, with git's words in the note, in four cases. The branch is missing on the remote. The fetched head has no commit beyond `take.base`, so it equals it. `git merge-base --is-ancestor <take.base> <fetched>` fails, which means unrelated history. Or a local `yard/<bead>` exists that the fetched head does not descend from.
5. Otherwise it creates the local `yard/<bead>` at the fetched head, or moves it by fast-forward and never by force. A local branch already at that head needs nothing. Where a worktree has the branch checked out, which the review stage leaves behind, it moves the branch there with `git merge --ff-only`, as `TakePeerBranch` does. Without that, a second round would move the ref from under a checked-out tree. Then it reports `done`.

No commit is named. The remote's head at fetch time is the snapshot that gets reviewed, push access to the depot's remote is the authority for what goes on its branches, and the local ref is fixed for review once fetched. `TakePeerBranch` checks that a branch fast-forwards the local one, not that it descends from a base, so check 4 is this script's own. The review stage's test run and the assembly's run are what read the code.

The operator installs the script by hand into `<home>/scripts/`, as the others are. It joins `upgradeScriptSources`, so the upgrade road keeps its copy current. Nothing in yardr installs it from the binary, so it is not embedded.

### 3.6 Setting it up on a yard

The operator does this by cards and not by beads, after the three beads have landed. The flow `by-hand` is the default flow with its stage `new` replaced by `work` and `fetch`. These are the changed rules:

```text
work  -> fetch on done | decide on question | backlog
fetch -> review on done | work on failed
```

Every other rule of the default flow stays, with `new` read as `work`. A dir depot's flow has no `fetch`, since it has no branch to take: its `work` goes to `review` on `done`. The stage file of `work` ends in a card of the stage's moves (docs/flows.md, "The ask template"):

```text
## Ask
kind: moves
question: Where should this bead go next?
context:
- This work is done on your own machine: take it with your agent, push its branch, then answer here.
```

```text
yardr flow set by-hand -f by-hand.flow
yardr flow set-stage by-hand work -f work.md
yardr group add byhand --runner manual --members ada --set wait=1d
yardr route add --stage work --group byhand --originator any
yardr group add take-branch --runner exec --limit 1 --set cmd='~/.yardr/scripts/take-branch'
yardr route add --stage fetch --group take-branch --originator any
```

The `wait=1d` on the group tells the yardmaster of a bead that waits a day with nobody taking it (2.3, 5.3). Once the group take-branch is added, the next `yardr upgrade` puts take-branch in the yard's scripts directory from the checkout it builds, as it refreshes the scripts a yard already has. `contrib/byhand/README.md` holds these commands, as `contrib/peer/README.md` holds `return-branch`'s. The person's laptop needs a clone with push rights to the depot's remote, and the MCP address that `yardr edge status` prints.

### 3.7 Where this differs from the bead's first text

These are listed so the critique can check each against the code.

1. The bead's closing words for the tool say "then answer question `<n>` with done". That contradicts the settled rule. The words are as in 3.3 and 3.4, and the follow-up bead `yardr-w4cq` already has them so.
2. The take is refused for a session that is still `starting`, because `MarkRunning` replaces the handle whole (2.3).
3. Nothing clears the take when the session ends. It lives on that session (3.2).
4. `TakeBead` takes no `via` argument, which `yardr-w4cq` gives it. The way in is the context's, as for every device write (2.1).
5. `TakeBead` answers with the record and not the bead's words. So no method is added to `internal/rpc/user.go`, and the rpc change is three table rows of about five lines, not twenty.
6. The remote is the repository in `RemoteForm`, not a URL with its credentials cut. `return-branch`'s cut turns `git@host:path` into `ssh://host/path`, which another machine's git logs into as its own user. A path on the yard's machine is no use there. Whether to carry a URL is open question 1.
7. The member rule is the move's own, `ActMoveOut`, not a new action.
8. `take-branch` moves a checked-out branch with `git merge --ff-only`, reads `take.base` with `sed`, joins `upgradeScriptSources`, and is not embedded.
9. A bead from another yard, or in a train, is refused (3.2, check 4).
10. A refusal does not wrap `ErrTaken` (3.2, check 5).
11. The card that gates the take is the one that moves the bead: open, the person's own, of moves, for the stage and the stay the bead is in. The bead's text says any open card to the person, which a question someone put on the bead satisfies even after it has taken the stage's card of moves back (3.2, check 1). The answer names that card's number, which neither a list of questions nor the bead's view can give.
12. The bead says a taken bead that is left shows through `wait=1d` on the group. That holds only for a take made early in the stay: `waited` counts from the stage's entry and is told once for each stay (2.3), so a take made after it was told is followed by nothing. Section 5.3 asks the operator.

## 4. Left out

- The agent answering the card by itself. It would change `questionRule`, and the operator picked against it (ask 35945). It would save a turn of the person for each bead, and it would let an agent report an end nobody chose.
- B, the laptop as a yard of its own. It needs only the checkout words in the local MCP, because the code to give a bead to a peer and take its branch back exists. But it needs a second yard kept running and linked on the laptop, and the claim would still be needed there.
- A move without a card. A person whose card of moves was taken back after the take (3.4) moves the bead by hand, or the yardmaster does. The `answer` tool moves a bead only through a card, and a tool that moved one without it would be a new way for an agent to report an end.
- A checkout made by a tool. The agent runs the git it is told to, no git runs in either adapter, and the person's clone is the person's.
- Cleanup of the person's clone, and a "give back" tool. `yardr bead release` on the yard's machine frees a take. A person away from it writes to the yardmaster with `ask_the_yardmaster`.
- A view of taken work apart from the take's own line, and the edge's one-piece `what_is_happening` view of beads that are not the person's own. Both stay as they are. `take_this_work` carries the text of the bead it takes, and only after the store has checked that a card of moves waits for the caller.
- Naming the pushed commit. The agent's pick could carry it, and the script could hold the fetched head to it. Review and landing read exactly the head that was fetched, so the gain is only against another push to that branch between the person's pick and the fetch. The cost is a convention for words that ride on a pick.
- A remote other than `origin`. `return-branch` takes `YARDR_PUSH`. For the take, both sides would have to agree on a name, and the store cannot read a name from a group's `cmd`.
- Marking outside words in the answer. The answer prints a bead's body and notes as `onePiece` does. That does not carry the mark `bead show` puts above another yard's text (`BeadPeer.Marking`), which is why a bead from another yard is refused. Text from a contributor outside the yard reaches a person's agent through any tool that reads a bead. A better mark is a change to `onePiece`, for every tool.
- A pack that ships the flow. The README holds the flow's rules and the stage file. A pack would be one more thing to keep current, for a flow the operator writes once.

## 5. Open questions

These are the operator's to decide. Nothing above decides them, except that the proposal assumes the answer I recommend to each.

### 5.1 Should the answer carry a URL the agent can clone from?

- (a) No. The answer names the repository in `RemoteForm` and tells the agent to use the person's own clone of it. The cost is that a person with no clone is asked by their agent where to make one, once.
- (b) Yes, the depot's `origin` with its login and password cut, as `return-branch` cuts them. The cost is a security-sensitive function to port to Go. For the common SSH form `git@host:path` it also yields `ssh://host/path`, which another machine's git logs into as its own user, so the URL fails where it is most likely to be tried.
- (c) Yes, the form with `https://` put in front. The cost is a guess at the scheme. It is right only for hosts that serve public clones over https.

I would take (a). It needs no credential-cutting code, it cannot carry a secret, and the person's agent knows how its own machine reaches the host.

### 5.2 Should the take show in the web view, in footplate and in `what_is_happening`?

- (a) Not now. The take is in `bead show`, `session list` and the event log. The web view's activity feed tells the `taken` event by its name. The person who took it knows, and the card of moves stays open in their queue until they pick.
- (b) Yes. Serve `taken_by`, `taken_via` and `taken_at` on `BeadSession`, which is about 8 lines in `internal/store/decisions.go` with 11 left, and draw a line in each view. The cost is those lines, `docs/api.md`, and work in the web view and in the two apps, which live in other repositories. A take would then tell every device who has a bead.

I would take (a). Nobody has asked to see it elsewhere, and (b) can follow without changing anything above.

### 5.3 Does a take need a recovery signal of its own?

A take ends only when its session ends, by a release, a move, a close or a hold. No clock ends it. The yard's signal for a bead that waits too long in a manual group is `waited`, and it does not follow the take: it counts from the stage's entry and is told once for each stay (2.3). Say the group's `wait` is a day. A bead that sat two days before the person took it has already raised `waited`, and a take that is then forgotten raises nothing more. A take made in the first hour is followed by `waited` at the day, but the event names the group and the stage and not the take. So `wait=1d` tells of a bead that nobody takes. It is no signal of a forgotten take, which is what the bead's text took it for (3.7, item 12).

What does stand after a take is the card. A take answers nothing, so the card of moves stays open in the taker's queue and in the other members' queues, and `bead show` and `session list` say who holds the bead and since when.

- (a) Looking and `yardr bead release` are enough. A person or the yardmaster reads the owner line and frees the bead. The cost is that nobody is told of a forgotten take that came after the stay's `waited`, and that a person who has gone away keeps the bead until someone looks.
- (b) A take's own wait. The daemon raises `waited` for a taken session once the take is older than the group's `wait`, counted from `taken_at`. The cost is a second clock beside the stage's in `internal/dispatch/waits.go`, and a rule in the log that tells a `waited` of the take from one of the stay.
- (c) A lease on the group, say `take_for=2d`, that the daemon's pass ends by releasing the bead. The cost is a setting, a pass, and a rule for work pushed but not yet reported, which a release would orphan.

I would take (a). A take only claims, it is visible, and its card stays in front of the person who took it. The unreported branch stays on the person's remote whatever the yard does. (b) can follow without changing anything above, if the first real beads show a forgotten take.

## 6. The beads it would become

Three beads were filed from the bead's first text: `yardr-w4cq`, `yardr-s5xp` and `yardr-hosted-wng6`, each in backlog. This design changes none of them. Where it differs from what they say, 3.7 lists it, and what follows is the text each should have once the design is decided. They are in the order they land.

### 6.1 `yardr-w4cq`: take a bead waiting for you over MCP

**Goal.** A person's agent, reaching the yard over MCP, takes a bead that waits for that person in a manual group's stage. The bead shows as taken by that person, a second taker is refused, and the agent is told where to start and ends by showing the person the card. It depends on this design only. The edge's bead waits for it. Size medium, difficulty 3.

**Where to look.** Sections 2.1 to 2.5 name the files. For the card the take needs, `putStageAsks` and `latestStayEntry` in `internal/store/stageasks.go`, `withdrawMoves` in `stageaskstakeback.go`, and `FallThroughStageAsk` in `stageaskscrew.go`, which reads a stay's cards by the stage and the entry. Before the plan, run `sh .yardr/test sizes <path>` for each file to edit. `routing.go`, `beads.go`, `policy.go`, `cli/beads.go` and `rpc/user.go` have no room, and `mcp/tools.go` has 43 lines.

**What to do.**

1. `internal/store/take.go`, new. `TakeBead`, `Taken` (with `Card`) and `Session.TakenBy` as in 3.2: no `via` argument, the open card of moves for the stay (check 1), the `ActMoveOut` rule, the `running` check, the refusals of checks 4 and 5, `take.base`, and the `taken` event with its row in `eventDataTold`. Then `store.API`, `rpc.Access` (`Admin`), `Calls`, `selfArg`, the generated client, `apiCalls` and the generated section of docs/api.md.
2. `internal/mcp`. The `ToolDef` in `Tools()` and the eleven in its comments, `TakeBead` on `Yard`, and `take.go` with `Service.TakeThisWork` and the words of 3.3, whose closing words and structured `question` name `Taken.Card`. The `-dump-golden` output is the edge's input.
3. `bead show` and `session list` as in 3.2, with no line added to `internal/cli/beads.go`.
4. Docs. The take goes under the manual runner in docs/groups.md. A sentence goes in docs/edge.md where it gives the MCP address. The `taken` event goes in the table of events in docs/web.md, with the words the feed gives it.

**Done when.**

- Store tests on a throwaway store with a real git depot show the card's refusals. A person with no card on the bead. A person whose only open ask on it is an ordinary question, put after the stage's card of moves, which took the card back (`AddAsk`): refused, though the person has an open ask on the bead. A bead that entered the stage while such a question stood, so that no card was put. A card put aside. A stage whose card is not of moves. A group that asks its crew member first, before the card falls through to the person.
- The same tests show the card's successes. The person's card of moves for the stay the bead is in, with the answer naming that card's number and not another. The same person after the card falls through from a crew member. A bead that left the stage and came back, with the card of its new stay.
- Store tests show the other refusals. A non-member. A session still `starting`, after which a take following `MarkRunning` succeeds. A second user, told the first's name, connection and time. A bead from another yard, a child of a train, a depot with no `origin`, and a `file://` origin. A bead nobody holds. A session that ended between the read and the write, which fails whole.
- The same tests show the successes. The same user twice gets one record and one `take.base`, and a repeat after a question took the card back is refused. A depot with no `Base` records the working-tree commit. A release ends the take, the new session has none, and a second take reuses `take.base`.
- Extend the existing session, claim and stage-ask tests in `internal/store` where one drives the path. Use the take's own test file where none does, and say which in the note.
- An MCP test drives `take_this_work` with the checkout lines of 3.3 pinned character for character, for a first take, a repeat and a dir depot. It checks that the closing words name the card's number, the one `TakeBead` answered with, even where the piece has other open questions of the person, and say nothing of answering by itself. The tool count and the golden are updated.
- `bead show` and `session list` print the take, with a test of each.
- `go test` passes for the packages it touches. `internal/store` grows by about 145 lines and `internal/rpc` by about 5, both under their ceilings.

### 6.2 `yardr-s5xp`: `contrib/byhand/take-branch`

**Goal.** After a person's agent has pushed `yard/<bead>`, the exec stage `fetch` brings it into the yard's checkout, so review and landing see the work. A branch that is missing, empty, or not built on the bead's base goes back to `work` with git's words. It depends on this design only. Its tests write `take.base` by hand, so it can land before or after `yardr-w4cq`. Size small, difficulty 2.

**Where to look.** `contrib/peer/return-branch` and its README give the shape. `TakePeerBranch` gives the fetch and the fast-forward. `internal/cli/upgrade_scripts.go` and docs/upgrade.md give the list. The test harness of `contrib/peer` builds yardr and runs a real server. This script needs only git and four `yardr` commands, so its tests use a stand-in `yardr` from `internal/scripttest`. It prints a canned `bead show --json` and records `done`, `note` and `hold`. The tests run real git over temporary repositories, with a bare one as the remote, and build nothing.

**What to do.** The script of 3.5. `contrib/byhand/README.md`, with the flow's rules, the stage file's card and the commands of 3.6. The script in `upgradeScriptSources`, and in the count docs/upgrade.md gives. `byhand` in the `contrib/` line of AGENTS.md, in the same commit, since the directory holds a Go test package.

**Done when.** The test of `contrib/byhand` covers these cases:

- a good push, which reports `done` and leaves the local branch at the pushed head;
- a depot with an empty base;
- a pushed branch with unrelated history, a missing branch, and a branch with no commit beyond the base, each `failed`;
- a retry after a failed review where the second push fast-forwards the first, with the branch checked out in a worktree, which reports `done` and moves the worktree;
- a local branch the fetched head does not descend from, which reports `failed` and leaves the local branch unchanged;
- no `take.base`, which holds the bead;
- a dir depot, which exits 2.

`shellcheck` is clean on the script, as the gate's scan holds every script, and the suite passes.

### 6.3 `yardr-hosted-wng6`: `take_this_work` on the edge

**Goal.** A person's agent connected through the edge's MCP address gets the same `take_this_work` tool as yardr's local MCP, with the same schema and the same words, carried down the link as a device call made as the connection's user. It is blocked by `yardr-w4cq`, because the golden is written from the `Tools()` that bead lands. Size small, difficulty 2.

**Where to look.** The header of `router/internal/router/mcpcontract.go` says how to regenerate both golden files from a yardr checkout, and to name the commit there. `mcpcontract_test.go` holds the parity test, which wants a fixed count of tools. `mcptools.go` has `answer` as the model of a call that writes as the user. `mcpyard.go` has `AnswerAsk` as the shape of a device call. `mcprender.go` holds the words.

**What to do.** Regenerate `testdata/mcp-tools.json` and `mcp-words.json` at the commit where `yardr-w4cq` landed. Add the constant, `mcpYard.TakeBead(ctx, id)` calling the device method with `bead` and `actor: y.user`, the dispatch, and the renderer for the words of 3.3, which reads the number of the card from the yard's answer (`card`) and names no other. Set the parity count to eleven.

**Done when.** `go test ./router/...` passes, the parity test included. A test against a fake yard checks four things. The device call is `TakeBead`, made as the connection's user. The rendered lines for a first take, a repeat and a dir depot are the ones the yardr test pins. The question number in the closing words and in the structured `question` is the `card` the yard's answer names, though the piece's own words list more questions of the person. A refusal is carried in the yard's words as it stands.

### 6.4 After the three

The yardmaster sets the yard up by cards (3.6). The first real bead sent through `by-hand` is then the trial of the whole. It runs a take, a push from another machine, a pick, a fetch and a review.
