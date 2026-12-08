package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/web"
)

// An ask that names a default and a time (store.AskDefault) is drawn four ways
// on the web: an open card says the option and the time above its answer row,
// a card the yard took by default says when and offers Change, Decide's list
// stands the open ones and the taken ones in two quiet groups under the waits,
// and neither counts in "N wait for you". These tests use a yard that takes
// defaults and acts as jo. A default is made due by running the daemon's pass
// at a time after it (FireTimers), so none of them sleeps.

// defaultTag is the mark of the default option on its row, which follows the
// recommendation's.
const defaultTag = `<span class="wv-opt__tag wv-opt__tag--default">default</span>`

// withDefaultTag is the row pickRow gives, with the default's mark in its label.
func withDefaultTag(row string) string {
	return strings.Replace(row, "</label>", defaultTag+"</label>", 1)
}

// defaultYard is a yard acting as jo that takes defaults, with a bead whose ask
// to jo names its second option as the default, due in two hours. It answers
// the fixture and its server, the bead, the ask's seq and the time.
func defaultYard(t *testing.T, ask store.Ask) (*fixture, *web.Server, *store.Bead, uint64, time.Time) {
	t.Helper()
	f, srv := talkFixture(t, "jo")
	ctx := context.Background()
	must(t, func() error { _, err := f.st.AddUser(ctx, "jo", "jo"); return err }())
	must(t, f.st.PutDepot(ctx, store.Depot{Name: "home", Base: "origin/main"}, "jo"))
	must(t, f.st.SetSetting(ctx, store.AskDefaultsSetting, "on", "jo"))
	b, seq, by := defaultBead(t, f, "a door", ask, 2*time.Hour)
	return f, srv, b, seq, by
}

// defaultBead is one more bead of a yard that takes defaults, with ask put to
// jo, naming its second option unless it names its own, due in the span in.
func defaultBead(t *testing.T, f *fixture, title string, ask store.Ask, in time.Duration) (*store.Bead, uint64, time.Time) {
	t.Helper()
	ctx := context.Background()
	b, err := f.st.CreateBead(ctx, store.NewBead{Title: title, Stage: "new", Depot: "home"}, "jo")
	must(t, err)
	by := time.Now().Add(in).UTC().Truncate(time.Second)
	ask.To = "jo"
	if ask.AskDefault.Default == nil {
		ask.AskDefault.Default = []int{2}
	}
	ask.AskDefault.By = &by
	seq, err := f.st.AddAsk(ctx, b.ID, ask, "yardmaster")
	must(t, err)
	return b, seq, by
}

// fireAt runs the daemon's pass at at, which takes every default due by then.
func fireAt(t *testing.T, f *fixture, at time.Time, want int) {
	t.Helper()
	pass, err := f.own.FireTimers(context.Background(), at)
	must(t, err)
	if pass.Fired != want {
		t.Fatalf("the pass took %d defaults at %v, want %d: %+v", pass.Fired, at, want, pass)
	}
}

// answeredAt is when the bead's last answer was written.
func answeredAt(t *testing.T, f *fixture, bead string) time.Time {
	t.Helper()
	notes, err := f.st.Notes(context.Background(), bead)
	must(t, err)
	for i := len(notes) - 1; i >= 0; i-- {
		if notes[i].Kind == store.NoteAnswer {
			return notes[i].At
		}
	}
	t.Fatalf("bead %s has no answer", bead)
	return time.Time{}
}

