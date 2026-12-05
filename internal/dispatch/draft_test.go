package dispatch_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/dispatch"
	"yardr.dev/yardr/internal/store"
)

func kindCount(t *testing.T, s store.API, bead, kind string) (n int, last store.Event) {
	t.Helper()
	evs, err := s.Events(context.Background(), bead, 200)
	must(t, err)
	for _, e := range evs {
		if e.Kind == kind {
			n++
			last = e
		}
	}
	return n, last
}

// Found live (yardr-ps05): a person was typing in the yardmaster's pane
// ("some creative..") when the yardmaster was nudged about its inbox, and the
// yardmaster got "some creative..yardr: 1 new in your inbox ..." as one
// message. A nudge is not typed into an input that holds text: it stays due,
// and is typed once, with the inbox as it then is, when the input is empty.
func TestNudgeWaitsForTextInTheInput(t *testing.T) {
	t.Parallel()
	s, f, d := crewSetup(t, store.CrewMember{})
	ctx := context.Background()
	must(t, d.Reconcile(ctx))
	before, err := s.GetCrew(ctx, "yardmaster")
	must(t, err)

	f.input = "some creative.."
	must(t, s.Mail(ctx, "yardmaster", "deploy freeze", "chris"))
	for range 3 {
		must(t, d.Reconcile(ctx))
	}
	if len(f.nudges) != 0 || f.submits != 0 {
		t.Fatalf("typed into an input that holds text: nudges %v, Enter sent %d times", f.nudges, f.submits)
	}
	if r, _ := s.GetCrew(ctx, "yardmaster"); r.Notified != before.Notified {
		t.Fatalf("a nudge that was not typed is recorded as said: notified %d -> %d", before.Notified, r.Notified)
	}

	// More mail while it waits: the nudge counts the inbox when it is typed.
	must(t, s.Mail(ctx, "yardmaster", "and a second thing", "chris"))
	must(t, d.Reconcile(ctx))
	f.input = ""
	for range 3 {
		must(t, d.Reconcile(ctx))
	}
	if len(f.nudges) != 1 || !strings.Contains(f.nudges[0], "yardr: 2 new in your inbox") {
		t.Fatalf("nudges after the input emptied = %q, want one that counts both", f.nudges)
	}
}

// A harness whose input the runner cannot tell, and a pane it cannot read,
// say nothing about the input: the nudge is typed as it was before yardr
// looked.
func TestNudgeIsTypedWhenTheInputCannotBeTold(t *testing.T) {
	t.Parallel()
	for name, set := range map[string]func(*crewRunner){
		"no mark":         func(f *crewRunner) { f.noInput = true },
		"pane unreadable": func(f *crewRunner) { f.blind = true },
	} {
		t.Run(name, func(t *testing.T) {
			s, f, d := crewSetup(t, store.CrewMember{})
			ctx := context.Background()
			must(t, d.Reconcile(ctx))
			f.input = "whatever the pane ends with"
			set(f)
			must(t, s.Mail(ctx, "yardmaster", "deploy freeze", "chris"))
			must(t, d.Reconcile(ctx))
			must(t, d.Reconcile(ctx))
			if len(f.nudges) != 1 {
				t.Fatalf("nudges = %q, want one", f.nudges)
			}
		})
	}
}

