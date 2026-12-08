package dispatch_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"yardr.dev/yardr/internal/dispatch"
	"yardr.dev/yardr/internal/store"
)

// notifyRunner is a crewRunner that also shows notifications, recording
// them: the fake of a runtime that tells a human at its machine.
type notifyRunner struct {
	*crewRunner
	mu       sync.Mutex
	notified []string
}

func (n *notifyRunner) Notify(_ context.Context, title, body string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.notified = append(n.notified, title+"\n"+body)
	return nil
}

func (n *notifyRunner) shown() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]string(nil), n.notified...)
}

// blockedSetup starts the yardmaster's line session under a runner that
// records its notifications, and leaves its agent blocked: two passes to
// start it, the block, one pass to record it. operator, when named, is
// added as a user and set as the yard's operator.
func blockedSetup(t *testing.T, operator string) (store.API, *notifyRunner, *dispatch.Dispatcher, string) {
	t.Helper()
	return blockedSetupOn(t, operator, func(n *notifyRunner) dispatch.Runner { return n })
}

// blockedSetupOn is blockedSetup with the runner the session runs under made
// of the notifying one by wrap: a runtime that can do more than it.
func blockedSetupOn(t *testing.T, operator string, wrap func(*notifyRunner) dispatch.Runner) (store.API, *notifyRunner, *dispatch.Dispatcher, string) {
	t.Helper()
	s, f, d := crewSetup(t, store.CrewMember{})
	ctx := context.Background()
	if operator != "" {
		if _, err := s.AddUser(ctx, operator, "me"); err != nil {
			t.Fatal(err)
		}
		if err := s.SetSetting(ctx, store.OperatorSetting, operator, "me"); err != nil {
			t.Fatal(err)
		}
	}
	n := &notifyRunner{crewRunner: f}
	d.Runners["fake"] = wrap(n)
	must(t, d.Reconcile(ctx))
	must(t, d.Reconcile(ctx))
	agent := agentOf(t, s)
	f.set(agent, "blocked")
	must(t, d.Reconcile(ctx))
	return s, n, d, agent
}

// mailsTo is the mail the log holds for to, oldest first.
func mailsTo(t *testing.T, s store.API, to string) []store.Event {
	t.Helper()
	evs, err := s.EventsOfKind(context.Background(), "mail", 100)
	if err != nil {
		t.Fatal(err)
	}
	var out []store.Event
	for _, e := range evs {
		if e.Data["to"] == to {
			out = append(out, e)
		}
	}
	return out
}

// journalTells is the human_notified events on journal, oldest first.
func journalTells(t *testing.T, s store.API, journal string) []store.Event {
	t.Helper()
	evs, err := s.Events(context.Background(), journal, 1000)
	if err != nil {
		t.Fatal(err)
	}
	var out []store.Event
	for _, e := range evs {
		if e.Kind == "human_notified" {
			out = append(out, e)
		}
	}
	return out
}

func journalOf(t *testing.T, s store.API) string {
	t.Helper()
	r, err := s.GetCrew(context.Background(), "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	return r.Journal
}

var blockedFor = regexp.MustCompile(`blocked for [0-9]+m[0-9]+s`)

// A crew session blocked past the limit tells once: mail to the operator
// naming the member, the session, how long and its restart, a notification
// beside it, and the event on its journal with the pane's tail. A later
// pass tells nothing more.
func TestCrewBlockedTellsOncePastLimit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, n, d, _ := blockedSetup(t, "jo")
	n.crewRunner.show("Allow this command? (y/n)")
	journal := journalOf(t, s)
	dispatch.SetClock(d, func() time.Time { return time.Now().Add(6 * time.Minute) })
	must(t, d.Reconcile(ctx))

	mails := mailsTo(t, s, "jo")
	if len(mails) != 1 {
		t.Fatalf("mail to jo = %d, want 1", len(mails))
	}
	text, _ := mails[0].Data["text"].(string)
	for _, want := range []string{"yardmaster", "line session", "yardr crew restart yardmaster"} {
		if !strings.Contains(text, want) {
			t.Errorf("mail %q does not name %q", text, want)
		}
	}
	if !blockedFor.MatchString(text) {
		t.Errorf("mail %q names no blocked-for duration", text)
	}
	if strings.Contains(text, "\n") {
		t.Errorf("mail %q is not one line", text)
	}
	if got := n.shown(); len(got) != 1 || !strings.Contains(got[0], text) {
		t.Fatalf("notifications = %q, want one carrying the mail's line", got)
	}
	tells := journalTells(t, s, journal)
	if len(tells) != 1 {
		t.Fatalf("human_notified on the journal = %d, want 1", len(tells))
	}
	data := tells[0].Data
	if data["crew"] != "yardmaster" {
		t.Errorf("tell data crew = %v, want yardmaster", data["crew"])
	}
	if _, ok := data["user"]; ok {
		t.Errorf("tell data carries user = %v, want none for the line session", data["user"])
	}
	if _, ok := data["blocked"].(string); !ok || data["blocked"] == "" {
		t.Errorf("tell data blocked = %v, want the duration", data["blocked"])
	}
	if data["tail"] != "Allow this command? (y/n)" {
		t.Errorf("tell data tail = %q, want the pane's end", data["tail"])
	}
	// The mail says that a card waits, and the pane numbers no answers, so the
	// card has Restart alone (and the You decide the store adds).
	if !strings.HasSuffix(text, "; a card waits among your decisions") {
		t.Errorf("mail %q does not end by saying that a card waits", text)
	}
	card := theCard(t, s)
	if !slices.Equal(card.Ask.Context, []string{"│ Allow this command? (y/n)"}) ||
		len(card.Ask.Options) != 2 || card.Ask.Options[0].Label != "Restart yardmaster" || card.Ask.Options[1].Label != store.YouDecide {
		t.Errorf("the card is %+v, want the pane quoted and Restart yardmaster alone", card.Ask)
	}
	if data["ask"] != float64(card.Note.Seq) {
		t.Errorf("tell data ask = %v, want the card %d", data["ask"], card.Note.Seq)
	}

	dispatch.SetClock(d, func() time.Time { return time.Now().Add(7 * time.Minute) })
	must(t, d.Reconcile(ctx))
	if mails := mailsTo(t, s, "jo"); len(mails) != 1 {
		t.Errorf("mail to jo after a further pass = %d, want 1", len(mails))
	}
	if got := n.shown(); len(got) != 1 {
		t.Errorf("notifications after a further pass = %d, want 1", len(got))
	}
	if tells := journalTells(t, s, journal); len(tells) != 1 {
		t.Errorf("human_notified after a further pass = %d, want 1", len(tells))
	}
	if again := theCard(t, s); again.Note.Seq != card.Note.Seq {
		t.Errorf("the card after a further pass is %d, want the same %d", again.Note.Seq, card.Note.Seq)
	}
}

