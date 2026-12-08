package dispatch_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"yardr.dev/yardr/internal/dispatch"
	"yardr.dev/yardr/internal/store"
)

// lockedLog is a daemon's log a test reads while the daemon's goroutines
// still write to it.
type lockedLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (w *lockedLog) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

func (w *lockedLog) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

// codeShown waits until the server holds a code for the code card seq and
// answers it to op.
func codeShown(t *testing.T, s store.API, journal string, seq uint64) string {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		shown, err := s.LoginCode(context.Background(), journal, seq, "op")
		if err == nil {
			return shown.Code
		}
		if time.Now().After(deadline) {
			t.Fatalf("the code of card %d was never held: %v", seq, err)
		}
	}
}

// codeGone reports whether err is LoginCode's refusal, in its words: over
// the socket the refusal arrives as its message.
func codeGone(err error) bool {
	return err != nil && err.Error() == store.ErrLoginCodeGone.Error()
}

// A device-code sign-in, as Codex's ChatGPT one is: the leader prints the
// page and a code, and the yard shows the code on a card of its own, from the
// server's memory, to the operator alone. Once the leader goes on (the person
// typed it), the card is taken back and the code is gone at once, and the
// check follows. The code is in no note, event, mail or line of the daemon's
// log.
func TestYardShowsADeviceCodeOnItsCard(t *testing.T) {
	t.Parallel()
	const code = "ABCD-1234"
	s, _, d, l := loginSetup(t)
	ctx := context.Background()
	var logged lockedLog
	d.Log = slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug}))
	l.code, l.typed = code, make(chan struct{})
	r, err := s.GetCrew(ctx, "yardmaster")
	must(t, err)

	passUntil(t, d, "an ask how to log in", func() bool { return len(openAsks(t, s)) == 1 })
	must(t, s.AnswerAsk(ctx, r.Journal, openAsks(t, s)[0].Note.Seq, 1, "", "op", false, nil))
	passUntil(t, d, "the code card", func() bool {
		a := openAsks(t, s)
		return len(a) == 1 && a[0].Ask.ShowsCode
	})
	card := openAsks(t, s)[0]
	if card.Ask.To != "op" || card.Note.Author != "yard" || card.Ask.Question != "Sign in to Claude Code and type the code this card shows" ||
		!strings.Contains(strings.Join(card.Ask.Context, "\n"), "https://auth.openai.com/codex/device") {
		t.Errorf("the code card is %+v by %s", card.Ask, card.Note.Author)
	}
	if got := codeShown(t, s, r.Journal, card.Note.Seq); got != code {
		t.Errorf("LoginCode = %q, want %q", got, code)
	}
	if got, err := s.LoginCode(ctx, r.Journal, card.Note.Seq, "ada"); !codeGone(err) {
		t.Errorf("LoginCode for another user = %+v, %v, want the code gone", got, err)
	}
	// The card waits for the leader, not for its answer: passes leave it.
	for range 3 {
		must(t, d.Reconcile(ctx))
	}
	if a := openAsks(t, s); len(a) != 1 || a[0].Note.Seq != card.Note.Seq {
		t.Fatalf("open asks while the code waits: %d", len(a))
	}

	close(l.typed)
	passUntil(t, d, "the check after the code", func() bool {
		a := openAsks(t, s)
		return len(a) == 1 && a[0].Note.Seq != card.Note.Seq
	})
	if got, err := s.LoginCode(ctx, r.Journal, card.Note.Seq, "op"); !codeGone(err) {
		t.Errorf("LoginCode once the login went on = %+v, %v, want the code gone", got, err)
	}
	notes, err := s.Notes(ctx, r.Journal)
	must(t, err)
	for _, a := range store.ResolveAsks(notes, time.Now()) {
		if a.Note.Seq == card.Note.Seq && (a.State != store.AskTakenBack || a.Current == nil || a.Current.Answer.Words != "the login went on") {
			t.Errorf("the code card is %v with %+v, want it taken back as the login went on", a.State, a.Current)
		}
	}
	must(t, s.AnswerAsk(ctx, r.Journal, openAsks(t, s)[0].Note.Seq, 2, "", "op", false, nil))
	passUntil(t, d, "the login told as made", func() bool {
		_, ev := kindCount(t, s, r.Journal, "login_led")
		return ev.Data["step"] == "logged_in"
	})

	notes, err = s.Notes(ctx, r.Journal)
	must(t, err)
	for _, n := range notes {
		if strings.Contains(n.Text, code) {
			t.Errorf("note %d holds the code: %q", n.Seq, n.Text)
		}
	}
	evs, err := s.EventsSince(ctx, 0, 10000)
	must(t, err)
	for _, e := range evs {
		if b, _ := json.Marshal(e); strings.Contains(string(b), code) {
			t.Errorf("event %s holds the code: %s", e.Kind, b)
		}
	}
	inbox, err := s.InboxFor(ctx, "yardmaster", "", 100)
	must(t, err)
	if b, _ := json.Marshal(inbox); strings.Contains(string(b), code) {
		t.Errorf("mail holds the code: %s", b)
	}
	if strings.Contains(logged.String(), code) {
		t.Errorf("the daemon's log holds the code: %s", logged.String())
	}
}