// Text that stays is an abandoned draft. It is still not typed after and
// not cleared; one nudge_held event on the crew member's journal says so after
// DraftWait, once per wait, and the nudge is typed when the text is gone.
func TestTextLeftInTheInputIsSaidOnceAndNeverTypedAfter(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, operator, sender, input, snippet string
	}{
		{"person mail", "ada", "chris", "some creative..", "some creative.."},
		{"unicode draft", "ada", "chris", " \n" + strings.Repeat("é", 30) + "\t" + strings.Repeat("界", 35), strings.Repeat("é", 30) + " " + strings.Repeat("界", 29) + "…"},
		{"61 characters", "ada", "chris", strings.Repeat("x", 61), strings.Repeat("x", 60) + "…"},
		{"crew mail", "ada", "scout", "some creative..", ""},
		{"no operator", "", "chris", "some creative..", "some creative.."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f, d := crewSetup(t, store.CrewMember{})
			ctx := context.Background()
			_, err := s.PutCrew(ctx, store.CrewMember{Name: "scout", Runner: "fake"}, "me")
			must(t, err)
			_, err = s.AddUser(ctx, "chris", "me")
			must(t, err)
			if tc.operator != "" {
				_, err = s.AddUser(ctx, tc.operator, "me")
				must(t, err)
				must(t, s.SetSetting(ctx, store.OperatorSetting, tc.operator, "me"))
			}
			notifier := &notifyRunner{crewRunner: f}
			d.Runners["fake"] = notifier
			checkTells := func(want int, snippet string) {
				t.Helper()
				mailCount, notificationCount := 0, 0
				if tc.sender == "chris" {
					notificationCount = want
					if tc.operator != "" {
						mailCount = want
					}
				}
				mails := mailsTo(t, s, "ada")
				notifications := notifier.shown()
				if len(mails) != mailCount || len(notifications) != notificationCount {
					t.Fatalf("tells: mail %d, notifications %d; want %d and %d", len(mails), len(notifications), mailCount, notificationCount)
				}
				if want == 0 {
					return
				}
				_, ev := kindCount(t, s, journalOf(t, s), "nudge_held")
				if notificationCount == 0 {
					if ev.Data["told"] != nil {
						t.Fatalf("crew mail caused a tell: %v", ev.Data)
					}
					return
				}
				line, _ := ev.Data["told"].(string)
				for _, part := range []string{"yardmaster's session has had text in its input for ", "while chris's mail waits unread", "send or clear the text in pane p-1: " + fmt.Sprintf("%q", snippet)} {
					if !strings.Contains(line, part) {
						t.Errorf("tell %q does not contain %q", line, part)
					}
				}
				if strings.ContainsAny(line, "\r\n") {
					t.Errorf("tell is not one line: %q", line)
				}
				if got := notifications[len(notifications)-1]; got != "yardr: yardmaster held by its input\n"+line {
					t.Errorf("notification = %q, want title and event's told line %q", got, line)
				}
				if mailCount > 0 && mails[len(mails)-1].Data["text"] != line {
					t.Errorf("mail = %v, want event's told line %q", mails[len(mails)-1].Data, line)
				}
			}
			now := time.Now()
			dispatch.SetClock(d, func() time.Time { return now })
			must(t, d.Reconcile(ctx))
			r, err := s.GetCrew(ctx, "yardmaster")
			must(t, err)
			r.Handle["pane"] = "p-1"
			must(t, s.SetCrewHandle(ctx, "yardmaster", r.Handle))

			f.input = tc.input
			must(t, s.Mail(ctx, "yardmaster", "deploy freeze", tc.sender))
			must(t, d.Reconcile(ctx))
			now = now.Add(9 * time.Minute)
			must(t, d.Reconcile(ctx))
			if n, _ := kindCount(t, s, r.Journal, "nudge_held"); n != 0 {
				t.Fatalf("nudge_held logged %d times before the text was there for 10 minutes", n)
			}
			checkTells(0, "")
			for range 3 {
				now = now.Add(time.Minute)
				must(t, d.Reconcile(ctx))
			}
			n, ev := kindCount(t, s, r.Journal, "nudge_held")
			if n != 1 || ev.Data["crew"] != "yardmaster" || ev.Data["reason"] == nil {
				t.Fatalf("nudge_held logged %d times, want once, naming the crew member: %+v", n, ev)
			}
			if len(f.nudges) != 0 || f.submits != 0 || f.input != tc.input {
				t.Fatalf("the draft was touched: nudges %v, Enter %d, input %q", f.nudges, f.submits, f.input)
			}

			checkTells(1, tc.snippet)
			f.input = ""
			must(t, d.Reconcile(ctx))
			if len(f.nudges) != 1 {
				t.Fatalf("nudges after the draft went = %q", f.nudges)
			}
			// A new wait says so again, counted from its own start.
			f.input = "another thought"
			must(t, s.Mail(ctx, "yardmaster", "second", tc.sender))
			must(t, d.Reconcile(ctx))
			if n, _ := kindCount(t, s, r.Journal, "nudge_held"); n != 1 {
				t.Fatalf("a new draft was said at once: nudge_held logged %d times", n)
			}
			now = now.Add(11 * time.Minute)
			must(t, d.Reconcile(ctx))
			if n, _ := kindCount(t, s, r.Journal, "nudge_held"); n != 2 {
				t.Fatalf("nudge_held logged %d times after a second wait, want 2", n)
			}

			checkTells(2, "another thought")

			// What it was nudged about and left unread is nudged again after five
			// minutes (yardr-rx51), and that is a nudge like any other: not typed
			// after text in the input however long it is due, typed once it is gone.
			f.input = ""
			must(t, d.Reconcile(ctx))
			if len(f.nudges) != 2 {
				t.Fatalf("nudges after the second draft went = %q, want the second mail's", f.nudges)
			}
			f.input = "a late thought"
			now = now.Add(6 * time.Minute)
			must(t, d.Reconcile(ctx))
			if len(f.nudges) != 2 || f.submits != 0 || f.input != "a late thought" {
				t.Fatalf("with the third draft in the input: nudges %q, Enter %d, input %q; want nothing typed and the draft left", f.nudges, f.submits, f.input)
			}
			f.input = ""
			must(t, d.Reconcile(ctx))
			if len(f.nudges) != 3 {
				t.Fatalf("nudges after the third draft went = %q, want the nudge said again", f.nudges)
			}
		})
	}
}

