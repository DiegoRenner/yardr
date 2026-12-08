package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"yardr.dev/yardr/internal/store"
)

// MoveAction is one way the view's user may send the bead on, as `yardr
// review` offers it: an outcome the flow names (done), or a stage it
// allows next (advance).
type MoveAction = store.Move

// moveActions is what the view's user may do with b, as `yardr review`
// offers it (store.MovesFor): the outcomes its flow names for the stage, as
// they stand for the bead, else the stages it allows for this bead. A bead
// that waits for no manual group the user belongs to, or a closed one,
// offers none. next is the bead's NextStages, read by the caller; a flow
// error leaves no move, as review's queue does.
func (s *Server) moveActions(ctx context.Context, b *store.Bead, next *store.NextStages) ([]MoveAction, error) {
	if b.Status != "open" {
		return nil, nil
	}
	routes, err := s.st.Routes(ctx)
	if err != nil {
		return nil, err
	}
	store.SortRoutes(routes)
	settings, err := s.st.Settings(ctx)
	if err != nil {
		return nil, err
	}
	operator := settings[store.OperatorSetting]
	groups, err := s.st.Groups(ctx)
	if err != nil {
		return nil, err
	}
	byName := make(map[string]store.Group, len(groups))
	for _, g := range groups {
		byName[g.Name] = g
	}
	g, ok := store.ManualGroup(routes, *b, operator, byName)
	if !ok {
		return nil, nil
	}
	if len(g.Members) > 0 && !slices.Contains(g.Members, s.acting(ctx)) {
		return nil, nil
	}
	return store.MovesFor(b, next, routes, operator), nil
}

// openBeadAsks are the bead's open asks to the user the request acts as,
// oldest first, as the socket's Bead reads them.
func (s *Server) openBeadAsks(ctx context.Context, id string) ([]store.BeadAsk, error) {
	open, _, err := s.beadAsks(ctx, id)
	return open, err
}

// beadAsks are the bead's asks to the user the request acts as that a card is
// drawn for, oldest first, as the socket's Bead reads them: the open ones, and
// those the yard took by default, whose answer stands as the yard's and which
// the person may change (askdefault.go). The page shows the card's weight
// beside the question, so the yard's mark goes from the question where it
// carries it, as on the card: a line starting with the mark is the yard's.
func (s *Server) beadAsks(ctx context.Context, id string) (open, taken []store.BeadAsk, err error) {
	v, err := s.st.Bead(ctx, id, s.acting(ctx))
	if err != nil {
		return nil, nil, err
	}
	for _, a := range v.Asks {
		if a.To != s.acting(ctx) {
			continue
		}
		a.Question = store.WithoutWeightMark(a.Question)
		switch {
		case a.State == "open":
			open = append(open, a)
		case a.State == store.AskAnswered.String() && a.ByDefault:
			taken = append(taken, a)
		}
	}
	return open, taken, nil
}

