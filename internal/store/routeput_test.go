package store_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/store"
)

// PutRoute follows one yard-default route through each rule of the call: the
// weight it asks of a client for every op, the route as the device read it,
// what it refuses of a depot's own routes and of a route that cannot stand,
// the removal that stays the operator's or the yardmaster's, and the answer
// that is its own undo.
func TestPutRoute(t *testing.T) {
	t.Parallel()
	s, ctx := defaultsYard(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	put := func(op, id string, add store.Route, e store.RouteEdit, expect *store.Route, weighed bool) (*store.RouteChange, error) {
		return s.PutRoute(ctx, op, id, add, e, expect, "jo", weighed)
	}
	refused := func(what string, err error, says string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%s = %v, want it refused saying %q", what, err, says)
		}
	}
	stands := func() []store.Route {
		t.Helper()
		routes, err := s.Routes(ctx)
		must(err)
		return routes
	}
	// written counts the route events, so that a refused call is seen to
	// have written none.
	written := func() (n int) {
		t.Helper()
		for _, kind := range []string{"route_added", "route_set", "route_removed"} {
			evs, err := s.EventsOfKind(ctx, kind, 100)
			must(err)
			n += len(evs)
		}
		return n
	}
	weighty := "changing a route is weighty (code): a client sends \"weighed\": true once its person has passed its gate"
	typ, note := "task", "hard work: strong group whatever the week says"
	spare := []store.RouteGroup{{Name: "spare"}}
	toSpare := store.RouteEdit{Group: &store.RouteGroup{Name: "spare", When: "Weekly<80"}, Else: &[]store.RouteGroup{}, Note: &note}

	// An add with weighed: the route is made, and the answer is it, as it is.
	ch, err := put("add", "", store.Route{Stage: "new", Type: &typ, Group: "builders", Else: spare}, store.RouteEdit{}, nil, true)
	must(err)
	added := ch.Is
	if added.ID == "" || ch.Was.ID != "" || added.Group != "builders" || added.Stage != "new" || !reflect.DeepEqual(routeByID(t, s, ctx, added.ID), added) {
		t.Fatalf("the add answered %+v, and the routes stand %+v", ch, stands())
	}
	if evs, err := s.EventsOfKind(ctx, "route_added", 10); err != nil || len(evs) != 1 || evs[0].Data["id"] != added.ID {
		t.Fatalf("route_added = %+v, %v; want the route", evs, err)
	}

	// No op passes without weighed, and each is refused before anything is
	// read: a route that is not there is refused for its weight first.
	n, was := written(), stands()
	for what, c := range map[string]struct {
		op, id string
		add    store.Route
	}{
		"an add":          {"add", "", store.Route{Stage: "review", Group: "reviewers"}},
		"a set":           {"set", added.ID, store.Route{}},
		"a removal":       {"rm", added.ID, store.Route{}},
		"a route no more": {"rm", "gone", store.Route{}},
		"an op unknown":   {"swap", added.ID, store.Route{}},
	} {
		_, err := put(c.op, c.id, c.add, toSpare, &added, false)
		refused(what+" without weighed", err, weighty)
	}
	if !reflect.DeepEqual(stands(), was) || written() != n {
		t.Errorf("a call refused for its weight wrote: the routes stand %+v", stands())
	}

	// An add of a key that stands is refused by the tie, whatever it brings,
	// a depot's own route and a link to a group the yard has not are refused,
	// and nothing is made.
	for what, c := range map[string]struct {
		route store.Route
		says  string
	}{
		"the same route":           {store.Route{Stage: "new", Type: &typ, Group: "builders", Else: spare}, "the same route; no add is needed"},
		"a note on the same chain": {store.Route{Stage: "new", Type: &typ, Group: "builders", Else: spare, Note: "again"}, "the same route's note differs"},
		"another chain of its key": {store.Route{Stage: "new", Type: &typ, Group: "reviewers"}, "route " + added.ID + " already takes these beads as a yard default"},
		"a depot's own route":      {store.Route{Stage: "review", Depot: routePtr("web"), Group: "reviewers"}, "a depot's own routes are set in its Line window"},
		"a group the yard has not": {store.Route{Stage: "review", Group: "no-group"}, "no-group"},
	} {
		_, err := put("add", "", c.route, store.RouteEdit{}, nil, true)
		refused("an add of "+what, err, c.says)
	}
	if !reflect.DeepEqual(stands(), was) || written() != n {
		t.Errorf("a refused add wrote: the routes stand %+v", stands())
	}

	// A set with the route as it was read: saved, with its chain and note
	// changed and the rest kept; the answer is the route as it was and as it
	// is, and route_set says so.
	ch, err = put("set", added.ID, store.Route{}, toSpare, &added, true)
	must(err)
	set := ch.Is
	if !reflect.DeepEqual(ch.Was, added) || set.ID != added.ID || set.GroupList() != "spare@Weekly<80" || set.Note != note || set.Stage != "new" || set.Type == nil || *set.Type != typ || !reflect.DeepEqual(routeByID(t, s, ctx, added.ID), set) {
		t.Fatalf("the set answered %+v, and the route stands %+v", ch, routeByID(t, s, ctx, added.ID))
	}
	e := routeSetEvent(t, s, ctx)
	if from, _ := e.Data["was"].(map[string]any); from["group"] != "builders" || e.Data["is"].(map[string]any)["group"] != "spare" {
		t.Errorf("route_set = %+v, want the route as it was and as it is", e.Data)
	}

	// A route changed since it was read is refused, naming both, for a set
	// and for a removal alike, and so is a note changed alone; nothing is
	// written. The route is held to what the device read, whoever the other
	// writer was.
	n, was = written(), stands()
	later, other, further := set, set, set
	later.Note = "someone else's"
	other.Group = "reviewers"
	further.Else = spare
	for _, c := range []struct {
		op     string
		expect *store.Route
		says   string
	}{
		{"set", &added, `route ` + added.ID + ` changed since it was read: builders else spare (note "") → spare@Weekly<80 (note "` + note + `")`},
		{"rm", &added, "changed since it was read: builders else spare"},
		{"set", &later, `(note "someone else's") → spare@Weekly<80 (note "` + note + `")`},
		{"rm", &later, "changed since it was read"},
		{"set", &other, "changed since it was read: reviewers@Weekly<80 (note"},
		{"rm", &further, "changed since it was read: spare@Weekly<80 else spare (note"},
	} {
		_, err := put(c.op, added.ID, store.Route{}, toSpare, c.expect, true)
		refused(c.op+" of a route that changed", err, c.says)
	}
	// A call that does not say the route it read is held to none and is refused.
	for _, op := range []string{"set", "rm"} {
		_, err := put(op, added.ID, store.Route{}, toSpare, nil, true)
		refused(op+" with no expect", err, "gives the route as it was read (expect)")
	}
	_, err = put("swap", added.ID, store.Route{}, toSpare, &set, true)
	refused("an op unknown", err, `op is add, set or rm, not "swap"`)
	if !reflect.DeepEqual(stands(), was) || written() != n {
		t.Errorf("a stale call wrote: the routes stand %+v", stands())
	}

	// A set that links the route to a group the yard has not is refused, and
	// so is a chain the add would refuse, with the route as it stands.
	for what, c := range map[string]struct {
		edit store.RouteEdit
		says string
	}{
		"a first group that is none":                         {store.RouteEdit{Group: &store.RouteGroup{Name: "no-group"}}, "no-group"},
		"a further group that is none":                       {store.RouteEdit{Else: &[]store.RouteGroup{{Name: "no-group"}}}, "no-group"},
		"a condition that does not run":                      {store.RouteEdit{Group: &store.RouteGroup{Name: "spare", When: "Weekly<"}}, "Weekly<"},
		"a further group after a wait":                       {store.RouteEdit{Group: &store.RouteGroup{Name: store.RouteWait}, Else: &[]store.RouteGroup{{Name: "spare"}}}, "wait"},
		"a first group that starts no agents but is quotaed": {store.RouteEdit{Group: &store.RouteGroup{Name: "people", When: "Weekly<80"}}, "people"},
	} {
		_, err := put("set", added.ID, store.Route{}, c.edit, &set, true)
		refused("a set of "+what, err, c.says)
	}
	if !reflect.DeepEqual(stands(), was) || written() != n {
		t.Errorf("a refused set wrote: the routes stand %+v", stands())
	}

	// A depot's own route is not this call's, for any op, and stands.
	own := mustRoute(t, s, ctx, store.Route{Stage: "new", Depot: routePtr("web"), Group: "builders"})
	was = stands()
	for _, op := range []string{"set", "rm"} {
		_, err := put(op, own.ID, store.Route{}, toSpare, own, true)
		refused(op+" of a depot's own route", err, "route "+own.ID+" is depot web's own: a depot's own routes are set in its Line window")
	}
	if !reflect.DeepEqual(stands(), was) {
		t.Errorf("a call on a depot's route wrote: the routes stand %+v", stands())
	}

	// The undo of a set is the set made again with the was chain and the is
	// route as expect; and after it the route is as it was first.
	ch, err = put("set", added.ID, store.Route{}, store.RouteEdit{Group: &store.RouteGroup{Name: added.Group, When: added.When}, Else: &added.Else, Note: &added.Note}, &set, true)
	must(err)
	if !reflect.DeepEqual(ch.Is, added) || !reflect.DeepEqual(routeByID(t, s, ctx, added.ID), added) {
		t.Errorf("the undo of the set left the route %+v, want %+v", routeByID(t, s, ctx, added.ID), added)
	}

	// A removal with the route as it was read: the route goes, the answer
	// is the route as it was and none as it is, and route_removed says so.
	ch, err = put("rm", added.ID, store.Route{}, store.RouteEdit{}, &added, true)
	must(err)
	if !reflect.DeepEqual(ch.Was, added) || !reflect.DeepEqual(ch.Is, store.Route{}) {
		t.Errorf("the removal answered %+v, want the route as it was and none as it is", ch)
	}
	for _, r := range stands() {
		if r.ID == added.ID {
			t.Errorf("the route %s stands after its removal", added.ID)
		}
	}
	if evs, err := s.EventsOfKind(ctx, "route_removed", 10); err != nil || len(evs) != 1 || evs[0].Data["id"] != added.ID || evs[0].Actor != "jo" {
		t.Errorf("route_removed = %+v, %v; want the route by jo", evs, err)
	}
	// The undo of a removal is the add of the route anew: it has a new id,
	// and is the route it was in all else. Made again, the tie refuses it.
	removed, n := ch.Was, written()
	ch, err = put("add", "", removed, store.RouteEdit{}, nil, true)
	must(err)
	back := ch.Is
	if back.ID == "" || back.ID == added.ID {
		t.Errorf("the route added anew has the id %q, want a new one beside %s", back.ID, added.ID)
	}
	back.ID = added.ID
	if !reflect.DeepEqual(back, added) {
		t.Errorf("the route added anew is %+v, want %+v", back, added)
	}
	_, err = put("add", "", removed, store.RouteEdit{}, nil, true)
	refused("the undo of a removal made again", err, "the same route; no add is needed")
	// The undo of an add is the removal of the id it answered, with the
	// route it answered as expect.
	_, err = put("rm", ch.Is.ID, store.Route{}, store.RouteEdit{}, &ch.Is, true)
	must(err)
	if _, err = put("rm", ch.Is.ID, store.Route{}, store.RouteEdit{}, &ch.Is, true); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a removal of a route that is gone = %v, want it not found", err)
	}
	if got := written(); got != n+2 {
		t.Errorf("an add and its removal wrote %d events, want 2", got-n)
	}

	// The store holds a removal to the operator and the yardmaster, whoever
	// calls and whatever the device read.
	again := mustRoute(t, s, ctx, store.Route{Stage: "new", Type: &typ, Group: "builders"})
	_, err = s.PutRoute(ctx, "rm", again.ID, store.Route{}, store.RouteEdit{}, again, "hal", true)
	refused("a removal by another than the operator", err, "operator")
	if _, err = s.PutRoute(ctx, "rm", again.ID, store.Route{}, store.RouteEdit{}, again, "jo", true); err != nil {
		t.Errorf("a removal by the operator: %v", err)
	}
}