// cacheMenuLine is the first line of Kimi Code's question to a session that
// sat idle past its model's cache, as its pane showed it on 7 Oct 2026.
const cacheMenuLine = "This session has been idle for 44m and is ~198k tokens."

// Found live (yardr-vsen): a crew member on Kimi Code sat behind Kimi's
// menu to a session that was idle past its cache. The menu's selected
// answer reads as text in the input, so nudges were held, and nothing said
// so for ten minutes, or ever with one item in the inbox. A dialog of the
// harness is told of on the pass that finds it, once for as long as it is
// open, and is typed nothing; one that opens later is told of again.
func TestADialogInPlaceOfTheInputIsToldOfAtOnceAndOnce(t *testing.T) {
	t.Parallel()
	s, f, d := crewSetup(t, store.CrewMember{})
	ctx := context.Background()
	now := time.Now()
	dispatch.SetClock(d, func() time.Time { return now })
	must(t, d.Reconcile(ctx))
	r, err := s.GetCrew(ctx, "yardmaster")
	must(t, err)
	menu := func(on bool) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.input, f.dialog, f.line = "", "", ""
		if on {
			f.input, f.dialog, f.line = "Compact and continue", "cache_menu", cacheMenuLine
		}
	}

	menu(true)
	must(t, s.Mail(ctx, "yardmaster", "deploy freeze", "chris"))
	must(t, d.Reconcile(ctx))
	n, ev := kindCount(t, s, r.Journal, "nudge_held")
	if n != 1 || ev.Data["reason"] != "dialog" || ev.Data["dialog"] != "cache_menu" || ev.Data["text"] != cacheMenuLine ||
		ev.Data["crew"] != "yardmaster" || ev.Data["waited"] != nil ||
		!strings.Contains(fmt.Sprint(ev.Data["hint"]), "yardr leaves this dialog to you") {
		t.Fatalf("on the pass that found the menu: nudge_held %d times, want once with the dialog, its line and the hint that leaves it to the person: %+v", n, ev.Data)
	}
	// A second nudge into the same menu, and ten minutes of it, say nothing more.
	must(t, s.Mail(ctx, "yardmaster", "second", "chris"))
	for range 3 {
		now = now.Add(6 * time.Minute)
		must(t, d.Reconcile(ctx))
	}
	if n, _ := kindCount(t, s, r.Journal, "nudge_held"); n != 1 || len(f.nudges) != 0 || f.submits != 0 {
		t.Fatalf("with the menu still open: nudge_held %d times, nudges %q, Enter %d times; want one, none and none", n, f.nudges, f.submits)
	}

	menu(false)
	must(t, d.Reconcile(ctx))
	if len(f.nudges) != 1 {
		t.Fatalf("nudges after the menu was answered = %q, want one", f.nudges)
	}
	// The menu of a later idle spell is another dialog.
	menu(true)
	must(t, s.Mail(ctx, "yardmaster", "third", "chris"))
	must(t, d.Reconcile(ctx))
	must(t, d.Reconcile(ctx))
	if n, _ := kindCount(t, s, r.Journal, "nudge_held"); n != 2 || len(f.nudges) != 1 {
		t.Fatalf("at a second menu: nudge_held %d times in all, nudges %q; want two and one", n, f.nudges)
	}

	// A nudge said again (yardr-rx51) is typed into no menu either: when the
	// menu opens after a nudge for what stands, five minutes on and the
	// nudge due, it waits for the menu to be answered.
	menu(false)
	must(t, d.Reconcile(ctx))
	if len(f.nudges) != 2 {
		t.Fatalf("nudges after the second menu was answered = %q, want one more", f.nudges)
	}
	menu(true)
	now = now.Add(6 * time.Minute)
	must(t, d.Reconcile(ctx))
	if len(f.nudges) != 2 || f.submits != 0 {
		t.Fatalf("with a third menu open: nudges %q, Enter %d times; want nothing typed", f.nudges, f.submits)
	}
	menu(false)
	must(t, d.Reconcile(ctx))
	if len(f.nudges) != 3 {
		t.Fatalf("nudges after the third menu was answered = %q, want the nudge said again", f.nudges)
	}
}