// handleBeadPost takes the bead page's forms, and the overview's card's own:
// an ask's answer, or a move to the next stage. It is registered only on a
// view that acts (ActAs, or UseJWT for JWT mode): without either the mux
// answers 405 itself, as on every other route. A write answered, the page
// lands on the bead; a write refused re-reads the bead with the reason, as
// 200 so a form puts it in place.
func (s *Server) handleBeadPost(w http.ResponseWriter, r *http.Request) {
	if origin := r.Header.Get("Origin"); !ownOrigin(origin, r.Host) {
		http.Error(w, "yardr web takes answers and moves only from its own pages: the request's origin is "+quoted(origin)+", not this view's. A page on another site cannot answer or move as this view's user",
			http.StatusForbidden)
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	b, err := s.st.GetBead(ctx, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// The revision the page was drawn from: a bead that changed since
	// (another tab answered, a note came in) is read again instead of
	// written to.
	rev := r.PostFormValue("rev")
	if rev == "" || rev != b.Revision {
		s.beadAgain(w, r, b.ID, fmt.Sprintf("bead %s is at revision %s, not %s; read it again", b.ID, b.Revision, revOrNone(rev)))
		return
	}
	if outcome, to := r.PostFormValue("outcome"), r.PostFormValue("to"); outcome != "" || to != "" {
		s.beadMove(w, r, b, outcome, to, r.PostFormValue("note"), rev)
		return
	}
	s.beadAnswer(w, r, b, rev)
}

// beadMove reports the outcome, or advances to the stage, as `yardr review`
// does: with the note, from the bead's stage and revision, as the request's
// user. The move must be one the page offers: a bead that waits for
// another group, or an outcome its flow does not name, is refused.
func (s *Server) beadMove(w http.ResponseWriter, r *http.Request, b *store.Bead, outcome, to, note, rev string) {
	ctx := r.Context()
	next, err := s.st.NextStages(ctx, b.ID)
	if err != nil {
		s.beadAgain(w, r, b.ID, "no move is allowed until the flow is fixed: "+err.Error())
		return
	}
	moves, err := s.moveActions(ctx, b, next)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var want *MoveAction
	for i := range moves {
		m := &moves[i]
		if outcome != "" && m.Kind == "done" && m.Outcome == outcome {
			want = m
		}
		if outcome == "" && m.Kind == "advance" && m.To == to {
			want = m
		}
	}
	if want == nil {
		s.beadAgain(w, r, b.ID, "bead "+b.ID+" does not wait for "+s.acting(ctx)+" with that move; read it again")
		return
	}
	if want.NoteRequired && strings.TrimSpace(note) == "" {
		s.beadAgain(w, r, b.ID, "sending back to "+want.To+" needs a note saying what should change")
		return
	}
	exp := store.Expect{Stage: b.Stage, Revision: rev}
	var moved *store.Bead
	if want.Kind == "done" {
		moved, err = s.st.Done(ctx, b.ID, want.Outcome, note, exp, s.acting(ctx))
	} else {
		moved, err = s.st.AdvanceNote(ctx, b.ID, want.To, note, exp, s.acting(ctx))
	}
	if err != nil {
		s.beadAgain(w, r, b.ID, err.Error())
		return
	}
	redirect(w, r, "/beads/"+url.PathEscape(moved.ID))
}

// beadAnswer answers the form's ask through AnswerAsk, DeferAsk,
// DeclineAsk or GiveSecret, approves its run card, or picks
// its mapping card under a fresh sign-in (beadAnswerMapping), as the
// request's user. The ask must be open to them: one answered already, or
// asked of another, is refused.
func (s *Server) beadAnswer(w http.ResponseWriter, r *http.Request, b *store.Bead, rev string) {
	ctx := r.Context()
	seq, err := strconv.ParseUint(r.PostFormValue("ask"), 10, 64)
	if err != nil || seq == 0 {
		s.beadAgain(w, r, b.ID, "an answer needs the ask")
		return
	}
	// An ask the yard took by default takes a newer pick, which is Change: the
	// store refuses any other answer to it, as it does to an answered ask.
	open, taken, err := s.beadAsks(ctx, b.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	asks := append(open, taken...)
	i := slices.IndexFunc(asks, func(a store.BeadAsk) bool { return a.Ask == seq })
	if i < 0 {
		s.beadAgain(w, r, b.ID, fmt.Sprintf("ask %d on bead %s is answered already, or asked of another; read it again", seq, b.ID))
		return
	}
	if r.PostFormValue("action") == "approve" {
		s.beadApprove(w, r, b, asks[i])
		return
	}
	if r.PostFormValue("action") == "send" {
		ask := asks[i]
		if len(ask.Options) == 0 || ask.Secret != nil || ask.Run != nil {
			s.beadAgain(w, r, b.ID, fmt.Sprintf("ask %d does not take words as a note", seq))
			return
		}
		words := r.PostFormValue("words")
		if strings.TrimSpace(words) == "" {
			s.beadAgain(w, r, b.ID, "a note needs words")
			return
		}
		// A choice ask can take words as a note without closing: the
		// answer is still the person's pick, so a note leaves it open.
		if err := s.st.AddNote(ctx, b.ID, words, s.acting(ctx)); err != nil {
			s.beadAgain(w, r, b.ID, err.Error())
			return
		}
		redirect(w, r, "/beads/"+url.PathEscape(b.ID))
		return
	}
	// The options are radios of the answer form, or boxes where the ask takes
	// several, so the chosen ones ride along with every button of it. The
	// buttons that put the ask aside, decline it or give a secret say what
	// they do by their action, which therefore wins over the options: else
	// Put aside would answer the chosen option, and on a weighty mapping card
	// start its fresh sign-in.
	answer := store.Answer{Ask: seq, Words: r.PostFormValue("words")}
	opts := r.PostForm["option"]
	switch action := r.PostFormValue("action"); {
	case action == "later":
		answer.Later = true
	case action == "decline":
		answer.Decline = true
	case action == "give":
		s.beadGiveSecret(w, r, b, asks[i])
		return
	case len(opts) > 0:
		picks := make([]int, len(opts))
		for i, opt := range opts {
			if picks[i], err = strconv.Atoi(opt); err != nil {
				s.beadAgain(w, r, b.ID, "an option is a number, not "+opt)
				return
			}
		}
		// A list is for an ask that takes several. The yard refuses one on an
		// ask that takes one as well, but the gate below reads Option, which a
		// list leaves at 0, so a weighty mapping card's list would go past its
		// fresh sign-in and the yard alone would say no. The page says it first,
		// before any write or sign-in.
		if len(picks) > 1 && !asks[i].Several {
			s.beadAgain(w, r, b.ID, fmt.Sprintf("ask %d takes one pick, and %d options were chosen: only an ask asked with --several takes more", seq, len(picks)))
			return
		}
		// One pick is an Option, as the store keeps it; the store sorts and
		// checks the list of an ask that takes several.
		if len(picks) == 1 {
			answer.Option = picks[0]
		} else {
			answer.Picks = picks
		}
	case action == "answer":
		// Words alone answer an ask that offers none.
	default:
		s.beadAgain(w, r, b.ID, "pick an option, answer with words, put it aside, or decline it")
		return
	}
	// A list that got here is for an ask that takes several, which a mapping
	// ask never does, so on a mapping card Option alone says there is a pick.
	if answer.Option != 0 && asks[i].Identity != nil && store.Weighty(asks[i].Weight) && s.holdsGate(ctx) {
		s.beadAnswerMapping(w, r, b, asks[i], answer, rev)
		return
	}
	if err := s.st.AddAnswerExpected(ctx, b.ID, answer, s.acting(ctx), rev); err != nil {
		s.beadAgain(w, r, b.ID, err.Error())
		return
	}
	redirect(w, r, "/beads/"+url.PathEscape(b.ID))
}

// beadAnswerMapping picks the mapping ask ask's option answer names, as
// the request's user, under a fresh sign-in: every numbered pick on a
// weighty mapping card takes it, whether or not the option writes an
// identity, so the page has one rule; Put aside and Decline take none. Where
// the session's last authentication is already a fresh one by this
// operator inside the window the pick lands at once, with the weighed
// word and the fresh witness; else the pick waits in a fresh challenge
// (freshPendingTTL, holding no typed secret value) and lands on the
// return (pickFreshMapping), never echoed. A non-operator's click is
// refused here, before any sign-in round trip, in the words a weighty
// card that is not the clicker's own is refused in. Where the window
// holds no gate the caller keeps the plain path, whose yard refuses a
// writing pick without its word as it always has.
func (s *Server) beadAnswerMapping(w http.ResponseWriter, r *http.Request, b *store.Bead, ask store.BeadAsk, answer store.Answer, rev string) {
	ctx := r.Context()
	user := s.acting(ctx)
	if !s.isOperator(ctx) {
		s.beadAgain(w, r, b.ID, fmt.Sprintf("ask %d is %s: an operator's sign-in is what this page takes for a weighty card that is not your own. Approve it in footplate, or at a terminal on the yard's machine: yardr bead answer %s %d <n>",
			ask.Ask, store.WeightyWords(ask.Weight), b.ID, ask.Ask))
		return
	}
	held := 0
	if ask.Identity != nil {
		held = ask.Identity.Held
	}
	if auth, since, ok := s.strongAuth(ctx, user); ok && s.freshFor(ctx, ask, user, since) {
		if err := s.st.AnswerAskExpected(store.WithFreshWitness(ctx, user, auth), b.ID, ask.Ask, ask.Turn, answer.Option, answer.Words, user, true, held, nil); err != nil {
			s.beadAgain(w, r, b.ID, err.Error())
			return
		}
		redirect(w, r, "/beads/"+url.PathEscape(b.ID))
		return
	}
	state := freshState()
	s.putFresh(state, freshChallenge{bead: b.ID, ask: ask.Ask, user: user, at: time.Now(),
		option: answer.Option, mapping: true, words: answer.Words, rev: rev, turn: ask.Turn, held: held})
	to := "/beads/" + url.PathEscape(b.ID) + "/fresh/" + strconv.FormatUint(ask.Ask, 10) + "/" + state
	freshRedirect(w, r, to)
}

// beadGiveSecret gives the secret ask asks for through GiveSecret, as the
// request's user: each name the ask asks for is read from its own field,
// which does not echo. The values land in the file the source's credential
// is read from, and the answer on the bead holds the names that were given
// and never a value, as a terminal giving does. An ask that asks for no
// secret, and a name with no value, are refused with the page redrawn, and
// neither refusal repeats a value that was sent.
//
// Where the window holds no gate (everywhere but the hosted web), the
// page has no gate to put in front of a weighty card (every secret ask
// is one), so it says nothing of its person's having weighed it: the yard
// refuses the giving in its own words, which the page shows, and the card
// is given where its line names. Where the window holds the gate, the
// giving rides the fresh sign-in a strong card takes: at once where the
// session's last authentication is already a fresh one by this operator
// inside the window, else after the gateway authenticates now, the typed
// values held in a secret challenge (secretPendingTTL) and given on the
// return (handleFresh), never echoed on any error.
func (s *Server) beadGiveSecret(w http.ResponseWriter, r *http.Request, b *store.Bead, ask store.BeadAsk) {
	ctx := r.Context()
	if ask.Secret == nil {
		s.beadAgain(w, r, b.ID, fmt.Sprintf("ask %d asks for no secret: pick an option, answer with words, put it aside, or decline it", ask.Ask))
		return
	}
	gate := s.holdsGate(ctx)
	if gate && !s.isOperator(ctx) {
		s.beadAgain(w, r, b.ID, "only the operator can give a secret in the hosted web")
		return
	}
	values := make(map[string]string, len(ask.Secret.Env))
	for _, name := range ask.Secret.Env {
		values[name] = r.PostFormValue("secret-" + name)
		if values[name] == "" {
			s.beadAgain(w, r, b.ID, fmt.Sprintf("ask %d asks for %s: %s was not given", ask.Ask, strings.Join(ask.Secret.Env, " and "), name))
			return
		}
	}
	if !gate {
		if _, err := s.st.GiveSecret(ctx, b.ID, ask.Ask, values, s.acting(ctx), false); err != nil {
			s.beadAgain(w, r, b.ID, err.Error())
			return
		}
		redirect(w, r, "/beads/"+url.PathEscape(b.ID))
		return
	}
	user := s.acting(ctx)
	if auth, since, ok := s.strongAuth(ctx, user); ok && s.freshSession(ctx, since) {
		_, err := s.st.GiveSecret(store.WithFreshWitness(ctx, user, auth), b.ID, ask.Ask, values, user, true)
		for name := range values {
			delete(values, name)
		}
		if err != nil {
			s.beadAgain(w, r, b.ID, err.Error())
			return
		}
		redirect(w, r, "/beads/"+url.PathEscape(b.ID))
		return
	}
	state := freshState()
	s.putFresh(state, freshChallenge{bead: b.ID, ask: ask.Ask, user: user, at: time.Now(), secret: true, values: values})
	to := "/beads/" + url.PathEscape(b.ID) + "/fresh/" + strconv.FormatUint(ask.Ask, 10) + "/" + state
	freshRedirect(w, r, to)
}

// beadAgain re-reads the bead page after a POST that wrote nothing, with
// the reason on the redrawn page.
func (s *Server) beadAgain(w http.ResponseWriter, r *http.Request, id, why string) {
	d, err := s.beadPage(r.Context(), id, r.Host)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d.Error = why
	s.respondBead(w, r, d)
}

// revOrNone is the revision a form carried as the refusal names it: what
// a request without one sent.
func revOrNone(rev string) string {
	if rev == "" {
		return "none"
	}
	return rev
}