// A crew session blocked for less than the limit tells nothing.
func TestCrewBlockedSilentUnderLimit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, n, d, _ := blockedSetup(t, "jo")
	journal := journalOf(t, s)
	if mails := mailsTo(t, s, "jo"); len(mails) != 0 {
		t.Fatalf("mail to jo for a fresh block = %d, want 0", len(mails))
	}
	dispatch.SetClock(d, func() time.Time { return time.Now().Add(4 * time.Minute) })
	must(t, d.Reconcile(ctx))
	if mails := mailsTo(t, s, "jo"); len(mails) != 0 {
		t.Errorf("mail to jo 4m into the block = %d, want 0", len(mails))
	}
	if got := n.shown(); len(got) != 0 {
		t.Errorf("notifications 4m into the block = %d, want 0", len(got))
	}
	if tells := journalTells(t, s, journal); len(tells) != 0 {
		t.Errorf("human_notified 4m into the block = %d, want 0", len(tells))
	}
}

// A block that ends and returns tells again: the next spell's start is
// past the earlier tell.
func TestCrewBlockedTellsAgainAfterNewSpell(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _, d, agent := blockedSetup(t, "jo")
	journal := journalOf(t, s)
	dispatch.SetClock(d, func() time.Time { return time.Now().Add(6 * time.Minute) })
	must(t, d.Reconcile(ctx))
	if mails := mailsTo(t, s, "jo"); len(mails) != 1 {
		t.Fatalf("mail to jo for the first spell = %d, want 1", len(mails))
	}
	fake := d.Runners["fake"].(*notifyRunner).crewRunner
	fake.set(agent, "idle")
	must(t, d.Reconcile(ctx))
	if r, err := s.GetCrew(ctx, "yardmaster"); err != nil || r.Status != "idle" {
		t.Fatalf("status after the idle pass = %q, want idle", r.Status)
	}
	fake.set(agent, "blocked")
	must(t, d.Reconcile(ctx))
	must(t, d.Reconcile(ctx))
	if mails := mailsTo(t, s, "jo"); len(mails) != 2 {
		t.Errorf("mail to jo for the returned spell = %d, want 2", len(mails))
	}
	if tells := journalTells(t, s, journal); len(tells) != 2 {
		t.Errorf("human_notified for the returned spell = %d, want 2", len(tells))
	}
}