// The nudge that ends the idle spell is the message Kimi answers with its
// menu and keeps behind it. It is typed and counts as said, so no later
// pass has anything to type that would find the menu: the pass that typed
// it tells. Enter is not sent for it, and a nudge that comes while the menu
// is open is held and says nothing more.
func TestADialogThatAnswersTheNudgeIsToldOfOnThePassThatTypedIt(t *testing.T) {
	t.Parallel()
	s, f, d := crewSetup(t, store.CrewMember{})
	ctx := context.Background()
	must(t, d.Reconcile(ctx))
	r, err := s.GetCrew(ctx, "yardmaster")
	must(t, err)

	f.asks, f.line = "cache_menu", cacheMenuLine
	must(t, s.Mail(ctx, "yardmaster", "deploy freeze", "chris"))
	must(t, d.Reconcile(ctx))
	n, ev := kindCount(t, s, r.Journal, "nudge_held")
	if n != 1 || ev.Data["reason"] != "dialog" || ev.Data["dialog"] != "cache_menu" || ev.Data["text"] != cacheMenuLine || len(f.nudges) != 1 {
		t.Fatalf("on the pass that typed the nudge: nudge_held %d times (%+v), nudges %q; want one of each", n, ev.Data, f.nudges)
	}
	must(t, s.Mail(ctx, "yardmaster", "second", "chris"))
	for range 3 {
		must(t, d.Reconcile(ctx))
	}
	if n, _ := kindCount(t, s, r.Journal, "nudge_held"); n != 1 || len(f.nudges) != 1 || f.submits != 0 {
		t.Fatalf("behind the menu: nudge_held %d times, nudges %q, Enter %d times; want one, one and none", n, f.nudges, f.submits)
	}
}

// A bead session's first prompt waits for a dialog in place of the input
// as it does for text there, and the bead has the one event at once.
func TestPendingPromptAtADialogIsToldOfAtOnce(t *testing.T) {
	t.Parallel()
	s, r, d, b := nudgeSetup(t)
	ctx := context.Background()
	r.status, r.input, r.dialog = "idle", "Compact and continue", "cache_menu"
	for range 3 {
		must(t, d.Reconcile(ctx))
	}
	n, ev := kindCount(t, s, b.ID, "nudge_held")
	if n != 1 || ev.Data["session"] == nil || ev.Data["reason"] != "dialog" || ev.Data["text"] != cacheMenuLine {
		t.Fatalf("nudge_held logged %d times, want once, naming the session and the dialog: %+v", n, ev.Data)
	}
	if h := handleOf(t, s, b.ID); len(r.nudges) != 0 || r.submits != 0 || h[store.PendingPrompt] != "read your brief" {
		t.Fatalf("prompt typed into a dialog: nudges %q, Enter %d, handle %v", r.nudges, r.submits, h)
	}
	r.input, r.dialog = "", ""
	must(t, d.Reconcile(ctx))
	must(t, d.Reconcile(ctx))
	if h := handleOf(t, s, b.ID); len(r.nudges) != 1 || h[store.PendingPrompt] != nil {
		t.Fatalf("after the dialog: nudges %q, handle %v", r.nudges, h)
	}
}

