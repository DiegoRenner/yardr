package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

// defaultYard is an answer yard where the yard takes defaults (ask_defaults
// on), with its clock in the test's hand (y.now, pinned): the callers are
// sequential, as the package clock is shared.
func defaultYard(t *testing.T) *askYard {
	t.Helper()
	pinClockFixed(t, askNow)
	y := answerYard(t)
	pinClock(t, &y.now)
	if err := y.SetSetting(y.ctx, AskDefaultsSetting, "on", "mckean"); err != nil {
		t.Fatal(err)
	}
	return y
}

// byIn is the time d after the yard's now, as an ask's By holds it.
func (y *askYard) byIn(d time.Duration) *time.Time {
	at := y.now.Add(d)
	return &at
}

// withDefault is linksAsk naming its second option as the default, due in d.
func (y *askYard) withDefault(d time.Duration) Ask {
	a := linksAsk()
	a.AskDefault = AskDefault{Default: []int{2}, By: y.byIn(d)}
	return a
}

// fire runs the daemon's pass at the yard's now.
func (y *askYard) fire(t *testing.T) *TimerPass {
	t.Helper()
	pass, err := y.FireTimers(y.ctx, y.now)
	if err != nil {
		t.Fatal(err)
	}
	return pass
}

// defaultRows are the rows of the index, in the order the pass reads them.
func (y *askYard) defaultRows(t *testing.T) []askDefaultRow {
	t.Helper()
	var rows []askDefaultRow
	if err := y.read(func(tx *bolt.Tx) error {
		return each(tx, bAskDefaults, "", func(_ []byte, r *askDefaultRow) error {
			rows = append(rows, *r)
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	return rows
}

// one is the resolved ask seq of the bead.
func (y *askYard) one(t *testing.T, seq uint64) ResolvedAsk {
	t.Helper()
	for _, r := range y.resolved(t) {
		if r.Note.Seq == seq {
			return r
		}
	}
	t.Fatalf("no ask %d on the bead", seq)
	return ResolvedAsk{}
}

// answeredByTheYard reports whether any answer to r is the yard's.
func answeredByTheYard(r ResolvedAsk) bool {
	for _, a := range r.Answers {
		if a.Note.Author == "yard" || a.Answer.Default {
			return true
		}
	}
	return false
}

// The flags of an ask's default are refused each with its reason, and a refused
// ask stores nothing: not the note, not the index row. The yard's own rule is
// the operator's: with ask_defaults off both flags are refused naming it and
// the command that turns it on, and a time sooner than ask_default_min names
// that setting and its value.
func TestAskDefaultRefusals(t *testing.T) {
	// Sequential: the package's fake clock.
	y := defaultYard(t)
	notes := func() int {
		n, err := y.Notes(y.ctx, y.bead)
		if err != nil {
			t.Fatal(err)
		}
		return len(n)
	}
	set := func(key, value string) {
		t.Helper()
		if err := y.SetSetting(y.ctx, key, value, "mckean"); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name  string
		setup func()
		mod   func(a *Ask)
		want  []string
	}{
		{name: "a default with no time", mod: func(a *Ask) { a.By = nil }, want: []string{"--default needs --by"}},
		{name: "a time with no default", mod: func(a *Ask) { a.Default = nil }, want: []string{"--by needs --default"}},
		{name: "an option the ask has not", mod: func(a *Ask) { a.Default = []int{3} }, want: []string{"--default 3", "options 1..2"}},
		{name: "you decide", mod: func(a *Ask) { a.Default = []int{3} }, want: []string{YouDecide, "never a default"}},
		{name: "option none", mod: func(a *Ask) { a.Default = []int{0} }, want: []string{"options 1..2"}},
		{name: "two picks on an ask that takes one", mod: func(a *Ask) { a.Default = []int{1, 2} }, want: []string{"--several makes an ask that takes more"}},
		{name: "an option named twice", mod: func(a *Ask) { a.Several, a.Default = true, []int{2, 2} }, want: []string{"an option is named twice"}},
		{name: "an ask that wants words", mod: func(a *Ask) { a.Options, a.Recommend, a.Why = nil, 0, "" }, want: []string{"--default needs options"}},
		{name: "a move", mod: func(a *Ask) { a.Move = []string{"new", "backlog"} }, want: []string{"takes no --move", "never moves a bead, runs a command or gives a secret"}},
		{name: "a secret", mod: func(a *Ask) { a.Secret = &AskSecret{Source: "crm"} }, want: []string{"a secret ask takes no --default", "gives a secret"}},
		{name: "a run", mod: func(a *Ask) { a.Run = &AskRun{Argv: []string{"settings", "set", "name", "north"}} }, want: []string{"a run ask takes no --default", "runs a command"}},
		{name: "a depot-push", mod: func(a *Ask) { a.DepotPush = &AskDepotPush{Depot: "yardr"} }, want: []string{"a depot-push ask takes no --default"}},
		{name: "a person of another yard", mod: func(a *Ask) { a.To = "ada@north" }, want: []string{"the yard that asks keeps the clock"}},
		{name: "a time that has passed", mod: func(a *Ask) { a.By = y.byIn(-time.Minute) }, want: []string{"is not in the future"}},
		{name: "a time sooner than the yard allows", mod: func(a *Ask) { a.By = y.byIn(30 * time.Minute) }, want: []string{"is sooner than the yard allows", "ask_default_min 1h"}},
		{name: "a time sooner than the operator raised it to", setup: func() { set(AskDefaultMinSetting, "2h") },
			mod: func(a *Ask) { a.By = y.byIn(90 * time.Minute) }, want: []string{"ask_default_min 2h"}},
		{name: "a time too far ahead", mod: func(a *Ask) { a.By = y.byIn(31 * 24 * time.Hour) }, want: []string{"more than 30d ahead"}},
		{name: "the setting off", setup: func() { set(AskDefaultsSetting, "off") },
			want: []string{"ask_defaults is off", "yardr settings set ask_defaults on"}},
		{name: "the setting never set", setup: func() { set(AskDefaultsSetting, "") }, want: []string{"ask_defaults is off"}},
		{name: "a closed bead", setup: func() {
			if _, err := y.CloseBead(y.ctx, y.bead, "done", Expect{}, "yardmaster"); err != nil {
				t.Fatal(err)
			}
		}, want: []string{"is closed", "could never be answered"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			set(AskDefaultsSetting, "on")
			set(AskDefaultMinSetting, "")
			if c.setup != nil {
				c.setup()
			}
			a := y.withDefault(2 * time.Hour)
			if c.mod != nil {
				c.mod(&a)
			}
			before := notes()
			_, err := y.AddAsk(y.ctx, y.bead, a, "yardmaster")
			if err == nil {
				t.Fatal("the ask was stored")
			}
			for _, want := range c.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("refused as %q, want it to say %q", err, want)
				}
			}
			if got := notes(); got != before {
				t.Errorf("a refused ask left %d notes", got-before)
			}
			if rows := y.defaultRows(t); len(rows) != 0 {
				t.Errorf("a refused ask left index rows %+v", rows)
			}
		})
	}
}

// A default is stored in card order and to the second in UTC, the index holds
// it by its time, and the ask is drawn with the time and what it takes. The
// soonest allowed is allowed: --by 1h with ask_default_min 1h is read by the
// yard a moment after the command read its clock.
func TestAskDefaultIsStoredIndexedAndShown(t *testing.T) {
	// Sequential: the package's fake clock.
	y := defaultYard(t)
	bead, err := y.GetBead(y.ctx, y.bead)
	if err != nil {
		t.Fatal(err)
	}
	seq := y.ask(t, y.withDefault(2*time.Hour+700*time.Millisecond), "yardmaster")
	r := y.one(t, seq)
	by := y.now.Add(2 * time.Hour)
	if got := r.Ask.Default; len(got) != 1 || got[0] != 2 || r.Ask.By == nil || !r.Ask.By.Equal(by) || r.Ask.By.Location() != time.UTC {
		t.Fatalf("the ask holds %v by %v, want 2 by %v", got, r.Ask.By, by)
	}
	if rows := y.defaultRows(t); len(rows) != 1 || rows[0] != (askDefaultRow{Bead: bead.UUID, Ask: seq, By: by}) {
		t.Fatalf("the index holds %+v", rows)
	}
	text := strings.Join(r.Lines(testCatalogue()), "\n")
	want := "no answer by " + Clock(by, y.now) + ": takes 2 (After Friday)"
	if !strings.Contains(text, want) || strings.Index(text, want) < strings.Index(text, "3. You decide") {
		t.Errorf("the ask is drawn without %q under its options:\n%s", want, text)
	}

	// An ask that takes several names several, in card order, and says so.
	sev := severalAsk()
	sev.AskDefault = AskDefault{Default: []int{3, 1}, By: y.byIn(time.Hour)}
	r = y.one(t, y.ask(t, sev, "yardmaster"))
	if got := r.Ask.Default; len(got) != 2 || got[0] != 1 || got[1] != 3 {
		t.Fatalf("the several default is %v, want 1, 3", got)
	}
	if text = strings.Join(r.Lines(testCatalogue()), "\n"); !strings.Contains(text, ": takes 1, 3 (The race in the queue; The slow test)") {
		t.Errorf("the several default is drawn as:\n%s", text)
	}

	// Put aside, the ask still says what the yard takes.
	y.answer(t, Answer{Ask: seq, Later: true}, "mckean")
	if text = strings.Join(y.one(t, seq).Lines(testCatalogue()), "\n"); !strings.Contains(text, "put aside until") || !strings.Contains(text, "takes 2 (After Friday)") {
		t.Errorf("an ask put aside is drawn as:\n%s", text)
	}

	// An ask with no default is drawn as it was.
	if text = strings.Join(y.one(t, y.ask(t, linksAsk(), "yardmaster")).Lines(testCatalogue()), "\n"); strings.Contains(text, "no answer by") {
		t.Errorf("an ask with no default says when the yard takes it:\n%s", text)
	}
}

// The soonest and the furthest the yard allows are allowed.
func TestAskDefaultBounds(t *testing.T) {
	// Sequential: the package's fake clock.
	y := defaultYard(t)
	for _, d := range []time.Duration{time.Hour, MaxTimerAhead} {
		if _, err := y.AddAsk(y.ctx, y.bead, y.withDefault(d), "yardmaster"); err != nil {
			t.Errorf("a default in %s was refused: %v", d, err)
		}
	}
	if err := y.SetSetting(y.ctx, AskDefaultMinSetting, "10m", "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.AddAsk(y.ctx, y.bead, y.withDefault(10*time.Minute), "yardmaster"); err != nil {
		t.Errorf("a default in 10m was refused with ask_default_min 10m: %v", err)
	}
}

// The yard answers an ask at its default's time, with the clock the test sets:
// as the yard, marked as taken by default, told to the asker as an answer is,
// read as taken by default and never as a pick of the yard's, and carried to
// the clients with what was taken and when. Next names the earliest default,
// or the earliest timer when that is sooner. The person may change the pick
// while the bead is open, and once it is closed the default stands.
func TestAskDefaultTakenAtItsTime(t *testing.T) {
	// Sequential: the package's fake clock.
	y := defaultYard(t)
	first := y.ask(t, y.withDefault(2*time.Hour), "yardmaster")
	second := linksAsk()
	second.AskDefault = AskDefault{Default: []int{1}, By: y.byIn(90 * time.Minute)}
	taken := y.ask(t, second, "yardmaster")
	later := y.now.Add(3 * time.Hour)
	if _, err := y.AddTimer(y.ctx, NewTimer{Reason: "look", Due: later}, "ada"); err != nil {
		t.Fatal(err)
	}

	y.tick(30 * time.Minute)
	pass := y.fire(t)
	if pass.Fired != 0 || pass.Dropped != 0 || pass.Next == nil || !pass.Next.Equal(askNow.Add(90*time.Minute)) {
		t.Fatalf("before any time: %+v next %v, want nothing done and the earliest default", pass, pass.Next)
	}
	if answeredByTheYard(y.one(t, taken)) {
		t.Fatal("the yard answered before its time")
	}

	y.tick(time.Hour)
	pass = y.fire(t)
	if pass.Fired != 1 || pass.Dropped != 0 || pass.Next == nil || !pass.Next.Equal(askNow.Add(2*time.Hour)) {
		t.Fatalf("at the first time: %+v next %v, want one taken and the next default", pass, pass.Next)
	}
	if rows := y.defaultRows(t); len(rows) != 1 || rows[0].Ask != first {
		t.Fatalf("the index after it: %+v", rows)
	}
	r := y.one(t, taken)
	if r.State != AskAnswered || len(r.Answers) != 1 || r.Current.Note.Author != "yard" ||
		!r.Current.Answer.Default || r.Current.Answer.Option != 1 || r.Current.Answer.Picks != nil || r.Turn() != 1 {
		t.Fatalf("the ask is %v with %+v", r.State, r.Answers)
	}
	text := strings.Join(r.Lines(testCatalogue()), "\n")
	if want := "taken by default at " + Clock(y.now, y.now) + ": 1 (Move them now)"; !strings.Contains(text, want) {
		t.Errorf("the answered ask has no %q:\n%s", want, text)
	}
	for _, not := range []string{"yard picked", "picked 1", "no answer by"} {
		if strings.Contains(text, not) {
			t.Errorf("the answered ask says %q:\n%s", not, text)
		}
	}
	// The asker hears it as it hears an answer, in the sentence the bead names.
	e := lastAnswer(t, y)
	if got := Reason(e, "yardmaster"); got != ReasonAnswered {
		t.Errorf("the asker heard %q, want %q", got, ReasonAnswered)
	}
	if line, _ := e.Data["answer"].(string); line != fmt.Sprintf("%s ask %d %q was taken by default: 1 (Move them now)", y.bead, taken, linksAsk().Question) {
		t.Errorf("the asker is told %q", line)
	}
	if e.Actor != "yard" {
		t.Errorf("the answer's event is the %s's", e.Actor)
	}

	// What a client reads: the ask's default and its time, and whether the
	// answer that stands is the yard's.
	view, err := y.Bead(y.ctx, y.bead, "mckean")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range view.Asks {
		switch a.Ask {
		case taken:
			if !a.ByDefault || a.Option != 1 || len(a.Default) != 1 || a.Default[0] != 1 || a.DefaultAt == nil || !a.DefaultAt.Equal(askNow.Add(90*time.Minute)) {
				t.Errorf("the ask taken by default is %+v", a)
			}
		case first:
			if a.ByDefault || a.State != "open" || len(a.Default) != 1 || a.Default[0] != 2 || a.DefaultAt == nil {
				t.Errorf("the ask that waits is %+v", a)
			}
		}
	}
	queue, err := y.UserAsks(y.ctx, "mckean", "mckean")
	if err != nil {
		t.Fatal(err)
	}
	if len(queue.Decided) != 1 || queue.Decided[0].Ask != taken || !queue.Decided[0].ByDefault || queue.Decided[0].Option != 1 ||
		len(queue.Decided[0].Default) != 1 || queue.Decided[0].DefaultAt == nil {
		t.Errorf("the decided asks are %+v", queue.Decided)
	}

	// The person changes the pick, while the bead is open: it is theirs now.
	y.tick(time.Minute)
	y.answer(t, Answer{Ask: taken, Option: 2}, "mckean")
	r = y.one(t, taken)
	if len(r.Answers) != 2 || r.Current.Answer.Default || r.Current.Answer.Option != 2 || r.Turn() != 2 {
		t.Fatalf("after the change: %+v", r.Answers)
	}
	text = strings.Join(r.Lines(testCatalogue()), "\n")
	if !strings.Contains(text, "mckean picked 2 (was 1 until "+y.now.Local().Format("15:04")+") (After Friday)") || strings.Contains(text, "taken by default") {
		t.Errorf("the changed ask is drawn as:\n%s", text)
	}
	if line, _ := lastAnswer(t, y).Data["answer"].(string); !strings.Contains(line, "mckean changed the pick") ||
		!strings.Contains(line, "was 1 (Move them now), now 2 (After Friday)") {
		t.Errorf("the change reads %q", line)
	}
	if view, err = y.Bead(y.ctx, y.bead, "mckean"); err != nil {
		t.Fatal(err)
	}
	for _, a := range view.Asks {
		if a.Ask == taken && (a.ByDefault || a.Option != 2 || a.PicksBefore != 1) {
			t.Errorf("the changed ask is %+v", a)
		}
	}

	// Once the bead is closed the default stands: a pick is refused, with the
	// bead and why, whether the yard has taken it or the time has not come. An
	// ask with no default takes a pick as it did.
	plain := y.ask(t, linksAsk(), "yardmaster")
	if _, err := y.CloseBead(y.ctx, y.bead, "done", Expect{}, "yardmaster"); err != nil {
		t.Fatal(err)
	}
	for _, seq := range []uint64{taken, first} {
		err := y.AddAnswer(y.ctx, y.bead, Answer{Ask: seq, Option: 1}, "mckean")
		if err == nil || !strings.Contains(err.Error(), "bead "+y.bead+" is closed: the default stands") {
			t.Errorf("a pick on ask %d of a closed bead = %v", seq, err)
		}
	}
	if err := y.AddAnswer(y.ctx, y.bead, Answer{Ask: first, Later: true}, "mckean"); err != nil {
		t.Errorf("putting aside an ask of a closed bead = %v", err)
	}
	if err := y.AddAnswer(y.ctx, y.bead, Answer{Ask: plain, Option: 1}, "mckean"); err != nil {
		t.Errorf("a pick on an ask with no default of a closed bead = %v", err)
	}
	// A person who may not answer is told so, not the state of the bead.
	if err := y.AddAnswer(y.ctx, y.bead, Answer{Ask: first, Option: 1}, "ada"); err == nil || strings.Contains(err.Error(), "closed") {
		t.Errorf("another person's pick on a closed bead = %v", err)
	}

	// The pass takes nothing for the closed bead: its row goes, its ask stays open.
	y.tick(3 * time.Hour)
	pass = y.fire(t)
	// The timer set for three hours fires in the same pass, which is how Fired
	// counts a default too: it is the only one.
	if pass.Fired != 1 || pass.Dropped != 1 || pass.Next != nil {
		t.Fatalf("at the second time: %+v next %v, want the timer fired and the row dropped", pass, pass.Next)
	}
	if r := y.one(t, first); r.State != AskAside || answeredByTheYard(r) {
		t.Errorf("the ask of a closed bead is %v: %+v", r.State, r.Answers)
	}
	if rows := y.defaultRows(t); len(rows) != 0 {
		t.Errorf("the index still holds %+v", rows)
	}
}

// Next is the earlier of the next timer and the next default.
func TestAskDefaultNextIsTheEarlierOfTimerAndDefault(t *testing.T) {
	// Sequential: the package's fake clock.
	y := defaultYard(t)
	y.ask(t, y.withDefault(2*time.Hour), "yardmaster")
	timer, err := y.AddTimer(y.ctx, NewTimer{Reason: "look", Due: y.now.Add(time.Hour)}, "ada")
	if err != nil {
		t.Fatal(err)
	}
	if pass := y.fire(t); pass.Next == nil || !pass.Next.Equal(timer.Due) {
		t.Fatalf("next = %v, want the timer's %v", pass.Next, timer.Due)
	}
	y.tick(90 * time.Minute)
	pass := y.fire(t)
	if pass.Fired != 1 || pass.Next == nil || !pass.Next.Equal(askNow.Add(2*time.Hour)) {
		t.Fatalf("after the timer: %+v next %v, want the default's time", pass, pass.Next)
	}
	y.tick(time.Hour)
	if pass = y.fire(t); pass.Fired != 1 || pass.Next != nil {
		t.Fatalf("after the default: %+v next %v, want nothing left", pass, pass.Next)
	}
}

// A row answers nothing where its ask is not open any more (answered, declined
// or taken back), and where the yard takes no defaults: switching it off is the
// operator's word that nothing is decided for a person, and a row that came
// due while it was off is gone, so switching it on again takes nothing. The
// rows go and the asks stay as they were.
func TestAskDefaultDropsWhatAnswersNothing(t *testing.T) {
	// Sequential: the package's fake clock.
	y := defaultYard(t)
	answered := y.ask(t, y.withDefault(time.Hour), "yardmaster")
	declined := y.ask(t, y.withDefault(time.Hour), "yardmaster")
	takenBack := y.ask(t, y.withDefault(time.Hour), "yardmaster")
	open := y.ask(t, y.withDefault(time.Hour), "yardmaster")
	y.answer(t, Answer{Ask: answered, Option: 1}, "mckean")
	y.answer(t, Answer{Ask: declined, Decline: true, Words: "not mine"}, "mckean")
	if err := y.TakeBackAsk(y.ctx, y.bead, takenBack, "asked again", "yardmaster"); err != nil {
		t.Fatal(err)
	}
	if err := y.SetSetting(y.ctx, AskDefaultsSetting, "off", "mckean"); err != nil {
		t.Fatal(err)
	}
	y.tick(time.Hour)
	if pass := y.fire(t); pass.Fired != 0 || pass.Dropped != 4 || pass.Next != nil {
		t.Fatalf("with the setting off: %+v next %v, want four dropped", pass, pass.Next)
	}
	if rows := y.defaultRows(t); len(rows) != 0 {
		t.Fatalf("the index still holds %+v", rows)
	}
	if err := y.SetSetting(y.ctx, AskDefaultsSetting, "on", "mckean"); err != nil {
		t.Fatal(err)
	}
	y.tick(time.Hour)
	if pass := y.fire(t); pass.Fired != 0 || pass.Dropped != 0 {
		t.Fatalf("with it on again: %+v", pass)
	}
	for seq, state := range map[uint64]AskState{answered: AskAnswered, declined: AskDeclined, takenBack: AskTakenBack, open: AskOpen} {
		if r := y.one(t, seq); r.State != state || answeredByTheYard(r) {
			t.Errorf("ask %d is %v, answers %+v: want %v and none the yard's", seq, r.State, r.Answers, state)
		}
	}

	// The same rows, with the setting on, answer the ask that is open and
	// drop the ones that are not.
	y2 := defaultYard(t)
	a := y2.ask(t, y2.withDefault(time.Hour), "yardmaster")
	b := y2.ask(t, y2.withDefault(time.Hour), "yardmaster")
	y2.answer(t, Answer{Ask: a, Option: 1}, "mckean")
	y2.tick(time.Hour)
	if pass := y2.fire(t); pass.Fired != 1 || pass.Dropped != 1 {
		t.Fatalf("with the setting on: %+v, want one taken and one dropped", pass)
	}
	if ra, rb := y2.one(t, a), y2.one(t, b); answeredByTheYard(ra) || !answeredByTheYard(rb) || ra.Current.Answer.Option != 1 || rb.Current.Answer.Option != 2 {
		t.Errorf("the answers: %+v and %+v", ra.Answers, rb.Answers)
	}
}

// A row that fails stays for the next pass and holds up no other: the pass
// answers the rest and then says what failed. The ask here names an option it
// has not, which nothing writes, so it is written over.
func TestAskDefaultFailureHoldsUpNoOther(t *testing.T) {
	// Sequential: the package's fake clock.
	y := defaultYard(t)
	bad := y.ask(t, y.withDefault(time.Hour), "yardmaster")
	good := y.ask(t, y.withDefault(2*time.Hour), "yardmaster")
	bead, err := y.GetBead(y.ctx, y.bead)
	if err != nil {
		t.Fatal(err)
	}
	if err := y.write(func(w *wtx) error {
		key := join(bead.UUID, seqKey(bad))
		var n Note
		if ok, err := get(w.Tx, bNotes, key, &n); err != nil || !ok {
			return fmt.Errorf("no note %d: %v", bad, err)
		}
		ask, err := ParseAsk(n)
		if err != nil {
			return err
		}
		ask.Default = []int{9}
		text, err := json.Marshal(ask)
		if err != nil {
			return err
		}
		n.Text = string(text)
		return put(w.Tx, bNotes, key, n)
	}); err != nil {
		t.Fatal(err)
	}
	y.tick(3 * time.Hour)
	if _, err := y.FireTimers(y.ctx, y.now); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("ask %d on bead", bad)) || !strings.Contains(err.Error(), "has options 1..3") {
		t.Fatalf("the pass = %v, want the failure of ask %d", err, bad)
	}
	if r := y.one(t, good); r.State != AskAnswered || !r.Current.Answer.Default {
		t.Errorf("the ask behind the failing one is %v: %+v", r.State, r.Answers)
	}
	if r := y.one(t, bad); r.State != AskOpen || answeredByTheYard(r) {
		t.Errorf("the failing ask is %v: %+v", r.State, r.Answers)
	}
	if rows := y.defaultRows(t); len(rows) != 1 || rows[0].Ask != bad {
		t.Errorf("the index holds %+v, want the failing row alone", rows)
	}
}

// An ask put aside when its time comes is answered by default: the aside does
// not hold work.
func TestAskDefaultTakesAnAskPutAside(t *testing.T) {
	// Sequential: the package's fake clock.
	y := defaultYard(t)
	seq := y.ask(t, y.withDefault(2*time.Hour), "yardmaster")
	y.answer(t, Answer{Ask: seq, Later: true}, "mckean")
	y.tick(2 * time.Hour)
	if pass := y.fire(t); pass.Fired != 1 {
		t.Fatalf("the pass: %+v", pass)
	}
	r := y.one(t, seq)
	if r.State != AskAnswered || !r.Current.Answer.Default || len(r.Answers) != 2 || r.Turn() != 2 {
		t.Fatalf("the ask put aside is %v: %+v", r.State, r.Answers)
	}
}

// An ask that takes several picks is taken with all of them.
func TestAskDefaultTakesSeveralPicks(t *testing.T) {
	// Sequential: the package's fake clock.
	y := defaultYard(t)
	sev := severalAsk()
	sev.AskDefault = AskDefault{Default: []int{3, 1}, By: y.byIn(time.Hour)}
	seq := y.ask(t, sev, "yardmaster")
	y.tick(time.Hour)
	if pass := y.fire(t); pass.Fired != 1 {
		t.Fatalf("the pass: %+v", pass)
	}
	r := y.one(t, seq)
	if a := r.Current.Answer; !a.Default || a.Option != 1 || len(a.Picks) != 2 || a.Picks[0] != 1 || a.Picks[1] != 3 {
		t.Fatalf("the answer is %+v", a)
	}
	if text := strings.Join(r.Lines(testCatalogue()), "\n"); !strings.Contains(text, "taken by default at "+Clock(y.now, y.now)+": 1, 3 (The race in the queue; The slow test)") {
		t.Errorf("the several default is drawn as:\n%s", text)
	}
	if line, _ := lastAnswer(t, y).Data["answer"].(string); !strings.Contains(line, "was taken by default: 1, 3 (The race in the queue; The slow test)") {
		t.Errorf("the asker is told %q", line)
	}
}

// Exactly one write wins where the time meets a person's answer, in either
// order, and neither is recorded under the other's name or over the other.
func TestAskDefaultMeetsAPersonsAnswer(t *testing.T) {
	// Sequential: the package's fake clock.
	t.Run("the person first", func(t *testing.T) {
		y := defaultYard(t)
		seq := y.ask(t, y.withDefault(time.Hour), "yardmaster")
		y.tick(time.Hour)
		rows := y.defaultRows(t)
		// The pass has read the ask open, and a person answers before it writes:
		// its write is refused, the answer stands as the person's alone.
		id, open, err := y.openDefault(rows[0])
		if err != nil || open == nil {
			t.Fatalf("the pass reads the ask: %v, %v", open, err)
		}
		y.answer(t, Answer{Ask: seq, Option: 1}, "mckean")
		if took, err := y.answerDefault(yardTakes(y.ctx), id, open); took || err != nil {
			t.Fatalf("the default over a person's answer = %v, %v, want it dropped", took, err)
		}
		r := y.one(t, seq)
		if len(r.Answers) != 1 || r.Current.Note.Author != "mckean" || r.Current.Answer.Default || r.Current.Answer.Option != 1 {
			t.Fatalf("what stands: %+v", r.Answers)
		}
		// The refusal is the guard's: a stale turn is ErrConflict through any door.
		expect, err := expectTurn(open.Turn())
		if err != nil {
			t.Fatal(err)
		}
		err = y.addAnswer(yardTakes(y.ctx), y.bead, Answer{Ask: seq, Picks: []int{2}}, "yard", expect, false)
		if !errors.Is(err, ErrConflict) {
			t.Fatalf("the default over a person's answer = %v, want ErrConflict", err)
		}
		// And the pass, finding the ask answered, takes nothing and drops the row.
		if pass := y.fire(t); pass.Fired != 0 || pass.Dropped != 1 {
			t.Fatalf("the pass: %+v", pass)
		}
		if r := y.one(t, seq); len(r.Answers) != 1 || r.Current.Answer.Option != 1 {
			t.Fatalf("what stands after the pass: %+v", r.Answers)
		}
	})
	t.Run("the default first", func(t *testing.T) {
		y := defaultYard(t)
		seq := y.ask(t, y.withDefault(time.Hour), "yardmaster")
		read, err := y.GetBead(y.ctx, y.bead)
		if err != nil {
			t.Fatal(err)
		}
		turn := y.one(t, seq).Turn()
		y.tick(time.Hour)
		if pass := y.fire(t); pass.Fired != 1 {
			t.Fatalf("the pass: %+v", pass)
		}
		// A person's answer drawn from the card they read before: by its turn,
		// and by the bead's revision (the web's).
		err = y.AnswerAskExpected(y.ctx, y.bead, seq, turn, 1, "", "mckean", false, 0, nil)
		if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "read it again") {
			t.Errorf("the pick drawn at turn %d = %v, want ErrConflict", turn, err)
		}
		err = y.AddAnswerExpected(y.ctx, y.bead, Answer{Ask: seq, Option: 1}, "mckean", read.Revision)
		if !errors.Is(err, ErrConflict) {
			t.Errorf("the pick drawn at revision %s = %v, want ErrConflict", read.Revision, err)
		}
		r := y.one(t, seq)
		if len(r.Answers) != 1 || r.Current.Note.Author != "yard" || !r.Current.Answer.Default || r.Current.Answer.Option != 2 {
			t.Fatalf("what stands: %+v", r.Answers)
		}
		// Read again, the card shows it taken by default, and a pick drawn
		// from that read changes it.
		if err := y.AnswerAskExpected(y.ctx, y.bead, seq, r.Turn(), 1, "", "mckean", false, 0, nil); err != nil {
			t.Fatalf("the pick drawn from the card read again = %v", err)
		}
		if r := y.one(t, seq); len(r.Answers) != 2 || r.Current.Answer.Default || r.Current.Answer.Option != 1 {
			t.Fatalf("after the change: %+v", r.Answers)
		}
	})
	t.Run("the bead closes before the default write", func(t *testing.T) {
		y := defaultYard(t)
		seq := y.ask(t, y.withDefault(time.Hour), "yardmaster")
		rows := y.defaultRows(t)
		id, open, err := y.openDefault(rows[0])
		if err != nil || open == nil {
			t.Fatalf("the pass reads the ask: %v, %v", open, err)
		}
		if _, err := y.CloseBead(y.ctx, y.bead, "done", Expect{}, "yardmaster"); err != nil {
			t.Fatal(err)
		}
		if took, err := y.answerDefault(yardTakes(y.ctx), id, open); took || err != nil {
			t.Fatalf("the default over a closed bead = %v, %v, want it dropped", took, err)
		}
		if r := y.one(t, seq); len(r.Answers) != 0 || r.State != AskOpen {
			t.Fatalf("the closed bead received a default: %v, %+v", r.State, r.Answers)
		}
	})
}