// With no operator setting there is no mail to write: the pass logs and
// tells beside the machine only, and fails nothing.
func TestCrewBlockedWithoutOperatorTellsBesideTheMachine(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, n, d, _ := blockedSetup(t, "")
	journal := journalOf(t, s)
	dispatch.SetClock(d, func() time.Time { return time.Now().Add(6 * time.Minute) })
	must(t, d.Reconcile(ctx))
	if mails := mailsTo(t, s, "jo"); len(mails) != 0 {
		t.Errorf("mail without an operator = %d, want 0", len(mails))
	}
	if got := n.shown(); len(got) != 1 {
		t.Errorf("notifications without an operator = %d, want 1", len(got))
	}
	if tells := journalTells(t, s, journal); len(tells) != 1 {
		t.Errorf("human_notified without an operator = %d, want 1", len(tells))
	}
	// Nobody to ask: no card, and nothing on the handle that waits for one.
	if cards := openAsks(t, s); len(cards) != 0 || cardMark(t, s) != nil {
		t.Errorf("without an operator: %d cards open, mark %v, want neither", len(cards), cardMark(t, s))
	}
	must(t, d.Reconcile(ctx))
	if tells := journalTells(t, s, journal); len(tells) != 1 {
		t.Errorf("human_notified after a further pass = %d, want 1", len(tells))
	}
}

// The once-per memory is the journal, not the dispatcher's maps: a
// dispatcher that replaces the one that told tells nothing more.
func TestCrewBlockedTellSurvivesDispatcherReplacement(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, n, d, _ := blockedSetup(t, "jo")
	journal := journalOf(t, s)
	dispatch.SetClock(d, func() time.Time { return time.Now().Add(6 * time.Minute) })
	must(t, d.Reconcile(ctx))
	if tells := journalTells(t, s, journal); len(tells) != 1 {
		t.Fatalf("human_notified = %d, want 1", len(tells))
	}
	replacement := &dispatch.Dispatcher{Store: s, Runners: map[string]dispatch.Runner{"fake": n},
		PromptSettle: -1, PromptWait: -1}
	t.Cleanup(func() { dispatch.WaitLimitsIdle(replacement) })
	dispatch.SetClock(replacement, func() time.Time { return time.Now().Add(7 * time.Minute) })
	must(t, replacement.Reconcile(ctx))
	if mails := mailsTo(t, s, "jo"); len(mails) != 1 {
		t.Errorf("mail to jo after the replacement's pass = %d, want 1", len(mails))
	}
	if tells := journalTells(t, s, journal); len(tells) != 1 {
		t.Errorf("human_notified after the replacement's pass = %d, want 1", len(tells))
	}
}

