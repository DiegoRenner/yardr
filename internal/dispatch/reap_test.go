package dispatch_test

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"yardr.dev/yardr/internal/dispatch"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// barrierRunner is a fakeRunner whose Status calls block until the
// test releases them, counting how many are in flight at once: the
// asks reap fans out are seen overlapping, and never past its bound.
type barrierRunner struct {
	*fakeRunner
	release  chan struct{}
	blocking atomic.Bool
	statuses sync.Map // session id -> the status Status reports for it

	inFlight atomic.Int32
	maxSeen  atomic.Int32
}

func (r *barrierRunner) Status(_ context.Context, h map[string]any) (string, error) {
	id, _ := h["session"].(string)
	if r.blocking.Load() {
		n := r.inFlight.Add(1)
		for {
			if m := r.maxSeen.Load(); n <= m || r.maxSeen.CompareAndSwap(m, n) {
				break
			}
		}
		<-r.release
		r.inFlight.Add(-1)
	}
	st, _ := r.statuses.Load(id)
	if st == nil {
		return "working", nil
	}
	return st.(string), nil
}

// Reap asks its running sessions' runners side by side, at most eight
// at once, and applies what they answer in session order: blocked
// sessions are reported once, gone ones ended, the rest left live,
// exactly as the serial asking applied them.
func TestReapJudgesSessionsSideBySide(t *testing.T) {
	t.Parallel()
	s := storetest.New(t)
	r := &barrierRunner{fakeRunner: &fakeRunner{dead: map[string]bool{}}, release: make(chan struct{})}
	d := &dispatch.Dispatcher{Store: s, Runners: map[string]dispatch.Runner{"fake": r}}
	ctx := context.Background()
	must(t, s.PutGroup(ctx, store.Group{Name: "builders", Runner: "fake", Limit: 20}, "me"))
	_, err := s.AddRoute(ctx, store.Route{Stage: "new", Group: "builders"}, "me")
	must(t, err)
	const beads = 12
	for i := 0; i < beads; i++ {
		_, err := s.CreateBead(ctx, store.NewBead{Title: "x"}, "me")
		must(t, err)
	}
	// One start per group is in flight at a time, so the twelve take
	// some passes to all stand.
	for range 20 {
		must(t, d.Reconcile(ctx))
		if live, err := s.Sessions(ctx, false); err == nil && len(live) == beads {
			break
		}
	}
	live, err := s.Sessions(ctx, false)
	must(t, err)
	if len(live) != beads {
		t.Fatalf("live sessions = %d, want %d started", len(live), beads)
	}
	// Two blocked, two gone, the rest working.
	blocked := map[string]string{} // bead -> session
	gone := map[string]string{}
	wantEvents := make([]string, 0, 4)
	for i, sess := range live {
		switch {
		case i < 2:
			r.statuses.Store(sess.ID, "blocked")
			blocked[sess.Bead] = sess.ID
			wantEvents = append(wantEvents, sess.ID)
		case i < 4:
			r.statuses.Store(sess.ID, "")
			gone[sess.Bead] = sess.ID
			wantEvents = append(wantEvents, sess.ID)
		default:
			r.statuses.Store(sess.ID, "working")
		}
	}

	r.blocking.Store(true)
	done := make(chan error, 1)
	go func() { done <- d.Reconcile(ctx) }()
	// The asks overlap up to the bound and no further: eight in flight
	// is the effect waited for, and a ninth joining it is watched for
	// on the way to releasing them.
	deadline := time.Now().Add(dispatch.WaitFuse)
	for r.maxSeen.Load() < 8 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := r.maxSeen.Load(); got != 8 {
		t.Fatalf("status calls in flight = %d, want 8 held at the bound", got)
	}
	stable := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(stable) {
		if got := r.maxSeen.Load(); got != 8 {
			t.Fatalf("status calls in flight = %d past the bound of 8", got)
		}
		time.Sleep(5 * time.Millisecond)
	}
	close(r.release)
	select {
	case err := <-done:
		must(t, err)
	case <-time.After(dispatch.WaitFuse):
		t.Fatal("the fanned-out pass did not finish")
	}
	r.blocking.Store(false)
	if got := r.maxSeen.Load(); got != 8 {
		t.Fatalf("most status calls at once = %d, want 8", got)
	}

	// Applied as the serial order applied them.
	for bead := range blocked {
		if n := len(eventKinds(t, s, bead, "session_blocked")); n != 1 {
			t.Fatalf("session_blocked for %s = %d, want 1", bead, n)
		}
	}
	for bead := range gone {
		if n := len(eventKinds(t, s, bead, "session_died")); n != 1 {
			t.Fatalf("session_died for %s = %d, want 1", bead, n)
		}
	}
	live, err = s.Sessions(ctx, false)
	must(t, err)
	if len(live) != beads-2 {
		t.Fatalf("live sessions after the pass = %d, want %d (the gone two ended)", len(live), beads-2)
	}
	events, err := s.Events(ctx, "", 500)
	must(t, err)
	wantSet := make(map[string]bool, len(wantEvents))
	for _, id := range wantEvents {
		wantSet[id] = true
	}
	sort.Slice(events, func(i, j int) bool { return events[i].Seq < events[j].Seq })
	// Sessions returned by the store are the pass's order. Their observable
	// events must keep that order even though the runner asks overlap.
	var gotEvents []string
	for _, event := range events {
		if event.Kind != "session_blocked" && event.Kind != "session_died" {
			continue
		}
		id, _ := event.Data["session"].(string)
		if wantSet[id] {
			gotEvents = append(gotEvents, id)
		}
	}
	if !slices.Equal(gotEvents, wantEvents) {
		t.Fatalf("applied session events = %v, want the session order %v", gotEvents, wantEvents)
	}

	// Once more, unblocked: the blocked two are not reported again.
	must(t, d.Reconcile(ctx))
	for bead := range blocked {
		if n := len(eventKinds(t, s, bead, "session_blocked")); n != 1 {
			t.Fatalf("session_blocked for %s after another pass = %d, want still 1", bead, n)
		}
	}
}

