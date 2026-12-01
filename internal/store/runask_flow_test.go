package store

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func flowSetAsk(name, text string) Ask {
	return Ask{Question: "Set the flow?", To: "mckean", Context: []string{"the line changes"},
		Run: &AskRun{Argv: []string{"flow", "set", name}, Flow: text}}
}

// A flow set card carries the whole flow, approves a reorder-only
// change as code, and is stale where the flow moved since the ask,
// running nothing.
func TestRunAskFlowSetCarriesTheWholeFlow(t *testing.T) {
	t.Parallel()
	y := listYard(t)
	f, err := ParseFlow("in -> work\nwork -> done\ndone terminal\n")
	if err != nil {
		t.Fatal(err)
	}
	f.Name = "code"
	if _, err := y.PutFlow(y.ctx, *f, "mckean"); err != nil {
		t.Fatal(err)
	}
	seq := y.ask(t, flowSetAsk("code", `{"stages":["work","in","done"],"transitions":{"in":["work"],"work":["done"]},"terminal":["done"]}`), "yardmaster")
	r := y.asked(t, seq)
	if len(r.Ask.Weight) != 1 || r.Ask.Weight[0].Class != WeightCode || !StrongWeight(r.Ask.Weight) {
		t.Fatalf("weight = %+v, want one code line, which is strong, for a reorder alone", r.Ask.Weight)
	}
	strongHas(t, r.Ask.Run.Does,
		"changes the flow code whole",
		"No depot or type points at it: a pointer (yardr depot flow) or a pin is what makes a bead follow it.",
		"Its stages stand in the order in, work, done now; on approval they stand work, in, done.",
		"No stage is added or removed: the order changes",
		"The flow that stands, whole:", "in -> work", "work -> done",
		"On approval the flow stands as the lines below write it, whole:", "work -> done", "in -> work")
	if !strings.Contains(r.Ask.Run.Back, "yardr flow set code") || r.Ask.Run.BackBy != "only the operator" {
		t.Errorf("taken back by %q (%s)", r.Ask.Run.Back, r.Ask.Run.BackBy)
	}
	if _, err := y.ApproveAsk(y.ctx, y.bead, seq, "mckean", false, nil); err == nil || !strings.Contains(err.Error(), "weighty") {
		t.Fatalf("unweighed approval = %v, want a weighty refusal", err)
	}
	done, err := y.ApproveAsk(y.ctx, y.bead, seq, "mckean", true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if done.Result != "flow code: 3 stages" {
		t.Errorf("approval printed %q", done.Result)
	}
	got, err := y.GetFlow(y.ctx, "code")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Stages, []string{"work", "in", "done"}) {
		t.Errorf("the flow stands %v, want the card's order", got.Stages)
	}
	// Moved since the ask, a second card is stale and runs nothing.
	seq = y.ask(t, flowSetAsk("code", "in -> work\nwork -> done\ndone terminal\n"), "yardmaster")
	other, err := ParseFlow("in -> done\ndone terminal\n")
	if err != nil {
		t.Fatal(err)
	}
	other.Name = "code"
	if _, err := y.PutFlow(y.ctx, *other, "mckean"); err != nil {
		t.Fatal(err)
	}
	y.refusedStale(t, seq, "was written when the flow code was another: it was set since")
	if got, _ := y.GetFlow(y.ctx, "code"); !slices.Equal(got.Stages, []string{"in", "done"}) {
		t.Errorf("a refused approval changed the flow: %v", got.Stages)
	}
}