// An open card says what the yard takes and when, above its answer row, and
// marks the default option on its row; the pre-selection stays the recommended
// option, and the bead is no wait for the person.
func TestCardSaysItsDefault(t *testing.T) {
	t.Parallel()
	several := store.Ask{Question: "Which of the findings get fixed?", Several: true, Context: []string{"the review found three."},
		Options:     []store.AskOption{{Label: "The race", Consequence: "fixed here"}, {Label: "The stale comment", Consequence: "left"}, {Label: "The slow test", Consequence: "fixed here"}},
		Recommended: []int{1, 3}, Why: "both sit in the code this change touches", AskDefault: store.AskDefault{Default: []int{1, 3}}}
	for _, c := range []struct {
		name string
		ask  store.Ask
		line string
		tags int
	}{
		{"one pick", pickAsk(), "takes 2 · After Friday", 1},
		{"several", several, "takes 1, 3 · The race; The slow test", 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f, _, b, seq, by := defaultYard(t, c.ask)
			body := f.get("/beads/" + b.ID).body
			card := oneCard(t, body)
			line := `<p class="wv-ask__default">No answer by ` + store.Clock(by, time.Now()) + `: ` + c.line + `</p>`
			at := strings.Index(card, line)
			if at < 0 {
				t.Fatalf("the card says no default line %q:\n%s", line, card)
			}
			// It stands under the options and above the answer row.
			if at < strings.Index(card, `</ol>`) || at > strings.Index(card, `<div class="wv-ask__row`) {
				t.Errorf("the default line is not between the options and the answer row:\n%s", card)
			}
			for _, not := range []string{"Taken by default", ">Change<"} {
				if strings.Contains(card, not) {
					t.Errorf("an open card says %q:\n%s", not, card)
				}
			}
			if n := strings.Count(card, defaultTag); n != c.tags {
				t.Errorf("the card marks %d rows as the default, want %d:\n%s", n, c.tags, card)
			}
			// The yard's pick is not the person's: the recommended options stay
			// the ones chosen.
			if c.ask.Several {
				if !strings.Contains(card, answerButton("Answer: 1, 3")) {
					t.Errorf("the recommended options are not the ones ticked:\n%s", card)
				}
			} else {
				if !strings.Contains(card, withDefaultTag(pickRow(b.ID, seq, 2, "After Friday", "keep the old source until the release is out", "", false))) {
					t.Errorf("the default row is not marked as such, or is chosen:\n%s", card)
				}
				if !strings.Contains(card, answerButton("Answer: 1 · Move them now")) {
					t.Errorf("the recommended option is not the one chosen:\n%s", card)
				}
			}
			// An ask the yard takes if nobody does is no wait: the bead's page
			// does not say it waits for jo.
			if strings.Contains(squash(body), `>waits for you<`) {
				t.Errorf("the page says the bead waits for jo, which an ask with a default does not:\n%s", body)
			}
		})
	}
}

// A card the yard took by default says when and what, offers Change with the
// options as they were and the standing pick chosen, and a newer pick through
// the same form records the person's own and takes the mark away.
func TestCardTakenByDefaultChange(t *testing.T) {
	t.Parallel()
	f, _, b, seq, by := defaultYard(t, pickAsk())
	fireAt(t, f, by.Add(time.Minute), 1)
	taken := answeredAt(t, f, b.ID)

	r := f.get("/beads/" + b.ID)
	card := oneCard(t, r.body)
	id := strconv.FormatUint(seq, 10)
	for _, want := range []string{
		`<span>yardmaster asked you</span>`,
		// The time is the answer's, not the one the ask named, which is hours later.
		`<p class="wv-ask__default">Taken by default at ` + store.Clock(taken, time.Now()) + `: 2 · After Friday</p>`,
		`<details class="wv-ask__change" id="change-` + b.ID + `-` + id + `" hx-preserve="true"><summary class="wv-btn">Change</summary>`,
		// The options as they were: the standing pick chosen, and not the
		// recommended one, and the default's mark where it was.
		`value="1" data-answer="Answer: 1 · Move them now"><label class="wv-opt wv-opt--rec"`,
		`value="2" data-answer="Answer: 2 · After Friday" checked><label class="wv-opt"`,
		defaultTag,
		answerButton("Answer: 2 · After Friday"),
		`name="words" placeholder="Words with the pick"`,
	} {
		if !strings.Contains(card, want) {
			t.Errorf("the taken card lacks %q:\n%s", want, card)
		}
	}
	for _, not := range []string{"No answer by", "Send as a note", "Put aside", "Decline", "The bead is closed"} {
		if strings.Contains(card, not) {
			t.Errorf("the taken card has %q:\n%s", not, card)
		}
	}
	// Enter in its words field presses a button that is disabled: the card has
	// no button for words alone, and the answer is the person's to press.
	form := answerForm(t, r.body)
	if enter := defaultButton(form); enter == nil {
		t.Error("the taken card's form has no default button")
	} else if _, off := enter["disabled"]; !off {
		t.Errorf("Enter in the words field presses %v, which would answer", enter)
	}
	// The page's JSON names the asks the yard took.
	var page struct {
		Taken []struct {
			Ask       uint64 `json:"ask"`
			ByDefault bool   `json:"by_default"`
			Option    int    `json:"option"`
		} `json:"taken_by_default"`
	}
	must(t, json.Unmarshal([]byte(f.get("/beads/"+b.ID, "Accept", "application/json").body), &page))
	if len(page.Taken) != 1 || page.Taken[0].Ask != seq || !page.Taken[0].ByDefault || page.Taken[0].Option != 2 {
		t.Errorf("the page's taken_by_default is %+v", page.Taken)
	}
	// The card's own address draws it as well.
	if own := oneCard(t, f.get("/beads/"+b.ID+"/asks/"+id).body); !strings.Contains(own, `>Change</summary>`) {
		t.Errorf("the card's own address offers no Change:\n%s", own)
	}

	// Change: the person picks 1, with words. The yard records a newer pick as
	// jo's own, and the ask is no longer taken by default.
	posted := formPosted(t, form, map[string][]string{"words": {"after all, now"}}, "1", nil)
	if got := f.postForm("/beads/"+b.ID, posted, "Origin", f.ts.URL); got.status != http.StatusSeeOther {
		t.Fatalf("the change: status %d, want 303:\n%s", got.status, got.body)
	}
	v, err := f.st.Bead(context.Background(), b.ID, "jo")
	must(t, err)
	if a := v.Asks[0]; a.State != "answered" || a.Option != 1 || a.ByDefault || a.PicksBefore != 1 || a.Words != "after all, now" {
		t.Errorf("after the change the ask is %+v, want answered with 1 and its words, one pick before it, and not by default", a)
	}
	after := f.get("/beads/" + b.ID).body
	if strings.Contains(after, "Taken by default") || strings.Contains(after, "wv-ask__change") {
		t.Errorf("the page still says the ask was taken by default:\n%s", after)
	}
	if rows := listRowsOf(t, f, "/", "Taken by default"); len(rows) != 0 {
		t.Errorf("the list still stands the changed ask among those taken by default: %+v", rows)
	}
}