// exitRunner is a fakeRunner that records how its sessions' processes
// ended, as an exec session's reaper does: exits is what Exit answers per
// session, absent for none recorded, and onExit runs as it is asked, where a
// test has the script move its own bead as it exits.
type exitRunner struct {
	*fakeRunner
	mu     sync.Mutex
	exits  map[string]dispatch.Exit
	onExit func(session string)
}

func (r *exitRunner) Exit(_ context.Context, h map[string]any, lines int) (dispatch.Exit, bool) {
	id, _ := h["session"].(string)
	if r.onExit != nil {
		r.onExit(id)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	x, ok := r.exits[id]
	return x, ok
}

// A group that has its sessions ended by their exit moves the bead of one
// whose process is gone without a move: done on status 0, failed on any
// other, with the end of its log as the note, and the session ends with the
// move. Without the setting, with no exit recorded (a process nothing could
// wait for), or with a move the stage's flow has no edge for, the session
// ends as died, as it always did; a script that moved its own bead as it
// exited keeps its move, with no refusal logged against it.
func TestReapEndsASessionByItsExit(t *testing.T) {
	t.Parallel()
	const tail = "pushed 4 commits\nstaging answered 502"
	for _, c := range []struct {
		name      string
		stage     string         // the stage the bead is in; gate has a failed edge, plain none
		setting   bool           // the group has exit=outcome
		exit      *dispatch.Exit // what the runner recorded; nil for nothing
		moves     bool           // the script moves its own bead as it exits
		wantStage string
		wantDied  string // the reason of the session_died the bead has, "" for none
		wantNote  string // what the yard's note on the bead says, "" for none
	}{
		{name: "status 0 is done", stage: "gate", setting: true, exit: &dispatch.Exit{Code: 0, Tail: tail},
			wantStage: "staged", wantNote: "exited with status 0, so the yard reported done"},
		{name: "any other status is failed", stage: "gate", setting: true, exit: &dispatch.Exit{Code: 3, Tail: tail},
			wantStage: "rejected", wantNote: "exited with status 3, so the yard reported failed"},
		{name: "a signal's status is failed", stage: "gate", setting: true, exit: &dispatch.Exit{Code: 137},
			wantStage: "rejected", wantNote: "exited with status 137, so the yard reported failed"},
		{name: "without the setting it died", stage: "gate", exit: &dispatch.Exit{Code: 0, Tail: tail},
			wantStage: "gate", wantDied: "runner reports the work is gone"},
		{name: "with no exit recorded it died", stage: "gate", setting: true,
			wantStage: "gate", wantDied: "runner reports the work is gone"},
		{name: "a move the flow has no edge for died", stage: "plain", setting: true, exit: &dispatch.Exit{Code: 1, Tail: tail},
			wantStage: "plain", wantDied: "exit status 1 could not move the bead"},
		{name: "a script's own move stands", stage: "gate", setting: true, exit: &dispatch.Exit{Code: 3, Tail: tail}, moves: true,
			wantStage: "staged"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			s := storetest.New(t)
			r := &exitRunner{fakeRunner: &fakeRunner{dead: map[string]bool{}}, exits: map[string]dispatch.Exit{}}
			d := &dispatch.Dispatcher{Store: s, Runners: map[string]dispatch.Runner{"exec": r}, Backoff: time.Hour, MaxAttempts: 5}
			must(t, s.PutDepot(ctx, store.Depot{Name: "web", Path: t.TempDir()}, "me"))
			flow, err := store.ParseFlow("gate -> staged on done | rejected on failed\nplain -> staged on done\nstaged terminal\nrejected terminal\n")
			must(t, err)
			flow.Name = "web"
			_, err = s.PutFlow(ctx, *flow, "me")
			must(t, err)
			must(t, s.SetFlowPointer(ctx, "web", "", "web", "me"))
			cfg := map[string]any{"cmd": "scripts/stage"}
			if c.setting {
				cfg[store.GroupExit] = store.ExitOutcome
			}
			must(t, s.PutGroup(ctx, store.Group{Name: "stager", Runner: "exec", Limit: 1, Config: cfg}, "me"))
			for _, stage := range []string{"gate", "plain"} {
				_, err = s.AddRoute(ctx, store.Route{Stage: stage, Group: "stager"}, "me")
				must(t, err)
			}
			bead, err := s.CreateBead(ctx, store.NewBead{Title: "stage it", Stage: c.stage, Depot: "web"}, "me")
			must(t, err)
			must(t, d.Reconcile(ctx))
			dispatch.WaitStartsIdle(d)
			running, err := s.ListSessions(ctx, store.SessionFilter{Running: true})
			must(t, err)
			if len(running) != 1 {
				t.Fatalf("running sessions = %d, want 1", len(running))
			}
			sess := running[0].ID
			if c.exit != nil {
				r.exits[sess] = *c.exit
			}
			if c.moves {
				r.onExit = func(string) {
					_, err := s.Done(ctx, bead.ID, "done", "the script's own move", store.Expect{Stage: c.stage}, "stager")
					must(t, err)
				}
			}
			r.mu.Lock()
			r.dead[sess] = true
			r.mu.Unlock()
			must(t, d.Reconcile(ctx))

			got, err := s.GetBead(ctx, bead.ID)
			must(t, err)
			if got.Stage != c.wantStage || got.Session != nil {
				t.Fatalf("bead at %s with session %v, want %s with none", got.Stage, got.Session, c.wantStage)
			}
			ended, err := s.GetSession(ctx, sess)
			must(t, err)
			died := eventKinds(t, s, bead.ID, "session_died")
			switch {
			case c.wantDied == "":
				if len(died) != 0 || ended.State != "done" {
					t.Errorf("session %s with %d session_died events, want done with none", ended.State, len(died))
				}
			case len(died) != 1 || !strings.Contains(fmt.Sprint(died[0].Data["reason"]), c.wantDied) || ended.State != "died":
				t.Errorf("session %s with session_died %v, want died saying %q", ended.State, died, c.wantDied)
			}
			if refused := eventKinds(t, s, bead.ID, store.MoveRefused); len(refused) != 0 {
				t.Errorf("the exit's move was logged as refused: %v", refused)
			}
			notes, err := s.Notes(ctx, bead.ID)
			must(t, err)
			var yard []string
			for _, n := range notes {
				if n.Author == "yard" {
					yard = append(yard, n.Text)
				}
			}
			switch {
			case c.wantNote == "":
				if len(yard) != 0 {
					t.Errorf("the yard noted %q, want no note", yard)
				}
			case len(yard) != 1 || !strings.Contains(yard[0], c.wantNote) || !strings.Contains(yard[0], c.exit.Tail):
				t.Errorf("the yard's notes = %q, want one saying %q and carrying the log's end %q", yard, c.wantNote, c.exit.Tail)
			}
		})
	}
}