// A flow set card that removes a stage with an open bead in it is
// refused naming the bead, at the ask and again at approval, and a flow
// no order can be made of is refused at the ask. A flow a pack manages
// gets the same refusals, at the ask.
func TestRunAskFlowSetRefusesToStrandABeadTwice(t *testing.T) {
	t.Parallel()
	y := listYard(t)
	if err := y.PutDepot(y.ctx, Depot{Name: "web"}, "mckean"); err != nil {
		t.Fatal(err)
	}
	f, err := ParseFlow("in -> work\nwork -> done\ndone terminal\n")
	if err != nil {
		t.Fatal(err)
	}
	f.Name = "code"
	if _, err := y.PutFlow(y.ctx, *f, "mckean"); err != nil {
		t.Fatal(err)
	}
	if err := y.SetFlowPointer(y.ctx, "web", "", "code", "mckean"); err != nil {
		t.Fatal(err)
	}
	removing := "in -> done\ndone terminal\n"
	// At approval: the bead arrives after the ask was filed.
	seq := y.ask(t, flowSetAsk("code", removing), "yardmaster")
	bead, err := y.CreateBead(y.ctx, NewBead{Title: "stranded", Depot: "web", Stage: "work"}, "mckean")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := y.ApproveAsk(y.ctx, y.bead, seq, "mckean", true, nil); err == nil ||
		!strings.Contains(err.Error(), bead.ID) || !strings.Contains(err.Error(), nothingRan) {
		t.Fatalf("approving a stranding = %v, want it refused naming %s", err, bead.ID)
	}
	if got, _ := y.GetFlow(y.ctx, "code"); !slices.Contains(got.Stages, "work") {
		t.Errorf("a refused approval changed the flow: %v", got.Stages)
	}
	// At the ask: the bead already stands there.
	if _, err := y.AddAsk(y.ctx, y.bead, flowSetAsk("code", removing), "yardmaster"); err == nil ||
		!strings.Contains(err.Error(), bead.ID) || !strings.Contains(err.Error(), "lacks the stage of open beads") {
		t.Errorf("asking a stranding = %v, want it refused naming %s", err, bead.ID)
	}
	// An unorderable flow is refused in the terminal command's words.
	unorderable := "{\"stages\":[],\"transitions\":{\"a\":[\"b\"],\"c\":[\"d\"]}}"
	if _, err := y.AddAsk(y.ctx, y.bead, flowSetAsk("code", unorderable), "yardmaster"); err == nil ||
		!strings.Contains(err.Error(), "ambiguous") {
		t.Errorf("an unorderable flow = %v", err)
	}
	// A flow a pack manages is held to both as well: no pack refusal comes
	// before them, and they still refuse in their own words.
	if _, err := y.RecordPack(y.ctx, PackImport{Pack: "starter", Depot: "web",
		Objects: []PackObject{{Kind: "flow", Name: "code"}}}, true, "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.AddAsk(y.ctx, y.bead, flowSetAsk("code", removing), "yardmaster"); err == nil ||
		!strings.Contains(err.Error(), bead.ID) || !strings.Contains(err.Error(), "lacks the stage of open beads") {
		t.Errorf("asking a stranding of a pack's flow = %v, want it refused naming %s", err, bead.ID)
	}
	if _, err := y.AddAsk(y.ctx, y.bead, flowSetAsk("code", unorderable), "yardmaster"); err == nil ||
		!strings.Contains(err.Error(), "ambiguous") {
		t.Errorf("an unorderable pack flow = %v", err)
	}
}

// A flow set card says, every time, who follows the flow it changes: every
// depot and type whose pointer leads to it, or that none does, and the open
// beads pinned to it, so that an approver sees how far the change reaches
// before approving it. A pointer set after the ask makes the approval read as
// another card, and nothing runs.
func TestRunAskFlowSetNamesWhoFollowsTheFlow(t *testing.T) {
	t.Parallel()
	y := listYard(t)
	for _, depot := range []string{"web", "api"} {
		if err := y.PutDepot(y.ctx, Depot{Name: depot}, "mckean"); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"code", "side"} {
		f, err := ParseFlow("in -> work\nwork -> done\ndone terminal\n")
		if err != nil {
			t.Fatal(err)
		}
		f.Name = name
		if _, err := y.PutFlow(y.ctx, *f, "mckean"); err != nil {
			t.Fatal(err)
		}
	}
	// A depot's default and another depot's type lead to the flow; another
	// depot's default leads to a flow beside it, and does not count.
	for _, p := range []FlowPointer{{Depot: "web", Flow: "code"}, {Depot: "api", Type: "issue", Flow: "code"}, {Depot: "api", Flow: "side"}} {
		if err := y.SetFlowPointer(y.ctx, p.Depot, p.Type, p.Flow, "mckean"); err != nil {
			t.Fatal(err)
		}
	}
	// One open bead is pinned to the flow; a closed one is not named, and
	// nor is one pinned to the flow beside it.
	pinned, err := y.CreateBead(y.ctx, NewBead{Title: "pinned", Depot: "web", Metadata: map[string]any{"flow": "code"}}, "mckean")
	if err != nil {
		t.Fatal(err)
	}
	done, err := y.CreateBead(y.ctx, NewBead{Title: "done", Depot: "web", Metadata: map[string]any{"flow": "code"}}, "mckean")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := y.CloseBead(y.ctx, done.ID, "done", Expect{}, "mckean"); err != nil {
		t.Fatal(err)
	}
	beside, err := y.CreateBead(y.ctx, NewBead{Title: "beside", Depot: "web", Metadata: map[string]any{"flow": "side"}}, "mckean")
	if err != nil {
		t.Fatal(err)
	}

	seq := y.ask(t, flowSetAsk("code", "work -> done\nin -> work\ndone terminal\n"), "yardmaster")
	does := y.asked(t, seq).Ask.Run.Does
	strongHas(t, does,
		"changes the flow code whole",
		"It governs depot api type issue, depot web: each of them follows the change.",
		"Open beads pinned to it: "+pinned.ID+" (in)",
		"Its stages stand in the order")
	strongLacks(t, does, done.ID, beside.ID, "No depot or type points at it")

	// A pointer set since is another card.
	if err := y.SetFlowPointer(y.ctx, "web", "decision", "code", "mckean"); err != nil {
		t.Fatal(err)
	}
	y.refusedStale(t, seq, `the yard would say "It governs depot api type issue, depot web, depot web type decision: each of them follows the change."`)
	if got, _ := y.GetFlow(y.ctx, "code"); !slices.Equal(got.Stages, []string{"in", "work", "done"}) {
		t.Errorf("a refused approval changed the flow: %v", got.Stages)
	}
}

// The beads a flow set card names as pinned to the flow are cut after ten,
// the rest counted.
func TestFlowReachWordsCutTheBeadsAfterTen(t *testing.T) {
	t.Parallel()
	var pins []string
	for i := range 12 {
		pins = append(pins, fmt.Sprintf("yardr-%04d (work)", i))
	}
	for _, c := range []struct {
		pins []string
		want string
	}{
		{pins[:10], "Open beads pinned to it: " + strings.Join(pins[:10], ", ")},
		{pins, "Open beads pinned to it: " + strings.Join(pins[:10], ", ") + ", and 2 more"},
	} {
		words := flowReachWords([]FlowPointer{{Depot: "web"}}, c.pins)
		if len(words) != 2 || words[0] != "It governs depot web: each of them follows the change." || words[1] != c.want {
			t.Errorf("%d pinned beads: the card says %q, want %q second", len(c.pins), words, c.want)
		}
	}
	if len(pins) != 12 || pins[10] != "yardr-0010 (work)" {
		t.Errorf("the cut changed the caller's beads: %v", pins)
	}
}

// A flow set card carries a flow copied from a line as it carries any store
// flow, and says so: whose the flow is, and that pack apply writes only what
// the yard lacks and leaves the yard's version as it is. The approval saves
// the flow and leaves the import record as the import wrote it. A card filed
// before the flow was a line's is another card once it is, and one whose flow
// moved since is stale; neither runs anything.
func TestRunAskFlowSetCarriesAPackManagedFlow(t *testing.T) {
	t.Parallel()
	y := listYard(t)
	if err := y.PutDepot(y.ctx, Depot{Name: "web"}, "mckean"); err != nil {
		t.Fatal(err)
	}
	f, err := ParseFlow("in -> work\nwork -> done\ndone terminal\n")
	if err != nil {
		t.Fatal(err)
	}
	f.Name = "code"
	if _, err := y.PutFlow(y.ctx, *f, "mckean"); err != nil {
		t.Fatal(err)
	}
	text := `{"stages":["work","in","done"],"transitions":{"in":["work"],"work":["done"]},"terminal":["done"]}`
	early := y.ask(t, flowSetAsk("code", text), "yardmaster")
	// The import wrote the flow as it stands, so its record holds the digest.
	digest, err := f.Digest()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := y.RecordPack(y.ctx, PackImport{Pack: "starter", Depot: "web",
		Objects: []PackObject{{Kind: "flow", Name: "code", SHA256: digest}}}, true, "mckean"); err != nil {
		t.Fatal(err)
	}
	y.refusedStale(t, early, `the yard would say "The flow was copied from the line starter`)

	// Asked of the pack's flow, the card carries.
	seq := y.ask(t, flowSetAsk("code", text), "yardmaster")
	r := y.asked(t, seq)
	strongHas(t, r.Ask.Run.Does,
		"changes the flow code whole",
		"The flow was copied from the line starter into depot web: this sets the yard's version of it, and changes nothing of the line.",
		"yardr line apply writes only what the yard lacks: the yard's version stays, and the plan reports it as differs.",
		"No depot or type points at it: a pointer (yardr depot flow) or a pin is what makes a bead follow it.",
		"Its stages stand in the order in, work, done now; on approval they stand work, in, done.")
	if !strings.Contains(r.Ask.Run.Back, "yardr flow set code with the flow that stands") {
		t.Errorf("taken back by %q, want it to name flow set", r.Ask.Run.Back)
	}
	before, err := y.Packs(y.ctx)
	if err != nil {
		t.Fatal(err)
	}
	done, err := y.ApproveAsk(y.ctx, y.bead, seq, "mckean", true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if done.Result != "flow code: 3 stages" {
		t.Errorf("approval printed %q", done.Result)
	}
	if got, _ := y.GetFlow(y.ctx, "code"); !slices.Equal(got.Stages, []string{"work", "in", "done"}) {
		t.Errorf("the flow stands %v, want the card's order", got.Stages)
	}
	if after, err := y.Packs(y.ctx); err != nil || !reflect.DeepEqual(before, after) {
		t.Errorf("the approval changed the import record: %+v, then %+v (%v)", before, after, err)
	}

	// Writing the flow after the ask moves the flow the card saw:
	// the card is stale and the flow stays as the write left it.
	seq = y.ask(t, flowSetAsk("code", "in -> done\ndone terminal\n"), "yardmaster")
	if _, err := y.PutFlow(y.ctx, *f, "mckean"); err != nil {
		t.Fatal(err)
	}
	y.refusedStale(t, seq, "was written when the flow code was another: it was set since")
	if got, _ := y.GetFlow(y.ctx, "code"); !slices.Equal(got.Stages, []string{"in", "work", "done"}) {
		t.Errorf("a refused approval changed the flow: %v", got.Stages)
	}

	// A flow a pack's record lists that the store lacks is added in the same
	// words.
	if _, err := y.RecordPack(y.ctx, PackImport{Pack: "extra", Depot: "web",
		Objects: []PackObject{{Kind: "flow", Name: "ghost"}}}, true, "mckean"); err != nil {
		t.Fatal(err)
	}
	seq = y.ask(t, flowSetAsk("ghost", "in -> done\ndone terminal\n"), "yardmaster")
	r = y.asked(t, seq)
	strongHas(t, r.Ask.Run.Does, "adds the flow ghost", "The flow was copied from the line extra into depot web")
	if !strings.Contains(r.Ask.Run.Back, "yardr flow rm ghost") {
		t.Errorf("taken back by %q", r.Ask.Run.Back)
	}
	if _, err := y.ApproveAsk(y.ctx, y.bead, seq, "mckean", true, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := y.GetFlow(y.ctx, "ghost"); err != nil || !slices.Equal(got.Stages, []string{"in", "done"}) {
		t.Errorf("the flow the pack's record lists stands %v (%v), want the card's", got, err)
	}
}
