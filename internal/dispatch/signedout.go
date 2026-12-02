package dispatch

import (
	"context"
	"sync"
)

// A harness whose login is lost stops on it (session_harness_error with the
// reason not_logged_in), and ProviderStatus lists its kind as signed out
// until a login_led says the kind is logged in again. A login the yard leads
// logs the step logged_in when it is made (harnesslogin.go). One made by
// hand, in another terminal, followed by `yardr bead release` or `yardr crew
// restart` (the way the error's hint names first) leaves nothing of its own
// behind but a session of the kind that works again. So the dispatcher keeps
// the kinds whose harness stopped on its login since they were last logged
// in, and the first session of such a kind it sees working logs the step
// logged_in_elsewhere, which ProviderStatus counts as it counts logged_in.

// signedOutKinds are those kinds, in memory. A daemon that starts again takes
// up the kinds the events still list, so the first session of a kind seen
// working ends its listing after a restart just as it does within a running
// daemon.
//
// Crew sessions are kept side by side, each on a clone of the dispatcher
// (crewClone), so the set has a lock of its own, and a clone reaches the
// pass's set through host (signedOutSet).
type signedOutKinds struct {
	mu    sync.Mutex
	kinds map[string]bool
}

// seedSignedOut restores the set from the event log once when a dispatcher
// starts. An error leaves the set empty, as it starts today.
func (d *Dispatcher) seedSignedOut(ctx context.Context) {
	d.defaults()
	rows, err := d.Store.SignedOutKinds(ctx, 500)
	if err != nil {
		d.Log.Warn("signed-out kinds", "err", err)
		return
	}
	for _, row := range rows {
		d.signedOutSet().add(row.Kind)
	}
}

// add notes that the harness of kind stopped on its login.
func (s *signedOutKinds) add(kind string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.kinds == nil {
		s.kinds = map[string]bool{}
	}
	s.kinds[kind] = true
}

// take takes kind off the set and reports whether it was on it, so that of
// any number of sessions seen working together one is told so.
func (s *signedOutKinds) take(kind string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	was := s.kinds[kind]
	delete(s.kinds, kind)
	return was
}

// signedOutSet is the pass's set of signed-out kinds, where a crew worker's
// clone reaches it through host, as it reaches the limits cache.
func (d *Dispatcher) signedOutSet() *signedOutKinds {
	if d.host != nil {
		return &d.host.signedOut
	}
	return &d.signedOut
}

// noteSignedOut notes kind as signed out where a session_harness_error of
// reason was just logged for it, when the reason is its login.
func (d *Dispatcher) noteSignedOut(kind, reason string) {
	if reason == ReasonNotLoggedIn {
		d.signedOutSet().add(kind)
	}
}

// kindLoggedIn is what the yard does of its own where a login it led is
// made: the harness's onboarding is marked done, and its kind is signed out
// no more, as the step logged_in of the login_led that follows says.
func (d *Dispatcher) kindLoggedIn(ctx context.Context, kind string) {
	d.markOnboarded(ctx, kind)
	d.signedOutSet().take(kind)
}

// loggedInElsewhere logs, on journal, the first time a session of kind is
// seen working after its harness stopped on its login and no login the yard
// led has been made since: the kind was logged in outside the yard. data
// names the session. A kind is told once, however many sessions are seen
// working, and again only after its harness stops on its login again.
func (d *Dispatcher) loggedInElsewhere(ctx context.Context, journal, kind string, data map[string]any) {
	if !d.signedOutSet().take(kind) {
		return
	}
	data["kind"], data["step"] = kind, "logged_in_elsewhere"
	data["reason"] = kind + " works again: it was logged in outside the yard"
	if err := d.Store.LogDispatch(ctx, journal, "login_led", actor, data); err != nil {
		// Kept, so that a session seen working on a later pass says it.
		d.signedOutSet().add(kind)
		d.Log.Warn("login_led event", "kind", kind, "err", err)
		return
	}
	d.Log.Info("a harness works again after a login made outside the yard", "kind", kind)
}

// crewLoggedInElsewhere is loggedInElsewhere for the crew member's session s.
func (d *Dispatcher) crewLoggedInElsewhere(ctx context.Context, s *memberSession) {
	d.loggedInElsewhere(ctx, s.member.Journal, harnessKind(s.member.Config), s.who(map[string]any{}))
}
