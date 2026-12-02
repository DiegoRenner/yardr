package dispatch

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/store"
)

// leadCode is the step of a login whose leader printed a code for the person
// to type on its sign-in page (a device-code sign-in): the code ask shows it,
// and the lead waits on the leader, not on the ask, which a person answers
// once they have typed it and which moves nothing.
const leadCode = "code"

// codeForgotWhy ends a lead whose code the server forgot while the card
// showed it (it restarted): the card would show nothing to type, so the
// login starts again with a new code.
const codeForgotWhy = "the yard forgot the sign-in code; the login starts again"

// codeHold is a lead's code held in the server's memory for its code ask
// (store.ShowLoginCode), for as long as the login waits on it. The daemon
// holds the code only in the leader's line it read, and writes it nowhere:
// not in the ask, a note, an event, mail or its log.
type codeHold struct {
	ask  uint64
	stop context.CancelFunc
	// lost is closed when the server forgot the code while it was held.
	lost chan struct{}
}

// leaderURL acts on the sign-in page and the code a leader's line names: the
// page is kept for the next ask, and a code is shown on a code ask of its own
// while the server holds it. A line that takes the login past the code (its
// next need, or its end) leaves the code first, before that line's own ask.
func (d *Dispatcher) leaderURL(ctx context.Context, l *harnessLead, line leadLine) {
	if line.Need != "open_url" {
		if line.Need != "" || line.Done {
			d.leaveCode(ctx, l)
		}
		return
	}
	if strings.HasPrefix(line.URL, "https://") && !slices.Contains(l.urls, line.URL) {
		l.urls = append(l.urls, line.URL)
	}
	if line.Code == "" || l.leader == nil {
		return
	}
	d.leaveCode(ctx, l)
	h, _ := agents.Lookup(l.kind)
	settings, err := d.Store.Settings(ctx)
	if err != nil {
		d.Log.Warn("ask for a harness's sign-in code", "kind", l.kind, "err", err)
		_ = l.leader.Answers.Close()
		return
	}
	seq, err := d.Store.AddAsk(ctx, l.seat.journal, store.Ask{
		Question: fmt.Sprintf("Sign in to %s and type the code this card shows", h.Label),
		To:       settings[store.OperatorSetting],
		Context: []string{
			"Sign in on this page: " + line.URL,
			"The code is held in the yard's memory while the login waits, and kept nowhere.",
		},
		Options:   []store.AskOption{{Label: "Done", Consequence: "the login goes on by itself once you have typed it"}},
		ShowsCode: true,
	}, actor)
	if err != nil {
		// Without the card nobody can type the code: the leader stops when
		// its stdin closes, and the lead ends with it.
		d.Log.Warn("ask for a harness's sign-in code", "kind", l.kind, "err", err)
		_ = l.leader.Answers.Close()
		return
	}
	l.ask, l.step = seq, leadCode
	d.markLeadAsk(ctx, l.seat, l)
	// The code is held on a context of the lead's own, which the lead's stop
	// ends too, so a lead that ends by any way forgets it.
	held, stopCode := context.WithCancel(ctx)
	hold := &codeHold{ask: seq, stop: stopCode, lost: make(chan struct{})}
	l.code = hold
	leaderStop, lines, journal, kind := l.stop, l.lines, l.seat.journal, l.kind
	l.stop = func() { stopCode(); leaderStop() }
	go func() {
		err := d.Store.ShowLoginCode(held, journal, seq, line.Code)
		if held.Err() != nil {
			return
		}
		// The server forgot the code, or never held it. The lead is the
		// pass's to end: this says why on the leader's lines and stops the
		// leader, whose end ends the lead (carryLead).
		d.Log.Warn("the yard holds no sign-in code for its card", "kind", kind, "ask", seq, "err", err)
		close(hold.lost)
		select {
		case lines <- leadLine{Error: codeForgotWhy}:
		default:
		}
		leaderStop()
		d.wake()
	}()
}

// leaveCode ends the holding of l's code, and takes its ask back where the
// person had not answered it yet: the login went on without it.
func (d *Dispatcher) leaveCode(ctx context.Context, l *harnessLead) {
	if l.code == nil {
		return
	}
	l.code.stop()
	if state, _ := d.askState(ctx, l.seat.journal, l.code.ask); state == store.AskOpen || state == store.AskAside {
		_ = d.Store.TakeBackAsk(ctx, l.seat.journal, l.code.ask, "the login went on", actor)
	}
	if l.ask == l.code.ask {
		l.ask = 0
	}
	l.code = nil
}

// codeLost lets a kind whose lead ended because the server forgot its code be
// offered at once, and not on its next mail: the person was signing in, and
// a new login gives a new code.
func (d *Dispatcher) codeLost(l *harnessLead) {
	if l.code == nil {
		return
	}
	select {
	case <-l.code.lost:
		delete(d.loginRests, l.kind)
	default:
	}
}