// On a closed bead there is no Change: the card says the default stands and
// draws no form, and a post that makes a pick anyway is refused, with the ask
// as it was.
func TestCardTakenByDefaultClosedBead(t *testing.T) {
	t.Parallel()
	f, _, b, seq, by := defaultYard(t, pickAsk())
	fireAt(t, f, by.Add(time.Minute), 1)
	posted := formPosted(t, answerForm(t, f.get("/beads/"+b.ID).body), nil, "1", nil)
	ctx := context.Background()
	_, err := f.st.CloseBead(ctx, b.ID, "done", store.Expect{}, "jo")
	must(t, err)

	card := oneCard(t, f.get("/beads/"+b.ID).body)
	if !strings.Contains(card, `<p class="wv-ask__default">Taken by default at `) || !strings.Contains(card, `: 2 · After Friday</p>`) ||
		!strings.Contains(card, `<p class="wv-ask__text">The bead is closed, so the default stands.</p>`) {
		t.Errorf("the closed bead's card does not say the default stands:\n%s", card)
	}
	for _, not := range []string{"<form", "<details", ">Change<", `type="radio"`, "<button"} {
		if strings.Contains(card, not) {
			t.Errorf("the closed bead's card has %q:\n%s", not, card)
		}
	}
	// A page that was open before the bead closed still posts, at the bead's
	// revision as it stands now; the yard says no.
	cur, err := f.st.GetBead(ctx, b.ID)
	must(t, err)
	posted.Set("rev", cur.Revision)
	got := f.postForm("/beads/"+b.ID, posted, "Origin", f.ts.URL)
	if got.status != http.StatusOK || !strings.Contains(got.body, "is closed: the default stands") {
		t.Errorf("the pick on a closed bead: status %d, want 200 with the refusal:\n%s", got.status, got.body)
	}
	v, err := f.st.Bead(ctx, b.ID, "jo")
	must(t, err)
	if a := v.Asks[0]; a.Ask != seq || a.Option != 2 || !a.ByDefault {
		t.Errorf("the refused pick changed the ask to %+v", a)
	}
}

