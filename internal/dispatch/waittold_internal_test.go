package dispatch

import (
	"context"
	"errors"
	"slices"
	"testing"

	"yardr.dev/yardr/internal/store"
)

// waitLog is a store that answers a bead's events with the ones it holds,
// oldest first as the store does, or with an error, and counts the reads.
type waitLog struct {
	store.API
	events []store.Event
	err    error
	reads  int
}

func (l *waitLog) Events(context.Context, string, int) ([]store.Event, error) {
	l.reads++
	return l.events, l.err
}

// LogDispatch keeps what is told, newest last, so a later read finds it.
func (l *waitLog) LogDispatch(_ context.Context, _, kind, _ string, data map[string]any) error {
	l.events = append(l.events, store.Event{Kind: kind, Data: data})
	return nil
}

// told is the kinds of the events l holds, oldest first.
func (l *waitLog) told() []string {
	kinds := make([]string, 0, len(l.events))
	for _, e := range l.events {
		kinds = append(kinds, e.Kind)
	}
	return kinds
}

// A limits_wait ends the group and quota waits told before it: the one the
// bead meets once the answer lands is told again, newer than the limits_wait,
// by this daemon and by a new one that reads the log. Without a limits_wait
// between them, a group_wait and a quota_wait alternating are told once each.
func TestALimitsWaitEndsTheWaitsToldBeforeIt(t *testing.T) {
	t.Parallel()
	route := &store.Route{ID: "r1"}
	paused := []waitedGroup{{Group: "muse-wonder", Reason: "group muse-wonder is paused (limit 0)"}}
	tell := map[string]func(*Dispatcher, store.Bead){
		"group_wait": func(d *Dispatcher, b store.Bead) {
			d.reportGroupWait(context.Background(), b, route, paused)
		},
		"limits_wait": func(d *Dispatcher, b store.Bead) {
			d.reportLimitsWait(context.Background(), b, route,
				store.RouteChoice{Group: "muse-wonder", Unknown: "the limits of muse-wonder were not known"})
		},
		// chooseGroup logs a quota_wait inline, behind this same gate.
		"quota_wait": func(d *Dispatcher, b store.Bead) {
			if !d.notedWait(context.Background(), b, "quota_wait", route.ID) {
				_ = d.Store.LogDispatch(context.Background(), b.ID, "quota_wait", actor,
					map[string]any{"stage": b.Stage, "route": route.ID})
			}
		},
	}
	for _, tc := range []struct {
		name   string
		passes []string // the wait each pass meets; "restart" replaces the daemon
		want   []string // the events told, oldest first
	}{
		{
			name:   "a group wait after a limits wait is told again",
			passes: []string{"group_wait", "limits_wait", "group_wait", "group_wait"},
			want:   []string{"group_wait", "limits_wait", "group_wait"},
		},
		{
			name:   "a quota wait after a limits wait is told again",
			passes: []string{"quota_wait", "limits_wait", "quota_wait", "quota_wait"},
			want:   []string{"quota_wait", "limits_wait", "quota_wait"},
		},
		{
			name:   "a group wait and a quota wait alternating are told once each",
			passes: []string{"group_wait", "quota_wait", "group_wait", "quota_wait"},
			want:   []string{"group_wait", "quota_wait"},
		},
		{
			name:   "a limits wait is told once though the answer is cold again",
			passes: []string{"limits_wait", "group_wait", "limits_wait"},
			want:   []string{"limits_wait", "group_wait"},
		},
		{
			name:   "a new daemon tells the group wait the limits wait ended",
			passes: []string{"group_wait", "limits_wait", "restart", "group_wait", "group_wait"},
			want:   []string{"group_wait", "limits_wait", "group_wait"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			l := &waitLog{}
			d := &Dispatcher{Store: l}
			d.defaults()
			b := store.Bead{ID: "yd-aaaa", Stage: "new"}
			for _, p := range tc.passes {
				if p == "restart" {
					d = &Dispatcher{Store: l}
					d.defaults()
					continue
				}
				tell[p](d, b)
			}
			if got := l.told(); !slices.Equal(got, tc.want) {
				t.Fatalf("told %v, want %v", got, tc.want)
			}
		})
	}
}