// The one text in an input that is yardr's to send: its own last nudge,
// alone there because its Enter was not taken. Left, it would hold back
// every nudge after it. With the agent idle for PromptSettle it gets Enter
// (session_prompt_typed on the journal says which text), nothing is typed
// after it, and the next nudge follows when the input is empty. Enter that
// does nothing is sent PromptTries times, PromptSettle apart, and then the
// yardmaster is told once.
func TestNudgeLeftInTheInputIsSubmitted(t *testing.T) {
	t.Parallel()
	s, f, d := crewSetup(t, store.CrewMember{})
	ctx := context.Background()
	now := time.Now()
	dispatch.SetClock(d, func() time.Time { return now })
	d.PromptSettle = 3 * time.Second
	must(t, d.Reconcile(ctx))
	r, err := s.GetCrew(ctx, "yardmaster")
	must(t, err)
	must(t, s.Mail(ctx, "yardmaster", "deploy freeze", "chris"))
	must(t, d.Reconcile(ctx))
	if len(f.nudges) != 1 {
		t.Fatalf("nudges = %q", f.nudges)
	}
	// As a harness shows it: wrapped to the pane's width.
	nudge := strings.TrimPrefix(f.nudges[0], agentOf(t, s)+": ")
	f.input = nudge[:40] + "\n" + nudge[40:]
	f.deaf = true
	must(t, s.Mail(ctx, "yardmaster", "second", "chris"))
	must(t, d.Reconcile(ctx))
	now = now.Add(2 * time.Second)
	must(t, d.Reconcile(ctx))
	if n, _ := kindCount(t, s, r.Journal, "session_prompt_typed"); f.submits != 0 || n != 0 {
		t.Fatalf("Enter sent %d times, %d events, before the agent was idle on its text for PromptSettle", f.submits, n)
	}
	now = now.Add(2 * time.Second)
	must(t, d.Reconcile(ctx))
	must(t, d.Reconcile(ctx))
	n, ev := kindCount(t, s, r.Journal, "session_prompt_typed")
	if f.submits != 1 || len(f.nudges) != 1 || n != 1 {
		t.Fatalf("Enter sent %d times, %d events, want one of each; nudges %q, want none typed after it", f.submits, n, f.nudges)
	}
	if ev.Data["crew"] != "yardmaster" || ev.Data["text"] != "a nudge" || ev.Data["submit"] != float64(1) ||
		!strings.Contains(fmt.Sprint(ev.Data["reason"]), "safety net") {
		t.Fatalf("session_prompt_typed = %+v", ev.Data)
	}
	for range dispatch.PromptTries + 2 {
		now = now.Add(4 * time.Second)
		must(t, d.Reconcile(ctx))
	}
	n, ev = kindCount(t, s, r.Journal, "session_prompt_gave_up")
	if f.submits != dispatch.PromptTries || n != 1 || ev.Data["typed"] != true || ev.Data["text"] != "a nudge" ||
		ev.Data["submits"] != float64(dispatch.PromptTries) || !strings.HasSuffix(fmt.Sprint(ev.Data["hint"]), " enter") {
		t.Fatalf("Enter sent %d times, session_prompt_gave_up logged %d times: %+v", f.submits, n, ev.Data)
	}
	if len(f.nudges) != 1 {
		t.Fatalf("typed after its own text: %q", f.nudges)
	}
	f.input = ""
	must(t, d.Reconcile(ctx))
	if len(f.nudges) != 2 {
		t.Fatalf("nudges after the input emptied = %q", f.nudges)
	}

	// With a person's words after it, it is theirs: no Enter.
	f.input = strings.TrimPrefix(f.nudges[1], agentOf(t, s)+": ") + " and what is this?"
	must(t, s.Mail(ctx, "yardmaster", "third", "chris"))
	for range 3 {
		now = now.Add(4 * time.Second)
		must(t, d.Reconcile(ctx))
	}
	if f.submits != dispatch.PromptTries || len(f.nudges) != 2 {
		t.Fatalf("a person's text was sent: Enter %d times, nudges %q", f.submits, f.nudges)
	}
}