// A card drawn before the yard took the default and answered after it is
// refused as stale and read again, which shows the ask taken by default:
// neither answer is written over the other.
func TestOpenCardAnsweredAfterTheDefault(t *testing.T) {
	t.Parallel()
	f, _, b, _, by := defaultYard(t, pickAsk())
	posted := formPosted(t, answerForm(t, f.get("/beads/"+b.ID).body), nil, "1", nil)
	fireAt(t, f, by.Add(time.Minute), 1)

	got := f.postForm("/beads/"+b.ID, posted, "Origin", f.ts.URL)
	if got.status != http.StatusOK || !strings.Contains(got.body, "read it again") {
		t.Fatalf("the stale answer: status %d, want 200 with the refusal:\n%s", got.status, got.body)
	}
	if !strings.Contains(oneCard(t, got.body), `<p class="wv-ask__default">Taken by default at `) {
		t.Errorf("the page read again does not show the ask taken by default:\n%s", got.body)
	}
	v, err := f.st.Bead(context.Background(), b.ID, "jo")
	must(t, err)
	if a := v.Asks[0]; a.Option != 2 || !a.ByDefault || a.PicksBefore != 0 {
		t.Errorf("the stale answer changed the ask to %+v", a)
	}
}

// Decide's list stands the asks that name a default in two groups under the
// waits, in that order: the open ones, the soonest first, each row naming its
// time, and the ones the yard took in the last days. Neither is counted among
// what waits for the person, and the line's JSON carries them in two lists of
// their own and not among the waits.
func TestDecideListDefaultGroups(t *testing.T) {
	t.Parallel()
	f, srv, soon, _, soonBy := defaultYard(t, pickAsk())
	ctx := context.Background()
	// A plain ask, which waits; two defaults due first, one of which the person
	// changes, so that it stands in no group; and one due last.
	plain, err := f.st.CreateBead(ctx, store.NewBead{Title: "a plain one", Stage: "new", Depot: "home"}, "jo")
	must(t, err)
	plainAsk := pickAsk()
	plainAsk.To = "jo"
	_, err = f.st.AddAsk(ctx, plain.ID, plainAsk, "yardmaster")
	must(t, err)
	took, _, tookBy := defaultBead(t, f, "taken", pickAsk(), 70*time.Minute)
	changed, changedSeq, _ := defaultBead(t, f, "changed", pickAsk(), 80*time.Minute)
	memory, err := f.st.Remember(ctx, store.NewMemory{Title: "a memory", Scope: "all"}, "jo")
	must(t, err)
	memoryBy := time.Now().Add(150 * time.Minute).UTC().Truncate(time.Second)
	memoryAsk := pickAsk()
	memoryAsk.To = "jo"
	memoryAsk.AskDefault = store.AskDefault{Default: []int{2}, By: &memoryBy}
	_, err = f.st.AddAsk(ctx, memory.ID, memoryAsk, "yardmaster")
	must(t, err)
	later := store.Ask{Question: "Which name?", Context: []string{"both read well."}, Options: []store.AskOption{{Label: "keep", Consequence: "as the other flags"}, {Label: "retain", Consequence: "as the docs"}},
		AskDefault: store.AskDefault{Default: []int{1}}}
	laterBead, _, laterBy := defaultBead(t, f, "later", later, 3*time.Hour)
	fireAt(t, f, tookBy.Add(30*time.Minute), 2)
	must(t, f.st.AddAnswer(ctx, changed.ID, store.Answer{Ask: changedSeq, Option: 1}, "jo"))

	body := f.get("/").body
	secs := listSections(t, body)
	var titles []string
	for _, sec := range secs {
		titles = append(titles, sec.title)
	}
	if want := []string{"Waits for you", "Will take their default", "Taken by default", "Depots"}; !slices.Equal(titles, want) {
		t.Fatalf("the list's sections are %q, want %q", titles, want)
	}
	// What waits is the plain ask alone, and so is the count.
	if waits := section2(t, secs, "Waits for you"); len(waits.rows) != 1 || waits.rows[0].href != "/beads/"+plain.ID {
		t.Errorf("what waits is %+v, want the plain ask alone", waits.rows)
	}
	if s := answerSection(t, body); !strings.Contains(s, `<h1 class="wv-answer">1 waits for you</h1>`) {
		t.Errorf("the answer counts more than the plain ask: %s", s)
	}
	// The open defaults, the soonest first, each row naming its time and
	// standing quiet, with no dot. A default on a journal or memory is listed
	// too, even though those beads are not in the yard's work-bead snapshot.
	open := section2(t, secs, "Will take their default")
	if open.count != "3" || len(open.rows) != 3 {
		t.Fatalf("the open group is %+v, want the three not yet taken", open)
	}
	for i, want := range []struct {
		bead  string
		title string
		by    time.Time
		line  string
		name  string
	}{
		{soon.ID, "a door", soonBy, "takes 2 · After Friday", "Move the links now?"},
		{memory.ID, "a memory", memoryBy, "takes 2 · After Friday", "Move the links now?"},
		{laterBead.ID, "later", laterBy, "takes 1 · keep", "Which name?"},
	} {
		row := open.rows[i]
		if row.href != "/beads/"+want.bead || row.name != want.name || row.end != store.Clock(want.by, time.Now()) || row.dot != "" ||
			len(row.lines) != 2 || row.lines[0] != want.bead+" · "+want.title || row.lines[1] != want.line {
			t.Errorf("the open group's row %d is %+v, want bead %s, %q, %q, ending %s", i, row, want.bead, want.name, want.line, store.Clock(want.by, time.Now()))
		}
	}
	// The taken one, with how long ago, and the changed one not among them.
	tk := section2(t, secs, "Taken by default")
	if tk.count != "1" || len(tk.rows) != 1 || tk.rows[0].href != "/beads/"+took.ID || tk.rows[0].name != "Move the links now?" ||
		tk.rows[0].lines[1] != "took 2 · After Friday" || tk.rows[0].dot != "" {
		t.Errorf("the taken group is %+v, want the one the yard took", tk)
	}

	// The line's JSON carries the two lists, and the waits hold the plain ask.
	var l struct {
		Waits      []struct{ Bead string } `json:"waits"`
		Defaulting []web.DefaultAsk        `json:"defaulting"`
		Defaulted  []web.DefaultAsk        `json:"defaulted"`
	}
	must(t, json.Unmarshal([]byte(f.get("/line", "Accept", "application/json").body), &l))
	if len(l.Waits) != 1 || l.Waits[0].Bead != plain.ID {
		t.Errorf("the waits are %+v, want the plain ask alone", l.Waits)
	}
	if len(l.Defaulting) != 3 || l.Defaulting[0].Bead != soon.ID || !l.Defaulting[0].At.Equal(soonBy) ||
		l.Defaulting[1].Bead != memory.ID || !l.Defaulting[1].At.Equal(memoryBy) ||
		l.Defaulting[2].Bead != laterBead.ID || l.Defaulting[2].Asker != "yardmaster" ||
		!slices.Equal(l.Defaulting[2].Picks, []int{1}) || !slices.Equal(l.Defaulting[2].Labels, []string{"keep"}) {
		t.Errorf("defaulting is %+v, want the three open ones, the soonest first", l.Defaulting)
	}
	if len(l.Defaulted) != 1 || l.Defaulted[0].Bead != took.ID || !slices.Equal(l.Defaulted[0].Picks, []int{2}) || !slices.Equal(l.Defaulted[0].Labels, []string{"After Friday"}) {
		t.Errorf("defaulted is %+v, want the taken one", l.Defaulted)
	}

	// The window: the walk reads the clock it is given, so five days on the
	// ask taken now is no longer one of the last days'.
	q, err := f.st.UserAsks(ctx, "jo", "jo")
	must(t, err)
	var byDefault []store.DecidedAsk
	for _, d := range q.Decided {
		if d.ByDefault {
			byDefault = append(byDefault, d)
		}
	}
	if len(byDefault) != 1 {
		t.Fatalf("the queue has %d decided asks taken by default, want one", len(byDefault))
	}
	if got, err := srv.DefaultedAsks(ctx, byDefault, time.Now()); err != nil || len(got) != 1 {
		t.Errorf("the ask taken now is %+v (%v), want it listed", got, err)
	}
	if got, err := srv.DefaultedAsks(ctx, byDefault, time.Now().AddDate(0, 0, 5)); err != nil || len(got) != 0 {
		t.Errorf("five days on it is %+v (%v), want none: the group is the last days", got, err)
	}
}
