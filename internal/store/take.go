package store

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

// The keys a take writes on the session's handle: who took the bead, the
// way the take came in (the device, or the connection's name), and when.
// The take lives on the session it claims, so every end of the session ends
// it and nothing is written to clear it (design yardr-w0wz 3.2).
const (
	TakenByKey  = "taken_by"
	TakenViaKey = "taken_via"
	TakenAtKey  = "taken_at"
)

// MetaTakeBase is the bead's metadata key for the commit a taken bead's
// branch starts from. It outlives the take, so a later take after a release
// starts from the same commit and the person's branch stays one history, and
// only TakeBead writes it (takeBaseUntouched).
const MetaTakeBase = "take.base"

// Taken is what a take recorded and what the checkout needs, and none of the
// bead's words: the tool reads those with Bead, which cuts them for a device.
type Taken struct {
	By  string    `json:"by"`            // who has it
	Via string    `json:"via,omitempty"` // through which connection
	At  time.Time `json:"at"`            // since when
	// Card is the number of the card of moves the take found: the one the
	// person answers to say how the work ended.
	Card uint64 `json:"card"`
	// Earlier is set where take.base was on the bead before this call;
	// Repeat where the call answered the same person's take on the same
	// session again. Earlier without Repeat is a later take, after the
	// bead was taken by someone and given back.
	Earlier bool `json:"earlier,omitempty"`
	Repeat  bool `json:"repeat,omitempty"`
	// Branch is yard/<bead>, Base the commit it starts from (take.base) and
	// Remote the depot's origin in RemoteForm; all three are empty for a
	// bead in a dir depot or with no depot.
	Branch string `json:"branch,omitempty"`
	Base   string `json:"base,omitempty"`
	Remote string `json:"remote,omitempty"`
}

// TakenBy reads the take on the session's handle; ok is false where the
// session carries none.
func (s Session) TakenBy() (by, via string, at time.Time, ok bool) {
	by, _ = s.Handle[TakenByKey].(string)
	if by == "" {
		return "", "", time.Time{}, false
	}
	via, _ = s.Handle[TakenViaKey].(string)
	at, _ = time.Parse(time.RFC3339, fmt.Sprint(s.Handle[TakenAtKey]))
	return by, via, at, true
}

// takeCheckout is what TakeBead reads before its write: git must not run
// inside one. err is why the bead cannot be worked from another machine,
// told only once the write's checks pass, so a person who may not take it
// learns nothing of the depot.
type takeCheckout struct {
	git bool
	// path is the depot's repository; ref is the bead's own base, still to
	// resolve, where no take set take.base, and base the commit.
	path, ref, base string
	resolve         bool
	remote          string
	err             error
}

// TakeBead claims for actor the bead that a manual group holds and that waits
// for actor's pick on the stage's card of moves (design yardr-w0wz 3.2). The
// take is written on the live session's handle, the first take of a bead in a
// git depot sets take.base, and a "taken" event is logged. A second take by
// the same person changes nothing and answers as the first.
func (s *Store) TakeBead(ctx context.Context, bead, actor string) (*Taken, error) {
	var co takeCheckout
	var id string
	if err := s.read(func(tx *bolt.Tx) error {
		row, err := loadBead(tx, bead)
		if err != nil {
			return err
		}
		id = row.ID
		return takeReadDepot(tx, row, &co)
	}); err != nil {
		return nil, err
	}
	if co.git {
		co.err = takeResolve(ctx, &co)
	}
	if s.takeRead != nil {
		s.takeRead()
	}
	var out *Taken
	err := s.writeVia(ctx, func(w *wtx) error {
		var err error
		out, err = w.take(ctx, id, actor, co)
		return err
	})
	return out, err
}

// takeReadDepot fills co with the depot's repository and the base the branch
// starts from: take.base where a take set it, else the bead's own base, for
// takeResolve to resolve outside the read.
func takeReadDepot(tx *bolt.Tx, row *beadRow, co *takeCheckout) error {
	if row.Depot == nil {
		return nil
	}
	var d Depot
	if ok, err := get(tx, bDepots, *row.Depot, &d); err != nil || !ok || d.IsDir() {
		return err
	}
	co.git, co.path = true, d.Path
	if base, _ := row.Metadata[MetaTakeBase].(string); base != "" {
		co.base = base
		return nil
	}
	f, err := familyOf(tx, row)
	if err != nil {
		return err
	}
	co.ref, co.resolve = f.Base, true
	return nil
}

