package store

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
)

// SetRoute changes what e names of the route id and keeps the rest, in one
// transaction, and keeps its id: a retune of where the route's beads go,
// not of which beads they are. The groups are held to what AddRoute holds
// them to. No set ties a route of the same scope: which beads a route
// takes is its key, which a set never changes, and the add refuses a
// second route of one scope and key (checkRouteTie). A route that is so
// already is not written and logs nothing; one that changes logs route_set
// with the route as it was and as it is. A bead claimed through the route
// keeps its group until its session ends; the new chain serves the next
// claim. Adding a route's rule is the set's: from a session's or a crew
// member's pane the write is recorded as that session's actor or that crew
// member, whatever actor says; from anywhere else, as given (paneAuthor).
func (s *Store) SetRoute(ctx context.Context, id string, e RouteEdit, actor string) (*RouteChange, error) {
	var ch *RouteChange
	err := s.write(func(w *wtx) error {
		resolved, err := paneAuthor(w.Tx, callerOf(ctx), actor)
		if err != nil {
			return err
		}
		ch, err = w.setRoute(id, e, resolved)
		return err
	})
	if err != nil {
		return nil, err
	}
	return ch, nil
}

// setRoute is SetRoute inside the write, for an actor already resolved.
func (w *wtx) setRoute(id string, e RouteEdit, actor string) (*RouteChange, error) {
	ch := new(RouteChange)
	if ok, err := get(w.Tx, bRoutes, id, &ch.Was); err != nil {
		return nil, err
	} else if !ok {
		return nil, fmt.Errorf("route %s: %w", id, ErrNotFound)
	}
	// Read again, not copied: the two share no slice.
	if _, err := get(w.Tx, bRoutes, id, &ch.Is); err != nil {
		return nil, err
	}
	r := &ch.Is
	if e.Group != nil {
		r.Group, r.When = e.Group.Name, e.Group.When
	}
	if e.Else != nil {
		r.Else = slices.Clone(*e.Else)
		if len(r.Else) == 0 {
			r.Else = nil
		}
	}
	if e.Note != nil {
		r.Note = *e.Note
	}
	// Compared as stored, as SetGroup compares.
	was, err := json.Marshal(ch.Was)
	if err != nil {
		return nil, err
	}
	if is, err := json.Marshal(r); err != nil {
		return nil, err
	} else if bytes.Equal(was, is) {
		ch.Is = ch.Was
		return ch, nil
	}
	if _, err := checkRouteGroups(w.Tx, *r); err != nil {
		return nil, err
	}
	if err := put(w.Tx, bRoutes, id, *r); err != nil {
		return nil, err
	}
	return ch, w.event("", "route_set", actor, map[string]any{"was": routeEvent(ch.Was), "is": routeEvent(*r)})
}

// DeleteRoute removes a route and logs route_removed with what it matched.
// A route that was not there logs nothing. Removing a route is the
// operator's or the yardmaster's to do (operatorOrYardmaster).
func (s *Store) DeleteRoute(ctx context.Context, id, actor string) error {
	return s.write(func(w *wtx) error {
		resolved, err := paneAuthor(w.Tx, callerOf(ctx), actor)
		if err != nil {
			return err
		}
		return w.deleteRoute(ctx, id, resolved)
	})
}

// deleteRoute is DeleteRoute inside the write, for an actor already resolved.
func (w *wtx) deleteRoute(ctx context.Context, id, actor string) error {
	if err := w.packRemoveRoute(ctx, id, actor); err != nil {
		return err
	}
	var r Route
	if ok, err := get(w.Tx, bRoutes, id, &r); err != nil || !ok {
		return err
	}
	if err := w.Bucket(bRoutes).Delete([]byte(id)); err != nil {
		return err
	}
	return w.event("", "route_removed", actor, routeEvent(r))
}

// PutRoute changes a yard-default route as the operator's paired device does,
// at once and with no card: set changes the chain and note of the route id as
// SetRoute does, add makes the route add as AddRoute does, rm removes the route
// id. Each moves where work goes and what it costs, so a call without weighed
// is refused before anything is read. A depot's own routes are set in its Line
// window, so no op changes one.
//
// set and rm are held to the route as the device read it (expect, which they
// must give): a route whose group chain or note moved since is refused, naming
// both. An add needs none, since the tie of AddRoute refuses a second route of
// one key. The answer holds the route as it was and as it is, an empty one
// where an add or an rm has none, so one more call undoes it: the Was chain and
// note set back, the added id removed, a removed route added anew (a new id).
func (s *Store) PutRoute(ctx context.Context, op, id string, add Route, e RouteEdit, expect *Route, actor string, weighed bool) (*RouteChange, error) {
	if err := weighedWriteRefusal("changing a route", weighed); err != nil {
		return nil, err
	}
	switch {
	case op == "add" && add.Depot != nil:
		return nil, fmt.Errorf("changing a route: it names depot %s, and a depot's own routes are set in its Line window", *add.Depot)
	case op == "add":
		r, err := s.AddRoute(ctx, add, actor)
		if err != nil {
			return nil, err
		}
		return &RouteChange{Is: *r}, nil
	case op != "set" && op != "rm":
		return nil, fmt.Errorf("changing a route: op is add, set or rm, not %q", op)
	case expect == nil:
		return nil, fmt.Errorf("changing route %s: a set or an rm gives the route as it was read (expect), so that a route that moved since is refused", id)
	}
	var ch *RouteChange
	err := s.writeVia(ctx, func(w *wtx) error {
		actor, err := paneAuthor(w.Tx, callerOf(ctx), actor)
		if err != nil {
			return err
		}
		var cur Route
		if ok, err := get(w.Tx, bRoutes, id, &cur); err != nil {
			return err
		} else if !ok {
			return fmt.Errorf("route %s: %w", id, ErrNotFound)
		}
		if cur.Depot != nil {
			return fmt.Errorf("route %s is depot %s's own: a depot's own routes are set in its Line window", id, *cur.Depot)
		}
		if !sameChain(cur, *expect) || cur.Note != expect.Note {
			return fmt.Errorf("route %s changed since it was read: %s (note %q) → %s (note %q)", id, expect.GroupList(), expect.Note, cur.GroupList(), cur.Note)
		}
		if op == "rm" {
			ch = &RouteChange{Was: cur}
			return w.deleteRoute(ctx, id, actor)
		}
		ch, err = w.setRoute(id, e, actor)
		return err
	})
	if err != nil {
		return nil, err
	}
	return ch, nil
}
