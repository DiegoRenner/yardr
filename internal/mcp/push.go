package mcp

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"yardr.dev/yardr/internal/store"
)

// The kinds of push, as the kind attribute of an event says them: mail, a
// question, and work that ended, which the tools tell as finished or, where it
// was closed before its flow's end, as closed early (closedEarly).
const (
	PushMail        = "mail"
	PushQuestion    = "question"
	PushFinished    = "finished"
	PushClosedEarly = "closed_early"
)

// Push is one thing the channel tells the person's client, between turns:
// its words, written as the tools write theirs, and the attributes that name
// what it is about. A channel carries nothing else, and its attributes are
// strings under keys of letters, digits and underscores, so these are: kind
// (one of the Push kinds), and the names and numbers the tools take, which
// the client then calls them with: mail, work, question.
type Push struct {
	Content string
	Meta    map[string]string
}

// PushFor is what the person is to hear of event e, nil for the great
// majority of events, which are not their news. It reads as the tools do, as
// the connection's user, and says in the tools' own words:
//
//   - new mail to them: a mail event for the user, written by someone else;
//   - a new question for them: a noted event on a bead (or on a bead of a
//     linked yard) whose note is an open ask to them, which the event does
//     not say, so the one bead is read; an ask with a default, which the yard
//     answers itself if they do not, is told to nobody, so it is no news here;
//   - finished work: a closed event that the person's own subscriptions
//     matched (data.notified names them), so what they have not subscribed to
//     is not told.
//
// A push is not a read: mail stays unread and a question open, as they are
// for any client that has not shown them.
func (s *Service) PushFor(ctx context.Context, e store.Event) (*Push, error) {
	if err := s.requireUser(); err != nil {
		return nil, err
	}
	ctx = s.ctx(ctx)
	switch e.Kind {
	case "mail":
		return s.pushMail(ctx, e), nil
	case "noted":
		return s.pushQuestion(ctx, e)
	case "closed":
		return s.pushEnded(ctx, e)
	}
	return nil, nil
}

// pushMail is mail event e told, nil where it is not new mail to this person
// from someone else. The news is the event's, so a letter that cannot be read
// just now is still told, without its words.
func (s *Service) pushMail(ctx context.Context, e store.Event) *Push {
	if toUser, _ := e.Data["to_user"].(bool); !toUser || store.MailReceiver(e) != s.User || e.Actor == s.User {
		return nil
	}
	meta := map[string]string{"kind": PushMail, "mail": strconv.FormatUint(e.Seq, 10)}
	var letter *store.Letter
	if ex, err := s.Yard.MailExchange(ctx, s.User, e.Seq, s.User); err == nil {
		for i := range ex.Letters {
			if ex.Letters[i].Seq == e.Seq {
				letter = &ex.Letters[i]
			}
		}
	}
	if letter == nil {
		from, _ := authorMark(e.Actor)
		return &Push{
			Content: fmt.Sprintf("You have new mail, number %d, from %s. Call read_my_mail to read it and tell them what it says.", e.Seq, from),
			Meta:    meta,
		}
	}
	var b strings.Builder
	renderLetter(&b, *letter, s.now(), false)
	return &Push{Content: "You have new mail:\n\n" + strings.TrimLeft(b.String(), "\n"), Meta: meta}
}

// pushQuestion is noted event e told, nil where the note is not a question
// that waits for this person. The number of the note is in the event: data.note
// for a bead of this yard, data.ask for a question a linked yard asked, which
// is noted on bead@peer. One's own note is no news to them.
func (s *Service) pushQuestion(ctx context.Context, e store.Event) (*Push, error) {
	if e.Bead == nil || e.Actor == s.User {
		return nil, nil
	}
	key := "note"
	if strings.Contains(*e.Bead, "@") {
		key = "ask"
	}
	number, ok := eventNumber(e.Data[key])
	if !ok {
		return nil, nil
	}
	view, err := s.Yard.Bead(ctx, *e.Bead, s.User)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var card *store.BeadAsk
	for i := range view.Asks {
		if a := &view.Asks[i]; a.Ask == number && a.To == s.User && a.State == "open" && len(a.Default) == 0 {
			card = a
		}
	}
	if card == nil {
		return nil, nil
	}
	meta := map[string]string{"kind": PushQuestion, "work": view.ID, "question": strconv.FormatUint(card.Ask, 10)}
	now := s.now()
	// A question that asks for a secret is told as waiting and no more: its
	// number, and where it is given, in the answer tool's words (Answer). None
	// of what it says is told, since that is its asker's and may name what is
	// wanted, and no value is in a push, since none is ever given through MCP.
	if card.Secret != nil {
		asker, _ := authorMark(card.Asker)
		return &Push{
			Content: fmt.Sprintf("A question is waiting for you: question %d on %q, asked by %s, %s.\n"+
				"It asks for a secret, and secrets are never given here. %s",
				card.Ask, view.Title, asker, when(card.Since, now), secretGivenAt(view.ID, card.Ask)),
			Meta: meta,
		}, nil
	}
	return &Push{
		Content: "A question is waiting for you:\n\n" + questionText(*card, view.Title, now) + "\n\nNote for the assistant: " + questionRule,
		Meta:    meta,
	}, nil
}

// pushEnded is closed event e told, nil where the person's subscriptions did
// not match it (the store records that on the event, as the notification it
// makes), or where the piece is not one they may see. It says what the
// account says of a piece that closed, finished or closed early.
func (s *Service) pushEnded(ctx context.Context, e store.Event) (*Push, error) {
	if e.Bead == nil || store.Notified(e, s.User) == "" {
		return nil, nil
	}
	view, err := s.Yard.Bead(ctx, *e.Bead, s.User)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	b, err := s.Yard.GetBead(ctx, view.ID)
	if err != nil {
		return nil, err
	}
	// Reopened since, the piece has no closing time of its own: the event's
	// is when it closed.
	if b.ClosedAt == nil {
		at := e.At
		b.ClosedAt = &at
	}
	state, detail := s.closedState(ctx, *b, s.now())
	kind := PushFinished
	if state != "finished" {
		kind = PushClosedEarly
	}
	where := ""
	if b.Depot != nil {
		where = " in " + *b.Depot
	}
	return &Push{
		Content: fmt.Sprintf("%s%s is %s (%s).", view.Title, where, state, detail),
		Meta:    map[string]string{"kind": kind, "work": view.ID},
	}, nil
}

// eventNumber reads a whole number out of an event's data as the log has it:
// as the store that wrote the event holds it (uint64), and as JSON gives it
// back, from the log's pages and over the socket (float64).
func eventNumber(v any) (uint64, bool) {
	switch n := v.(type) {
	case uint64:
		return n, n > 0
	case float64:
		if n >= 1 && n <= 1<<53 && n == math.Trunc(n) {
			return uint64(n), true
		}
	}
	return 0, false
}