// takeResolve reads the commit the branch starts from, where no take chose
// it yet, and the depot's origin. A depot with no Base starts from the commit
// its working tree is at. A remote that is a path on this machine is none
// another machine can push to.
func takeResolve(ctx context.Context, co *takeCheckout) error {
	if co.resolve {
		ref := cmp.Or(co.ref, "HEAD")
		out, err := git(ctx, co.path, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
		if err != nil {
			return fmt.Errorf("its base %s does not resolve to a commit in its repository: ask the yardmaster", ref)
		}
		co.base = strings.TrimSpace(string(out))
	}
	form, err := remoteForm(ctx, Depot{Path: co.path}, "origin")
	if err != nil || strings.HasPrefix(form, "file://") {
		return fmt.Errorf("its repository has no remote another machine can push to, so it cannot be worked from another machine: ask the yardmaster")
	}
	co.remote = form
	return nil
}

// take is TakeBead's write: the five checks of the design in their order,
// then the record.
func (w *wtx) take(ctx context.Context, id, actor string, co takeCheckout) (*Taken, error) {
	row, err := w.loadBead(id)
	if err != nil {
		return nil, err
	}
	// 1. The card of moves for this stay, open and the actor's own: what the
	// yard offers a person as the stage's move is what they may take.
	entry, err := latestStayEntry(w.Tx, row.UUID)
	if err != nil {
		return nil, err
	}
	notes, err := beadNotes(w.Tx, row.UUID)
	if err != nil {
		return nil, err
	}
	var card uint64
	for _, r := range ResolveAsks(notes, now()) {
		if r.AskErr == nil && r.State == AskOpen && r.Ask.Moves && r.Ask.To == actor && r.Ask.Stage == row.Stage && r.Ask.Entry == entry {
			card = r.Note.Seq
		}
	}
	if card == 0 || row.Status != "open" {
		return nil, fmt.Errorf("%s: no question waits for you to move this piece of work, so there is nothing of it for you to take", id)
	}
	// 2. A live manual session holds it, running: MarkRunning replaces a
	// starting session's handle whole, which would lose the take.
	sess, found := new(Session), false
	if row.Session != nil {
		if found, err = get(w.Tx, bSessions, *row.Session, sess); err != nil {
			return nil, err
		}
	}
	switch {
	case !found || !sess.live():
		return nil, fmt.Errorf("%s: nobody holds this piece of work yet, so it cannot be taken: ask again in a moment (a group with all the work it may hold takes no more until some moves on)", id)
	case !sess.Manual():
		return nil, fmt.Errorf("%s: this piece of work is worked by the yard's agents or a script, so there is nothing to take", id)
	case sess.State != "running":
		return nil, fmt.Errorf("%s: this piece of work is being picked up right now: ask again in a moment", id)
	}
	// 3. A take is half of a move: whoever may not move it on may not take it.
	g, err := stageGroup(w.Tx, row)
	if err != nil {
		return nil, err
	}
	if err := w.may(ctx, actor, ActMoveOut, Object{Kind: KindBead, Name: row.ID, Group: g, row: row}); err != nil {
		return nil, err
	}
	// 4. Another yard's words, or a branch kept on this yard, stay here.
	if p, err := peerBeadOf(w.Tx, row.UUID); err != nil {
		return nil, err
	} else if train, err := parentTrain(w.Tx, row.UUID); err != nil {
		return nil, err
	} else if p != nil || train != nil {
		return nil, fmt.Errorf("%s: this piece of work is not for taking from another machine", id)
	}
	// 5. Nobody else has it. Not ErrTaken: the socket's client turns that
	// code back into the bare sentinel and drops the sentence.
	by, via, at, taken := sess.TakenBy()
	if taken && by != actor {
		through := ""
		if via != "" {
			through = " through " + via
		}
		return nil, fmt.Errorf("%s: %s has taken this piece of work already%s, since %s; %s or the yardmaster can give it back", id, by, through, at.Local().Format("01-02 15:04"), by)
	}
	if co.err != nil {
		return nil, fmt.Errorf("%s: %w", id, co.err)
	}
	// The commit kept on the bead wins over the one read before the write: a
	// take in between may have kept one.
	// A store from before the key was reserved may hold any text there, and
	// the base goes into git commands another machine is told to run.
	base, _ := row.Metadata[MetaTakeBase].(string)
	if base != "" && co.git && !isHexSHA(base) {
		return nil, fmt.Errorf("%s: its %s is not a commit, so the yard cannot say where its branch starts: ask the yardmaster", id, MetaTakeBase)
	}
	earlier := base != ""
	out := &Taken{By: actor, Card: card, Earlier: earlier, Repeat: taken}
	if co.git {
		out.Branch, out.Base, out.Remote = Branch(row.ID), cmp.Or(base, co.base), co.remote
	}
	if taken {
		out.Via, out.At = via, at
		return out, nil
	}
	out.Via, out.At = w.viaOf(actor), now().UTC().Truncate(time.Second)
	h := maps.Clone(sess.Handle)
	if h == nil {
		h = map[string]any{}
	}
	h[TakenByKey], h[TakenAtKey] = actor, out.At.Format(time.RFC3339)
	if out.Via != "" {
		h[TakenViaKey] = out.Via
	}
	sess.Handle = h
	if err := putSession(w.Tx, sess); err != nil {
		return nil, err
	}
	if co.git && !earlier {
		old := *row
		old.Metadata = maps.Clone(row.Metadata)
		if row.Metadata == nil {
			row.Metadata = map[string]any{}
		}
		row.Metadata[MetaTakeBase] = co.base
		if _, err := w.saveBead(&old, row, actor); err != nil {
			return nil, err
		}
	}
	return out, w.event(row.UUID, "taken", actor, map[string]any{"group": sess.Group, "session": sess.ID})
}

// takeBaseUntouched refuses a metadata patch that sets, changes or removes
// take.base, for every actor: the fetch of a person's pushed branch checks it
// against that commit, so only TakeBead writes it.
func takeBaseUntouched(id string, meta map[string]any) error {
	if _, ok := meta[MetaTakeBase]; ok {
		return fmt.Errorf("bead %s: metadata %s is the commit a taken bead's branch starts from, written when the bead is taken and by nothing else", id, MetaTakeBase)
	}
	return nil
}

// takeBaseNotSupplied refuses a new bead with take.base in its initial
// metadata: only TakeBead can choose the commit a person's branch starts
// from.
func takeBaseNotSupplied(meta map[string]any) error {
	if _, ok := meta[MetaTakeBase]; ok {
		return fmt.Errorf("metadata %s is written when a bead is taken and cannot be supplied when creating one", MetaTakeBase)
	}
	return nil
}