// A conversation session is judged as its own session: the tell names
// its user and its restart.
func TestCrewBlockedConversationSessionTellsForItsUser(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, f, d := crewSetup(t, store.CrewMember{})
	if _, err := s.AddUser(ctx, "hal", "me"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddUser(ctx, "jo", "me"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting(ctx, store.OperatorSetting, "jo", "me"); err != nil {
		t.Fatal(err)
	}
	serveCrew(t, s, "", map[string]string{"hal": "/tmp/hal.env"})
	n := &notifyRunner{crewRunner: f}
	d.Runners["fake"] = n
	must(t, d.Reconcile(ctx))
	must(t, d.Reconcile(ctx))
	r, err := s.GetCrew(ctx, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	halAgent, _ := r.Conversations["hal"].Handle["agent"].(string)
	if halAgent == "" {
		t.Fatal("hal's conversation session did not start")
	}
	f.set(halAgent, "blocked")
	must(t, d.Reconcile(ctx))
	dispatch.SetClock(d, func() time.Time { return time.Now().Add(6 * time.Minute) })
	must(t, d.Reconcile(ctx))
	mails := mailsTo(t, s, "jo")
	if len(mails) != 1 {
		t.Fatalf("mail to jo = %d, want 1 (hal's session alone)", len(mails))
	}
	text, _ := mails[0].Data["text"].(string)
	for _, want := range []string{"conversation session for hal", "yardr crew restart yardmaster --for hal"} {
		if !strings.Contains(text, want) {
			t.Errorf("mail %q does not name %q", text, want)
		}
	}
	tells := journalTells(t, s, journalOf(t, s))
	if len(tells) != 1 {
		t.Fatalf("human_notified on the journal = %d, want 1", len(tells))
	}
	if tells[0].Data["user"] != "hal" {
		t.Errorf("tell data user = %v, want hal", tells[0].Data["user"])
	}
	// The card is hal's session's: it names it, restarts it, and is kept on its
	// handle and not the line session's.
	card := theCard(t, s)
	if card.Ask.Question != "yardmaster (for hal) is at a question in its pane: what should the yard answer?" ||
		len(card.Ask.Options) != 2 || card.Ask.Options[0].Label != "Restart yardmaster (for hal)" ||
		!strings.Contains(card.Ask.Options[0].Consequence, "as yardr crew restart yardmaster --for hal does") {
		t.Errorf("the card is %+v, want hal's session's own", card.Ask)
	}
	r, err = s.GetCrew(ctx, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	if r.Conversations["hal"].Handle["blocked_dialog_ask"] == nil || r.Handle["blocked_dialog_ask"] != nil {
		t.Errorf("the mark is on hal's handle %v and the line session's %v, want hal's alone",
			r.Conversations["hal"].Handle["blocked_dialog_ask"], r.Handle["blocked_dialog_ask"])
	}
}

// pressRunner is a notifying runner whose runtime can press a key in a pane
// (herdr's send-keys): the fake of what a person's pick on a card is carried
// out with. It records the keys it was asked for.
type pressRunner struct {
	*notifyRunner
	pressMu sync.Mutex
	pressed []string
	failing error
}

func (p *pressRunner) PressKey(_ context.Context, _ map[string]any, key string) error {
	p.pressMu.Lock()
	defer p.pressMu.Unlock()
	if p.failing != nil {
		return p.failing
	}
	p.pressed = append(p.pressed, key)
	return nil
}

func (p *pressRunner) presses() []string {
	p.pressMu.Lock()
	defer p.pressMu.Unlock()
	return append([]string(nil), p.pressed...)
}

func (p *pressRunner) failWith(err error) {
	p.pressMu.Lock()
	defer p.pressMu.Unlock()
	p.failing = err
}

// dialogPane is the end of the pane of a crew session a hook's permission
// dialog stops, as Claude Code draws it.
const dialogPane = "Bash command\n  yardr bead ask yardr-1abc - --to jo\nDo you want to proceed?\n❯ 1. Yes\n  2. No"

// dialogSetup is blockedSetup for a yard whose operator is jo, under a
// runtime that presses keys, with the pane at dialogPane.
func dialogSetup(t *testing.T) (store.API, *pressRunner, *dispatch.Dispatcher, string) {
	t.Helper()
	var p *pressRunner
	s, _, d, agent := blockedSetupOn(t, "jo", func(n *notifyRunner) dispatch.Runner {
		p = &pressRunner{notifyRunner: n}
		return p
	})
	p.show(dialogPane)
	return s, p, d, agent
}

// after makes d's clock read the real time and then how long.
func after(d *dispatch.Dispatcher, how time.Duration) {
	dispatch.SetClock(d, func() time.Time { return time.Now().Add(how) })
}

// raiseCard has jo's mail wait on the yardmaster, lets a minute and a second
// of its block pass, and answers the card that stands for it, with the seq of
// the mail that waits.
func raiseCard(t *testing.T, s store.API, d *dispatch.Dispatcher) (store.ResolvedAsk, uint64) {
	t.Helper()
	ctx := context.Background()
	must(t, s.Mail(ctx, "yardmaster", "can you look at the stalled session?", "jo"))
	waiting := mailsTo(t, s, "yardmaster")[0].Seq
	after(d, 61*time.Second)
	must(t, d.Reconcile(ctx))
	return theCard(t, s), waiting
}

// theCard is the one ask open on the yardmaster's journal.
func theCard(t *testing.T, s store.API) store.ResolvedAsk {
	t.Helper()
	asks := openAsks(t, s)
	if len(asks) != 1 {
		t.Fatalf("%d asks open on the yardmaster's journal, want the one card: %+v", len(asks), asks)
	}
	return asks[0]
}

// askOf is the ask seq on journal, however it stands.
func askOf(t *testing.T, s store.API, journal string, seq uint64) store.ResolvedAsk {
	t.Helper()
	notes, err := s.Notes(context.Background(), journal)
	must(t, err)
	for _, a := range store.ResolveAsks(notes, time.Now()) {
		if a.Note.Seq == seq {
			return a
		}
	}
	t.Fatalf("no ask %d on %s", seq, journal)
	return store.ResolvedAsk{}
}

// cardMark is the handle's mark of the card of the yardmaster's line session.
func cardMark(t *testing.T, s store.API) map[string]any {
	t.Helper()
	r, err := s.GetCrew(context.Background(), "yardmaster")
	must(t, err)
	m, _ := r.Handle["blocked_dialog_ask"].(map[string]any)
	return m
}

// Mail from a person that waits on a session blocked at a numbered dialog is
// told after a minute, not five, and the tell comes with a card among the
// operator's decisions: what the pane asks and shows, an option for each
// answer it numbers, and Restart. The mail says that the card waits, the event
// that tells names it, and the handle keeps it. A later pass, whose sweep of
// the daemon's asks on a journal must leave it be, puts nothing more.
func TestCrewBlockedPutsACardAMinuteAfterAPersonsMail(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _, d, _ := dialogSetup(t)
	must(t, s.Mail(ctx, "yardmaster", "can you look at the stalled session?", "jo"))
	waiting := mailsTo(t, s, "yardmaster")[0].Seq
	journal := journalOf(t, s)

	after(d, 30*time.Second)
	must(t, d.Reconcile(ctx))
	if got := mailsTo(t, s, "jo"); len(got) != 0 || len(openAsks(t, s)) != 0 {
		t.Fatalf("told 30s into the block: mail %d, cards %d", len(got), len(openAsks(t, s)))
	}

	after(d, 61*time.Second)
	must(t, d.Reconcile(ctx))
	tells := mailsTo(t, s, "jo")
	if len(tells) != 1 {
		t.Fatalf("mail to jo = %d, want the tell", len(tells))
	}
	if text, _ := tells[0].Data["text"].(string); !strings.Contains(text, "answer it in its pane, or run yardr crew restart yardmaster") ||
		!strings.Contains(text, "; a card waits among your decisions") || strings.Contains(text, "\n") {
		t.Errorf("the tell reads %q", text)
	}
	card := theCard(t, s)
	a := card.Ask
	if a.Question != "yardmaster is at a question in its pane: what should the yard answer?" || a.To != "jo" || a.Recommend != 0 || a.Why != "" {
		t.Errorf("the card asks %q of %q, recommending %d (%q)", a.Question, a.To, a.Recommend, a.Why)
	}
	wantContext := []string{"The pane asks: Do you want to proceed?",
		"│ Bash command", "│ yardr bead ask yardr-1abc - --to jo", "│ Do you want to proceed?", "│ ❯ 1. Yes", "│ 2. No",
		fmt.Sprintf("mail %d from jo waits unread", waiting)}
	if !slices.Equal(a.Context, wantContext) {
		t.Errorf("the card's context is\n%q\nwant\n%q", a.Context, wantContext)
	}
	wantOptions := []store.AskOption{
		{Label: "Yes", Consequence: "presses 1 in yardmaster's pane"},
		{Label: "No", Consequence: "presses 2 in yardmaster's pane"},
		{Label: "Restart yardmaster", Consequence: "starts a fresh session as yardr crew restart yardmaster does: once its agent is idle, or after its handoff grace of 15m0s"},
		{Label: store.YouDecide, Consequence: "leave it to yard"},
	}
	if !slices.Equal(a.Options, wantOptions) {
		t.Errorf("the card's options are %+v, want %+v", a.Options, wantOptions)
	}
	mark := cardMark(t, s)
	if mark["journal"] != journal || mark["ask"] != float64(card.Note.Seq) || mark["keys"] != "12" || mark["spell"] == nil || mark["spell"] == float64(0) {
		t.Errorf("the handle's mark is %v, want the card %d on %s with keys 12 and the spell", mark, card.Note.Seq, journal)
	}
	if n, last := kindCount(t, s, journal, "human_notified"); n != 1 || last.Data["ask"] != float64(card.Note.Seq) {
		t.Errorf("human_notified = %d, last %v, want one that names the card %d", n, last.Data, card.Note.Seq)
	}

	after(d, 90*time.Second)
	must(t, d.Reconcile(ctx))
	must(t, d.Reconcile(ctx))
	if got := mailsTo(t, s, "jo"); len(got) != 1 {
		t.Errorf("mail to jo after further passes = %d, want 1", len(got))
	}
	if again := theCard(t, s); again.Note.Seq != card.Note.Seq || again.State != store.AskOpen {
		t.Errorf("the card after further passes is %d (%v), want %d open", again.Note.Seq, again.State, card.Note.Seq)
	}
}

// Only a person's unread mail brings the tell forward: a session with none
// is told of at five minutes, as are the mail of the yard or of another crew
// member and the mail that was read.
func TestCrewBlockedMinuteIsForUnreadMailFromAPerson(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, s store.API)
		told  bool
	}{
		{"mail from a person", func(t *testing.T, s store.API) {
			must(t, s.Mail(context.Background(), "yardmaster", "hello", "jo"))
		}, true},
		{"no mail", func(t *testing.T, s store.API) {}, false},
		{"mail from another crew member", func(t *testing.T, s store.API) {
			ctx := context.Background()
			if _, err := s.PutCrew(ctx, store.CrewMember{Name: "scout", Runner: "fake"}, "me"); err != nil {
				t.Fatal(err)
			}
			must(t, s.Mail(ctx, "yardmaster", "hello", "scout"))
		}, false},
		{"mail from the yard", func(t *testing.T, s store.API) {
			must(t, s.Mail(context.Background(), "yardmaster", "hello", "yard"))
		}, false},
		{"mail that was read", func(t *testing.T, s store.API) {
			ctx := context.Background()
			must(t, s.Mail(ctx, "yardmaster", "hello", "jo"))
			must(t, s.AckInbox(ctx, "yardmaster", mailsTo(t, s, "yardmaster")[0].Seq))
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			s, _, d, _ := dialogSetup(t)
			tc.setup(t, s)
			after(d, 61*time.Second)
			must(t, d.Reconcile(ctx))
			if got := len(mailsTo(t, s, "jo")) == 1; got != tc.told {
				t.Errorf("told a minute and a second into the block = %v, want %v", got, tc.told)
			}
			if got := len(openAsks(t, s)) == 1; got != tc.told {
				t.Errorf("a card a minute and a second into the block = %v, want %v", got, tc.told)
			}
			after(d, 6*time.Minute)
			must(t, d.Reconcile(ctx))
			if n := len(mailsTo(t, s, "jo")); n != 1 {
				t.Errorf("mail to jo at six minutes = %d, want the one tell", n)
			}
			if n := len(openAsks(t, s)); n != 1 {
				t.Errorf("cards at six minutes = %d, want one", n)
			}
		})
	}
}

// A pick of an answer the pane numbers is pressed as its digit, once, and the
// yard logs it with who picked; a pass after it presses nothing more and
// the handle's mark is gone.
func TestCrewBlockedPickIsPressedOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, p, d, _ := dialogSetup(t)
	card, _ := raiseCard(t, s, d)
	journal := journalOf(t, s)

	must(t, s.AnswerAsk(ctx, journal, card.Note.Seq, 2, "", "jo", false, nil))
	must(t, d.Reconcile(ctx))
	if got := p.presses(); !slices.Equal(got, []string{"2"}) {
		t.Fatalf("keys pressed = %q, want 2", got)
	}
	evs := eventKinds(t, s, journal, "blocked_dialog_answered")
	if len(evs) != 1 {
		t.Fatalf("blocked_dialog_answered = %d, want 1", len(evs))
	}
	for k, want := range map[string]any{"crew": "yardmaster", "ask": float64(card.Note.Seq), "pick": "2", "by": "jo", "pressed": true} {
		if evs[0].Data[k] != want {
			t.Errorf("answered event %s = %v, want %v", k, evs[0].Data[k], want)
		}
	}
	if m := cardMark(t, s); m != nil {
		t.Errorf("the mark stands after the pick: %v", m)
	}
	must(t, d.Reconcile(ctx))
	must(t, d.Reconcile(ctx))
	if got := p.presses(); !slices.Equal(got, []string{"2"}) {
		t.Errorf("keys pressed after further passes = %q, want 2 alone", got)
	}
	if n := len(eventKinds(t, s, journal, "blocked_dialog_answered")); n != 1 {
		t.Errorf("blocked_dialog_answered after further passes = %d, want 1", n)
	}
	if n := len(mailsTo(t, s, "jo")); n != 1 {
		t.Errorf("mail to jo = %d, want the tell alone: the pick was carried out", n)
	}
}

// Restart on the card asks for a fresh session as yardr crew restart does,
// whether the card has choices or only that; picking the option the store
// adds, You decide, presses and restarts nothing, since the yard answers no
// dialog by itself.
func TestCrewBlockedRestartAndYouDecide(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, pane string
		option     int
		pick       string
	}{
		{"restart, after the choices", dialogPane, 3, "restart"},
		{"restart, alone", "Allow this command? (y/n)", 1, "restart"},
		{"you decide", dialogPane, 4, "none"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			s, p, d, _ := dialogSetup(t)
			p.show(tc.pane)
			card, _ := raiseCard(t, s, d)
			journal := journalOf(t, s)
			if got := card.Ask.Options[len(card.Ask.Options)-2].Label; got != "Restart yardmaster" {
				t.Fatalf("the option before You decide is %q, want Restart yardmaster", got)
			}
			must(t, s.AnswerAsk(ctx, journal, card.Note.Seq, tc.option, "", "jo", false, nil))
			must(t, d.Reconcile(ctx))
			restarts := eventKinds(t, s, journal, "crew_restart_requested")
			if got := tc.pick == "restart"; (len(restarts) == 1) != got {
				t.Fatalf("crew_restart_requested = %d, want it %v", len(restarts), got)
			}
			if len(restarts) == 1 && restarts[0].Data["reason"] != "restarted from the blocked-dialog card" {
				t.Errorf("restart reason = %v", restarts[0].Data["reason"])
			}
			if got := p.presses(); len(got) != 0 {
				t.Errorf("keys pressed = %q, want none", got)
			}
			evs := eventKinds(t, s, journal, "blocked_dialog_answered")
			if len(evs) != 1 || evs[0].Data["pick"] != tc.pick || evs[0].Data["by"] != "jo" {
				t.Errorf("blocked_dialog_answered = %+v, want one with pick %s by jo", evs, tc.pick)
			}
			if m := cardMark(t, s); m != nil {
				t.Errorf("the mark stands after the pick: %v", m)
			}
		})
	}
}