// Only the yard writes a default: no caller sets the mark, whether by the
// socket's answer, a guarded one or the shape every answer meets, and the yard's
// own answer is no one's pick before the pass stamps it.
func TestAnswerShapeRefusesADefault(t *testing.T) {
	// Sequential: the package's fake clock.
	y := defaultYard(t)
	seq := y.ask(t, y.withDefault(time.Hour), "yardmaster")
	for _, ans := range []Answer{{Ask: seq, Option: 1, Default: true}, {Ask: seq, Picks: []int{1, 2}, Default: true}, {Ask: seq, Words: "x", Default: true}} {
		err := y.AddAnswer(y.ctx, y.bead, ans, "mckean")
		if err == nil || !strings.Contains(err.Error(), "taken by the yard alone") {
			t.Errorf("AddAnswer(%+v) = %v", ans, err)
		}
	}
	if err := answerShape(y.bead, &Answer{Ask: seq, Option: 1, Default: true}); err == nil || !strings.Contains(err.Error(), "taken by the yard alone") {
		t.Errorf("answerShape = %v", err)
	}
	if r := y.one(t, seq); len(r.Answers) != 0 {
		t.Errorf("a refused answer was recorded: %+v", r.Answers)
	}
	// A context of the yard's makes the mark and no other does.
	if got := yardStamp(y.ctx, Answer{Ask: seq, Option: 1}); got.Default {
		t.Error("an answer from a caller was stamped as a default")
	}
	if got := yardStamp(yardTakes(y.ctx), Answer{Ask: seq, Option: 1}); !got.Default {
		t.Error("the yard's own answer was not stamped")
	}
}