// forgetful is a store whose server forgets every code it is given, as one
// that restarted does.
type forgetful struct{ store.API }

func (forgetful) ShowLoginCode(context.Context, string, uint64, string) error {
	return errors.New("the yard's server stopped")
}

// A code the server forgot leaves a card with nothing to type: the lead ends
// with the card taken back, and the login is offered again at once, with no
// mail to wait for, so the next sign-in gives a new code.
func TestLedLoginWhoseCodeTheServerForgotStartsAgain(t *testing.T) {
	t.Parallel()
	s, _, d, l := loginSetup(t)
	ctx := context.Background()
	d.Store = forgetful{s}
	l.code, l.typed = "ABCD-1234", make(chan struct{})
	r, err := s.GetCrew(ctx, "yardmaster")
	must(t, err)

	passUntil(t, d, "an ask how to log in", func() bool { return len(openAsks(t, s)) == 1 })
	pick := openAsks(t, s)[0]
	must(t, s.AnswerAsk(ctx, r.Journal, pick.Note.Seq, 1, "", "op", false, nil))
	passUntil(t, d, "the login's end told", func() bool {
		_, ev := kindCount(t, s, r.Journal, "login_led")
		return ev.Data["step"] == "failed"
	})
	if _, ev := kindCount(t, s, r.Journal, "login_led"); !strings.Contains(ev.Data["reason"].(string), "the yard forgot the sign-in code; the login starts again") {
		t.Errorf("the login ended for %v", ev.Data["reason"])
	}
	passUntil(t, d, "the ask again, with no mail", func() bool {
		a := openAsks(t, s)
		return len(a) == 1 && a[0].Note.Seq != pick.Note.Seq && !a[0].Ask.ShowsCode
	})
}

// A daemon that starts again finds its code card open with no lead to hold
// the code: it takes the card back and offers the login again, so no card
// waits on a code nobody holds.
func TestLedCodeCardDoesNotOutliveTheDaemon(t *testing.T) {
	t.Parallel()
	s, f, d, l := loginSetup(t)
	ctx := context.Background()
	leadCtx, stopLead := context.WithCancel(ctx)
	defer stopLead()
	l.code, l.typed = "ABCD-1234", make(chan struct{})
	r, err := s.GetCrew(ctx, "yardmaster")
	must(t, err)
	passUntilContext(t, leadCtx, d, "an ask how to log in", func() bool { return len(openAsks(t, s)) == 1 })
	must(t, s.AnswerAsk(ctx, r.Journal, openAsks(t, s)[0].Note.Seq, 1, "", "op", false, nil))
	passUntilContext(t, leadCtx, d, "the code card", func() bool {
		a := openAsks(t, s)
		return len(a) == 1 && a[0].Ask.ShowsCode
	})
	card := openAsks(t, s)[0]
	l.mu.Lock()
	gone := l.gone
	l.mu.Unlock()
	stopLead()
	select {
	case <-gone:
	case <-time.After(10 * time.Second):
		t.Fatal("the prior daemon's login leader did not stop")
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		if _, err := s.LoginCode(ctx, r.Journal, card.Note.Seq, "op"); codeGone(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the prior daemon's code holder did not end")
		}
	}

	again := &dispatch.Dispatcher{Store: s, Runners: map[string]dispatch.Runner{"fake": f}, PromptSettle: -1, PromptWait: -1,
		LeadLogin: l.lead, HarnessInstalled: d.HarnessInstalled}
	passUntil(t, again, "a card again", func() bool {
		a := openAsks(t, s)
		return len(a) == 1 && a[0].Note.Seq != card.Note.Seq
	})
	if q := openAsks(t, s)[0]; q.Ask.ShowsCode || !strings.HasPrefix(q.Ask.Question, "yardmaster is not logged in") {
		t.Errorf("the card again asks %q", q.Ask.Question)
	}
	notes, err := s.Notes(ctx, r.Journal)
	must(t, err)
	for _, a := range store.ResolveAsks(notes, time.Now()) {
		if a.Note.Seq == card.Note.Seq && a.State != store.AskTakenBack {
			t.Errorf("the code card is %v, want it taken back", a.State)
		}
	}
}