// A card whose session is no longer at its question is taken back with why,
// and its mark goes, where the dialog was answered in the pane, where the
// session was asked to restart, and where the card was put for an earlier
// spell of blocks than the one the session is in. Nothing is pressed for a
// card that is gone: it takes no answer.
func TestCrewBlockedCardTakenBackWhenSessionLeavesTheQuestion(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		move func(t *testing.T, s store.API, p *pressRunner, agent string)
	}{
		{"answered in the pane", func(t *testing.T, s store.API, p *pressRunner, agent string) { p.set(agent, "working") }},
		{"gone", func(t *testing.T, s store.API, p *pressRunner, agent string) { p.set(agent, "") }},
		{"restart asked", func(t *testing.T, s store.API, p *pressRunner, agent string) {
			must(t, s.RequestRestartFor(context.Background(), "yardmaster", "", "by hand", "", "jo"))
		}},
		{"the card is of an earlier spell", func(t *testing.T, s store.API, p *pressRunner, agent string) {
			r, err := s.GetCrew(context.Background(), "yardmaster")
			must(t, err)
			mark := maps.Clone(r.Handle["blocked_dialog_ask"].(map[string]any))
			mark["spell"] = float64(1)
			must(t, s.SetCrewHandleFor(context.Background(), "yardmaster", "", func() map[string]any {
				h := maps.Clone(r.Handle)
				h["blocked_dialog_ask"] = mark
				return h
			}()))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			s, p, d, agent := dialogSetup(t)
			card, _ := raiseCard(t, s, d)
			journal := journalOf(t, s)
			tc.move(t, s, p, agent)
			must(t, d.Reconcile(ctx))
			got := askOf(t, s, journal, card.Note.Seq)
			if got.State != store.AskTakenBack || got.Current == nil || got.Current.Answer.Words != "yardmaster is no longer at the question" {
				t.Errorf("the card is %v (%+v), want it taken back: yardmaster is no longer at the question", got.State, got.Current)
			}
			if m := cardMark(t, s); m != nil {
				t.Errorf("the mark stands after the card was taken back: %v", m)
			}
			if err := s.AnswerAsk(ctx, journal, card.Note.Seq, 1, "", "jo", false, nil); err == nil {
				t.Errorf("the card taken back took an answer")
			}
			must(t, d.Reconcile(ctx))
			if got := p.presses(); len(got) != 0 {
				t.Errorf("keys pressed = %q, want none", got)
			}
			if n := len(eventKinds(t, s, journal, "blocked_dialog_answered")); n != 0 {
				t.Errorf("blocked_dialog_answered = %d, want none for a card that was taken back", n)
			}
		})
	}
}