// A later draft that happens to equal yardr's old nudge is still a person's
// text: only an immediately stranded nudge may be submitted as yardr's own.
func TestOldNudgeTextIsNotSubmitted(t *testing.T) {
	t.Parallel()
	s, f, d := crewSetup(t, store.CrewMember{})
	ctx := context.Background()
	now := time.Now()
	dispatch.SetClock(d, func() time.Time { return now })
	must(t, d.Reconcile(ctx))
	must(t, s.Mail(ctx, "yardmaster", "first", "chris"))
	must(t, d.Reconcile(ctx))
	if len(f.nudges) != 1 {
		t.Fatalf("first nudge = %q", f.nudges)
	}

	// The old nudge has long since either been taken or left alone. A person
	// types the same words later; that coincidence must not send Enter.
	now = now.Add(3 * d.Interval)
	f.input = strings.TrimPrefix(f.nudges[0], agentOf(t, s)+": ")
	f.deaf = true
	must(t, s.Mail(ctx, "yardmaster", "second", "chris"))
	must(t, d.Reconcile(ctx))
	if f.submits != 0 || len(f.nudges) != 1 || f.input == "" {
		t.Fatalf("old nudge text was treated as yardr's: Enter %d, nudges %q, input %q", f.submits, f.nudges, f.input)
	}
}

// The request to hand off before a rotation is a nudge too. Held back, it
// was not asked: the grace for the handoff does not run yet.
func TestRotationIsNotAskedIntoTextInTheInput(t *testing.T) {
	t.Parallel()
	s, f, d := crewSetup(t, store.CrewMember{MaxAge: "1ms", HandoffGrace: "1ms"})
	ctx := context.Background()
	must(t, d.Reconcile(ctx))
	f.input = "some creative.."
	time.Sleep(5 * time.Millisecond)
	for range 3 {
		must(t, d.Reconcile(ctx))
		time.Sleep(2 * time.Millisecond)
	}
	r, err := s.GetCrew(ctx, "yardmaster")
	must(t, err)
	if len(f.nudges) != 0 || r.RotationAskedAt != nil || r.RestartRequested != "" || f.n != 1 {
		t.Fatalf("rotation asked into a draft: nudges %q, asked %v, restart %q, starts %d",
			f.nudges, r.RotationAskedAt, r.RestartRequested, f.n)
	}
	f.input = ""
	must(t, d.Reconcile(ctx))
	if len(f.nudges) != 1 || !strings.Contains(f.nudges[0], "due for rotation") {
		t.Fatalf("nudges = %q", f.nudges)
	}
}

// A bead session gets one thing typed by the dispatcher, its pending first
// prompt, and that waits for text in the input in the same way: nothing is
// sent, the prompt stays pending and is not counted as lost, and one
// nudge_held event on the bead says so after DraftWait.
func TestPendingPromptWaitsForTextInTheInput(t *testing.T) {
	t.Parallel()
	s, r, d, b := nudgeSetup(t)
	ctx := context.Background()
	now := time.Now()
	dispatch.SetClock(d, func() time.Time { return now })
	r.status, r.input = "idle", "let me just"
	for range 3 {
		must(t, d.Reconcile(ctx))
	}
	if h := handleOf(t, s, b.ID); len(r.nudges) != 0 || r.submits != 0 || h[store.PendingPrompt] != "read your brief" {
		t.Fatalf("prompt typed into a draft: nudges %q, Enter %d, handle %v", r.nudges, r.submits, h)
	}
	now = now.Add(11 * time.Minute)
	must(t, d.Reconcile(ctx))
	must(t, d.Reconcile(ctx))
	if n, ev := kindCount(t, s, b.ID, "nudge_held"); n != 1 || ev.Data["session"] == nil {
		t.Fatalf("nudge_held logged %d times, want once, naming the session: %+v", n, ev)
	}
	if n, _ := kindCount(t, s, b.ID, "session_prompt_lost"); n != 0 {
		t.Fatalf("a prompt that was not sent is logged as lost %d times", n)
	}
	r.input = ""
	must(t, d.Reconcile(ctx))
	must(t, d.Reconcile(ctx))
	if h := handleOf(t, s, b.ID); len(r.nudges) != 1 || h[store.PendingPrompt] != nil {
		t.Fatalf("after the input emptied: nudges %q, handle %v", r.nudges, h)
	}
}