// A daemon that has told no wait of a bead takes what an earlier one told from
// the bead's log, once: the newest wait of each kind in the bead's stay in its
// stage, which a claim or an advance ends.
func TestNotedWaitStartsFromTheWaitsInTheLog(t *testing.T) {
	t.Parallel()
	wait := func(kind, stage, route string) store.Event {
		return store.Event{Kind: kind, Data: map[string]any{"stage": stage, "route": route}}
	}
	quota := func(route string) store.Event { return wait("quota_wait", "new", route) }
	group := func(route string) store.Event { return wait("group_wait", "new", route) }
	type ask struct {
		kind, route string
		told        bool
	}
	for _, tc := range []struct {
		name  string
		log   []store.Event // oldest first
		prior string        // a kind of another report this daemon told of the bead first
		err   error         // what the read of the log answers with
		asks  []ask
		reads int // reads of the log over all the asks
	}{
		{name: "an empty log is told once", asks: []ask{{"quota_wait", "r1", false}, {"quota_wait", "r1", true}}, reads: 1},
		{name: "a wait in the log is told", log: []store.Event{quota("r1")}, asks: []ask{{"quota_wait", "r1", true}}, reads: 1},
		{name: "a limits wait in the log is told", log: []store.Event{wait("limits_wait", "new", "r1")}, asks: []ask{{"limits_wait", "r1", true}}, reads: 1},
		{
			name:  "one read seeds every kind it finds, and only those",
			log:   []store.Event{group("r1"), quota("r1")},
			asks:  []ask{{"quota_wait", "r1", true}, {"group_wait", "r1", true}, {"limits_wait", "r1", false}},
			reads: 1,
		},
		{
			// reportLimitsWait cleared them as it told the limits_wait.
			name:  "a limits wait ends the group and quota waits before it",
			log:   []store.Event{group("r1"), quota("r1"), wait("limits_wait", "new", "r1")},
			asks:  []ask{{"limits_wait", "r1", true}, {"group_wait", "r1", false}, {"quota_wait", "r1", false}},
			reads: 1,
		},
		{
			name:  "a group wait after a limits wait stands",
			log:   []store.Event{wait("limits_wait", "new", "r1"), group("r1")},
			asks:  []ask{{"group_wait", "r1", true}, {"limits_wait", "r1", true}},
			reads: 1,
		},
		{name: "another route is another wait", log: []store.Event{quota("r1")}, asks: []ask{{"quota_wait", "r2", false}, {"quota_wait", "r2", true}}, reads: 1},
		{name: "the newest wait of a kind stands", log: []store.Event{quota("r1"), quota("r2")}, asks: []ask{{"quota_wait", "r2", true}}, reads: 1},
		{
			name:  "a claim ends the stay",
			log:   []store.Event{quota("r1"), {Kind: "claimed", Data: map[string]any{"stage": "new"}}},
			asks:  []ask{{"quota_wait", "r1", false}, {"quota_wait", "r1", true}},
			reads: 1,
		},
		{
			name:  "an advance ends the stay",
			log:   []store.Event{quota("r1"), {Kind: "advanced", Data: map[string]any{"to": "new"}}},
			asks:  []ask{{"quota_wait", "r1", false}},
			reads: 1,
		},
		{name: "a wait in another stage is not this one's", log: []store.Event{wait("quota_wait", "review", "r1")}, asks: []ask{{"quota_wait", "r1", false}}, reads: 1},
		{
			// reportOnce's kinds share the bead's slot, and a pass may reach
			// one of them before a wait.
			name:  "another kind's report does not stand for the waits",
			log:   []store.Event{quota("r1")},
			prior: "capped",
			asks:  []ask{{"quota_wait", "r1", true}},
			reads: 1,
		},
		{
			name:  "a read that fails seeds nothing and is not tried again",
			log:   []store.Event{quota("r1")},
			err:   errors.New("the store is gone"),
			asks:  []ask{{"quota_wait", "r1", false}, {"quota_wait", "r1", true}},
			reads: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			l := &waitLog{events: tc.log, err: tc.err}
			d := &Dispatcher{Store: l}
			d.defaults()
			b := store.Bead{ID: "yd-aaaa", Stage: "new"}
			if tc.prior != "" {
				d.noted(b.ID, tc.prior, "new|other")
			}
			for _, a := range tc.asks {
				if got := d.notedWait(context.Background(), b, a.kind, a.route); got != a.told {
					t.Errorf("notedWait(%s, %s) = %t, want %t", a.kind, a.route, got, a.told)
				}
			}
			if l.reads != tc.reads {
				t.Errorf("reads of the log = %d, want %d", l.reads, tc.reads)
			}
		})
	}
}