// A pick is pressed only into the pane the card was put for. An answered ask
// cannot be taken back, so a pick that finds the pane moved on is left
// unpressed, said so in the event, and told to the person who made it: it
// would otherwise read as carried out.
func TestCrewBlockedPickIsNotPressedIntoAnotherQuestion(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		move func(p *pressRunner, agent string)
		why  string
	}{
		{"the pane shows other choices", func(p *pressRunner, _ string) {
			p.show("Do you want to make this edit to main.go?\n❯ 1. Yes\n  2. Yes, allow all edits during this session\n  3. No")
		}, "its pane no longer shows the choices of the card"},
		{"the pane shows the same words under other numbers", func(p *pressRunner, _ string) {
			p.show("Do you want to proceed?\n❯ 1. No\n  2. Yes")
		}, "its pane no longer shows the choices of the card"},
		{"the pane has none", func(p *pressRunner, _ string) { p.show("Working…") },
			"its pane no longer shows the choices of the card"},
		{"the session is working again", func(p *pressRunner, agent string) { p.set(agent, "working") },
			"yardmaster is no longer at the question"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			s, p, d, agent := dialogSetup(t)
			card, _ := raiseCard(t, s, d)
			journal := journalOf(t, s)
			must(t, s.AnswerAsk(ctx, journal, card.Note.Seq, 1, "", "jo", false, nil))
			tc.move(p, agent)
			must(t, d.Reconcile(ctx))
			if got := p.presses(); len(got) != 0 {
				t.Errorf("keys pressed = %q, want none", got)
			}
			evs := eventKinds(t, s, journal, "blocked_dialog_answered")
			if len(evs) != 1 || evs[0].Data["pressed"] != false || evs[0].Data["why"] != tc.why || evs[0].Data["pick"] != "1" {
				t.Fatalf("blocked_dialog_answered = %+v, want one: pick 1, not pressed, why %q", evs, tc.why)
			}
			// The tell, and then the word that the pick went nowhere.
			mails := mailsTo(t, s, "jo")
			if len(mails) != 2 {
				t.Fatalf("mail to jo = %d, want the tell and the word of the pick", len(mails))
			}
			if text, _ := mails[1].Data["text"].(string); text != "Your pick on the card of yardmaster was not carried out: "+tc.why+"." {
				t.Errorf("the word of the pick reads %q", text)
			}
			if m := cardMark(t, s); m != nil {
				t.Errorf("the mark stands after the pick: %v", m)
			}
		})
	}
}