// An ask with a default is told to nobody: it queues no push to a person's
// source and no intent for their phones, and a copy by reach goes to no yard. The
// same ask without one is told as it was.
func TestAskDefaultIsToldToNobody(t *testing.T) {
	// Sequential: the package's fake clock.
	y := defaultYard(t)
	if _, err := y.AddDevice(y.ctx, "mckean", "phone", "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.PutSource(y.ctx, "pushover.yaml", pushoverSource, "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.SetUser(y.ctx, "mckean", map[string]string{UserNotify: "pushover", UserEnvFile: "/home/mckean/mckean.env"}, "mckean"); err != nil {
		t.Fatal(err)
	}
	told := func() (pushes, foot int) {
		t.Helper()
		ps, err := y.Pushes(y.ctx)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := y.FootDue(y.ctx)
		if err != nil {
			t.Fatal(err)
		}
		return len(ps), len(rows)
	}
	y.ask(t, y.withDefault(time.Hour), "yardmaster")
	if pushes, foot := told(); pushes != 0 || foot != 0 {
		t.Fatalf("an ask with a default was told: %d pushes, %d phone intents", pushes, foot)
	}
	y.ask(t, linksAsk(), "yardmaster")
	if pushes, foot := told(); pushes != 1 || foot != 1 {
		t.Fatalf("an ask with no default was told %d pushes and %d phone intents, want one each", pushes, foot)
	}
}

// pushoverSource is a source a user is told through, as the push tests' is.
const pushoverSource = `name: pushover
base: https://api.pushover.net/1
credential: { env: PUSHOVER_TOKEN }
calls:
  message:
    kind: update
    params: { user: { type: string }, text: { type: string, max: 1024 } }
    request: { method: POST, path: /messages.json, body: { token: "{credential}", user: "{user}", message: "{text}" } }
notify: { call: message, address: { param: user, env: PUSHOVER_USER }, text: text }
`
