package store

import (
	"context"
	"slices"
	"time"
)

// SignedOut is a harness kind whose latest sign-in error is still open.
type SignedOut struct {
	Kind  string
	At    time.Time
	Crew  string
	Group string
}

// SignedOutKinds reads the latest limit events of each kind and applies the
// one rule for a kind to be signed out: its latest not_logged_in error is
// later than its latest logged-in-led or logged-in-elsewhere event. Both
// event kinds keep 500 newest events; login_led is rare by itself, while
// session_harness_error can repeat, so an older sign-in error cannot leave
// 500 newer login_led events ahead of fewer than 500 errors in practice.
func (s *Store) SignedOutKinds(ctx context.Context, limit int) ([]SignedOut, error) {
	errs, err := s.EventsOfKind(ctx, "session_harness_error", limit)
	if err != nil {
		return nil, err
	}
	leds, err := s.EventsOfKind(ctx, "login_led", limit)
	if err != nil {
		return nil, err
	}
	loggedIn := map[string]uint64{}
	for _, e := range leds {
		step, _ := e.Data["step"].(string)
		kind, _ := e.Data["kind"].(string)
		if kind != "" && (step == "logged_in" || step == "logged_in_elsewhere") {
			loggedIn[kind] = e.Seq
		}
	}
	lost := map[string]Event{}
	for _, e := range errs {
		kind, _ := e.Data["kind"].(string)
		reason, _ := e.Data["reason"].(string)
		if kind != "" && reason == ReasonNotLoggedIn {
			lost[kind] = e
		}
	}
	out := []SignedOut{}
	for kind, e := range lost {
		if e.Seq > loggedIn[kind] {
			crew, _ := e.Data["crew"].(string)
			group, _ := e.Data["group"].(string)
			out = append(out, SignedOut{Kind: kind, At: e.At, Crew: crew, Group: group})
		}
	}
	slices.SortFunc(out, func(a, b SignedOut) int {
		if a.Kind < b.Kind {
			return -1
		}
		if a.Kind > b.Kind {
			return 1
		}
		return 0
	})
	return out, nil
}