// A key that could not be pressed is told to the person who picked it and not
// tried again: the pick is carried out once or not at all, since a digit
// pressed a second time would land in whatever dialog follows the first.
func TestCrewBlockedPickThatCannotBePressedIsToldNotRepeated(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, p, d, _ := dialogSetup(t)
	card, _ := raiseCard(t, s, d)
	journal := journalOf(t, s)
	p.failWith(errors.New("herdr is not answering"))
	must(t, s.AnswerAsk(ctx, journal, card.Note.Seq, 1, "", "jo", false, nil))
	must(t, d.Reconcile(ctx))
	evs := eventKinds(t, s, journal, "blocked_dialog_answered")
	if len(evs) != 1 || evs[0].Data["pressed"] != false || evs[0].Data["why"] != "the key could not be pressed" ||
		evs[0].Data["error"] != "herdr is not answering" {
		t.Fatalf("blocked_dialog_answered = %+v, want one: not pressed, the key could not be", evs)
	}
	if got := mailsTo(t, s, "jo"); len(got) != 2 || got[1].Data["text"] != "Your pick on the card of yardmaster was not carried out: the key could not be pressed." {
		t.Errorf("mail to jo = %+v, want the tell and the word of the pick", got)
	}
	if m := cardMark(t, s); m != nil {
		t.Errorf("the mark stands after the pick: %v", m)
	}
	p.failWith(nil)
	must(t, d.Reconcile(ctx))
	must(t, d.Reconcile(ctx))
	if got := p.presses(); len(got) != 0 {
		t.Errorf("keys pressed after the failure = %q, want none", got)
	}
	if n := len(eventKinds(t, s, journal, "blocked_dialog_answered")); n != 1 {
		t.Errorf("blocked_dialog_answered = %d, want 1", n)
	}
}

// The card is the handle's and the store's, not the dispatcher's: a daemon
// that replaces the one that put it presses the pick that came meanwhile.
func TestCrewBlockedCardSurvivesDispatcherReplacement(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, p, d, _ := dialogSetup(t)
	card, _ := raiseCard(t, s, d)
	must(t, s.AnswerAsk(ctx, journalOf(t, s), card.Note.Seq, 1, "", "jo", false, nil))
	replacement := &dispatch.Dispatcher{Store: s, Runners: map[string]dispatch.Runner{"fake": p}, PromptSettle: -1, PromptWait: -1}
	t.Cleanup(func() { dispatch.WaitLimitsIdle(replacement) })
	after(replacement, 2*time.Minute)
	must(t, replacement.Reconcile(ctx))
	if got := p.presses(); !slices.Equal(got, []string{"1"}) {
		t.Errorf("keys pressed by the replacement = %q, want 1", got)
	}
}

// A card no session's handle names (its session was replaced while no daemon
// ran) is taken back by the sweep of the daemon's asks, with the card's why
// and not a led login's.
func TestCrewBlockedCardOfAReplacedSessionIsTakenBack(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _, d, _ := dialogSetup(t)
	card, _ := raiseCard(t, s, d)
	journal := journalOf(t, s)
	r, err := s.GetCrew(ctx, "yardmaster")
	must(t, err)
	h := maps.Clone(r.Handle)
	delete(h, "blocked_dialog_ask")
	must(t, s.SetCrewHandleFor(ctx, "yardmaster", "", h))
	must(t, d.Reconcile(ctx))
	got := askOf(t, s, journal, card.Note.Seq)
	if got.State != store.AskTakenBack || got.Current == nil || got.Current.Answer.Words != "yardmaster is no longer at the question" {
		t.Errorf("the orphaned card is %v (%+v), want it taken back: yardmaster is no longer at the question", got.State, got.Current)
	}
}

// A pane that cannot be read does not hold the tell back. Its event says so
// with the error, as it always has, for the operator who reads events whole;
// the card says only that the pane could not be read, since a card is read
// more widely, and offers Restart alone.
func TestCrewBlockedPaneThatCannotBeReadStillTells(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, n, d, _ := blockedSetup(t, "jo")
	n.crewRunner.blindTail(errors.New("herdr pane read: no such pane /tmp/herdr.sock"))
	after(d, 6*time.Minute)
	must(t, d.Reconcile(ctx))
	tells := journalTells(t, s, journalOf(t, s))
	if len(tells) != 1 || tells[0].Data["tail"] != "(pane not readable: herdr pane read: no such pane /tmp/herdr.sock)" {
		t.Fatalf("human_notified = %+v, want one that says the pane was not readable and why", tells)
	}
	card := theCard(t, s)
	if !slices.Equal(card.Ask.Context, []string{"Its pane could not be read."}) ||
		len(card.Ask.Options) != 2 || card.Ask.Options[0].Label != "Restart yardmaster" {
		t.Errorf("the card is %+v, want Restart alone and no word of the error", card.Ask)
	}
}

// A runtime that cannot press a key offers no answers it could not carry
// out: the card has Restart alone, though the pane numbers its answers.
func TestCrewBlockedCardWithoutKeysOffersRestartAlone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, n, d, _ := blockedSetup(t, "jo")
	n.crewRunner.show(dialogPane)
	after(d, 6*time.Minute)
	must(t, d.Reconcile(ctx))
	card := theCard(t, s)
	if len(card.Ask.Options) != 2 || card.Ask.Options[0].Label != "Restart yardmaster" || card.Ask.Options[1].Label != store.YouDecide {
		t.Errorf("the card's options are %+v, want Restart yardmaster alone and You decide", card.Ask.Options)
	}
	if mark := cardMark(t, s); mark == nil || mark["keys"] != "" {
		t.Errorf("the handle's mark is %v, want one with no keys", mark)
	}
}
