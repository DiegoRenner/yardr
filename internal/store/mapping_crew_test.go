package store

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// linkSays has the yard of the link name say the roster it exposes to this one,
// as it does with every request it signs (PeerHeard).
func (y *askYard) linkSays(t *testing.T, name string, roster ...PeerRosterEntry) {
	t.Helper()
	says := Says("v1.0.0")
	says.Roster = roster
	if err := y.PeerHeard(y.ctx, name, y.peerOf(t, name).Key, says); err != nil {
		t.Fatal(err)
	}
}

// addCrewLinks adds two links that expose crew members: east its scribe, north
// its mayor and its clerk, and hal, a user, whom no card offers.
func (y *askYard) addCrewLinks(t *testing.T) {
	t.Helper()
	for name, roster := range map[string][]PeerRosterEntry{
		"east":  {{Name: "scribe", Kind: RosterCrew}},
		"north": {{Name: "mayor", Kind: RosterCrew}, {Name: "hal", Kind: RosterUser, Role: "user"}, {Name: "clerk", Kind: RosterCrew}},
	} {
		if _, err := y.AddPeer(y.ctx, Peer{Name: name, Key: Public(newKey(t)), Calls: "yardr"}, "mckean"); err != nil {
			t.Fatal(err)
		}
		y.linkSays(t, name, roster...)
	}
}

// crewYard is mappingYard with the links of addCrewLinks.
func crewYard(t *testing.T) *askYard {
	t.Helper()
	y := mappingYard(t)
	y.addCrewLinks(t)
	return y
}

// cardAsk is the ask the card's bead holds, as stored, and its text.
func cardAsk(t *testing.T, y *askYard, card OpenAsk) (Ask, string) {
	t.Helper()
	notes, err := y.Notes(y.ctx, card.Bead)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range notes {
		if n.Seq == card.Ask {
			return storedAsk(t, notes, card.Ask), n.Text
		}
	}
	t.Fatalf("no ask %d on %s", card.Ask, card.Bead)
	return Ask{}, ""
}

// A mapping card offers each crew member the linked yards expose, as
// <crew>@<peer>, after the users and before someone new: by peer and then name,
// a user of a roster left out, each with the command its pick amounts to. Its
// weight says what such a pick makes of the sender's deliveries. A card written
// before any link said its roster holds no crew, down to its stored text, so its
// picks read as they did whichever links the yard has since.
func TestMappingCardOffersLinkedCrew(t *testing.T) {
	t.Parallel()
	y := mappingYard(t)
	older, olderToo := claimCard(t, y, "U111"), claimCard(t, y, "U112")
	y.addCrewLinks(t)
	card := claimCard(t, y, "U222")

	view, err := y.Bead(y.ctx, card.Bead)
	if err != nil || len(view.Asks) != 1 {
		t.Fatalf("card %s view = %+v, %v", card.Bead, view, err)
	}
	var labels []string
	for _, o := range view.Asks[0].Options {
		labels = append(labels, o.Label)
	}
	want := []string{"ada", "mckean", "scribe@east", "clerk@north", "mayor@north", MappingSomeoneNew, MappingLetIn, MappingNobody, YouDecide}
	if !slices.Equal(labels, want) {
		t.Fatalf("the card offers %q, want %q", labels, want)
	}
	if got, want := view.Asks[0].Options[pickFor(t, y, card.Bead, "mayor@north")-1].Consequence, "yardr peer identity north mayor --source talk --id U222"; got != want {
		t.Fatalf("the pick of mayor@north says %q, want %q", got, want)
	}
	stored, _ := cardAsk(t, y, card)
	if got, want := stored.Identity.Crew, []string{"scribe@east", "clerk@north", "mayor@north"}; !slices.Equal(got, want) {
		t.Fatalf("the card keeps crew %q, want %q", got, want)
	}
	asUser := weightSays[WeightAsUser] + ": a pick says which user %s in talk is, and a delivery from them is then heard as that user's"
	if got, want := view.Asks[0].Weight, []AskWeight{{Class: WeightAsUser, Line: fmt.Sprintf(asUser, "U222") + "; a pick of <crew>@<peer> makes their deliveries read as that yard's mail"}}; !slices.Equal(got, want) {
		t.Fatalf("the card weighs %+v, want %+v", got, want)
	}

	// The older cards: no crew, in the stored text or the weight.
	for _, c := range []OpenAsk{older, olderToo} {
		ask, text := cardAsk(t, y, c)
		if strings.Contains(text, `"crew"`) || len(ask.Identity.Crew) != 0 {
			t.Fatalf("the card before any link said its roster holds crew: %s", text)
		}
		if got, want := ask.Weight, []AskWeight{{Class: WeightAsUser, Line: fmt.Sprintf(asUser, c.Identity.Sender)}}; !slices.Equal(got, want) {
			t.Fatalf("the older card weighs %+v, want %+v", got, want)
		}
	}
	if err := y.AnswerAsk(y.ctx, older.Bead, older.Ask, pickFor(t, y, older.Bead, "ada"), "", "mckean", true, nil); err != nil {
		t.Fatal(err)
	}
	wantCardClosed(t, y, older.Bead, "U111 is ada in talk")
	if err := y.AnswerAsk(y.ctx, olderToo.Bead, olderToo.Ask, pickFor(t, y, olderToo.Bead, MappingNobody), "", "mckean", false, nil); err != nil {
		t.Fatal(err)
	}
	wantCardClosed(t, y, olderToo.Bead, "U112 is ignored in talk")
}

// Picking a crew member maps the sender to them on their link, as yardr peer
// identity does: what the card held is heard as <crew>@<peer> and named on the
// answer, the card's bead closes with the mapping as its reason, and no user is
// mapped. It is a weighty approval and the operator's alone, as a user's pick
// is. The fixed picks after the crew still mean what they say.
func TestMappingCrewPickMapsThePeerIdentity(t *testing.T) {
	t.Parallel()
	y := crewYard(t)
	card := holdTalk(t, y, "U999", "first")
	holdTalk(t, y, "U999", "second")
	pick := pickFor(t, y, card.Bead, "mayor@north")

	if err := y.AnswerAsk(y.ctx, card.Bead, card.Ask, pick, "", "mckean", false, nil); err == nil || !strings.Contains(err.Error(), "weighed") {
		t.Fatalf("a crew pick without its person's word = %v, want it refused as weighty", err)
	}
	if err := y.AnswerAsk(y.ctx, card.Bead, card.Ask, pick, "", "ada", true, nil); err == nil {
		t.Fatal("ada picked who a sender is")
	}
	wantCardOpen(t, y, card.Bead)
	if got := cardHeldCount(t, y, card.Bead); got != 2 {
		t.Fatalf("the refused picks left %d held, want 2", got)
	}

	if err := y.AnswerAsk(y.ctx, card.Bead, card.Ask, pick, "", "mckean", true, nil); err != nil {
		t.Fatal(err)
	}
	if got, want := y.peerOf(t, "north").Identities, []PeerIdentity{{Source: "talk", ID: "U999", Crew: "mayor"}}; !slices.Equal(got, want) {
		t.Fatalf("north's identities = %+v, want %+v", got, want)
	}
	if got := y.peerOf(t, "east").Identities; len(got) != 0 {
		t.Fatalf("east's identities = %+v, want none", got)
	}
	if holders, err := mappedTo(y, "talk", "U999"); err != nil || len(holders) != 0 {
		t.Fatalf("U999 is mapped to the users %v, %v, want none", holders, err)
	}
	wantCardClosed(t, y, card.Bead, "U999 is mayor@north in talk")
	if got, want := hookSpeakers(t, y), []string{"mayor@north", "mayor@north"}; !slices.Equal(got, want) {
		t.Fatalf("hook speakers = %v, want what the card held as %v", got, want)
	}
	wantDelivered(t, y, card.Bead, hookSeqs(t, y))
	events, err := y.Events(y.ctx, "", 1000)
	if err != nil {
		t.Fatal(err)
	}
	var set []Event
	for _, e := range events {
		if e.Kind == "peer_identity_set" {
			set = append(set, e)
		}
	}
	if len(set) != 1 || set[0].Actor != "mckean" || set[0].Data["peer"] != "north" || set[0].Data["crew"] != "mayor" ||
		set[0].Data["source"] != "talk" || set[0].Data["id"] != "U999" || set[0].Data["approved"] != nil {
		t.Fatalf("peer_identity_set = %+v, want the operator's one, approved on no ask", set)
	}

	// The picks after the crew are told by their labels: let in once delivers
	// as outside, and nobody ignores, neither a weighty pick.
	letIn := holdTalk(t, y, "U888", "let in")
	if err := y.AnswerAsk(y.ctx, letIn.Bead, letIn.Ask, pickFor(t, y, letIn.Bead, MappingLetIn), "", "mckean", false, nil); err != nil {
		t.Fatal(err)
	}
	wantCardClosed(t, y, letIn.Bead, "let in once by mckean")
	nobody := claimCard(t, y, "U777")
	if err := y.AnswerAsk(y.ctx, nobody.Bead, nobody.Ask, pickFor(t, y, nobody.Bead, MappingNobody), "", "mckean", false, nil); err != nil {
		t.Fatal(err)
	}
	wantCardClosed(t, y, nobody.Bead, "U777 is ignored in talk")
	if len(y.peerOf(t, "north").Identities) != 1 || len(y.peerOf(t, "east").Identities) != 0 {
		t.Fatalf("the fixed picks mapped a crew member: north %+v, east %+v", y.peerOf(t, "north").Identities, y.peerOf(t, "east").Identities)
	}
}

// A peer does not say who its own crew is on its own word: a crew pick that
// came through that peer's reach is refused in the words of the same refusal of
// a run ask, and the card stays open with what it held. A pick through another
// link's reach is not that peer's doing.
func TestMappingCrewPickThroughThePeersReachIsRefused(t *testing.T) {
	t.Parallel()
	y := crewYard(t)
	card := holdTalk(t, y, "U999", "held")
	pick := pickFor(t, y, card.Bead, "mayor@north")

	want := fmt.Sprintf("ask %d: this approval arrived through the reach of north (a name of north taken as mckean), and a peer must not say who its own crew is here. Approve it from this yard, in a terminal here or in footplate paired with this yard directly. Nothing ran, and the ask stays open", card.Ask)
	if err := y.AnswerAsk(WithReach(y.ctx, "north"), card.Bead, card.Ask, pick, "", "mckean", true, nil); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("a crew pick through north's reach = %v, want %q", err, want)
	}
	wantCardOpen(t, y, card.Bead)
	if q := mappingQueue(t, y); len(q.Open) != 1 || q.Open[0].Bead != card.Bead {
		t.Fatalf("open asks = %+v, want the card left open", q.Open)
	}
	if got := y.peerOf(t, "north").Identities; len(got) != 0 {
		t.Fatalf("the refused pick wrote %+v", got)
	}
	if got := cardHeldCount(t, y, card.Bead); got != 1 || len(hookSeqs(t, y)) != 0 {
		t.Fatalf("the refused pick left %d held and delivered %v", got, hookSeqs(t, y))
	}

	if err := y.AnswerAsk(WithReach(y.ctx, "east"), card.Bead, card.Ask, pick, "", "mckean", true, nil); err != nil {
		t.Fatalf("a crew pick of north's through east's reach = %v", err)
	}
	wantCardClosed(t, y, card.Bead, "U999 is mayor@north in talk")
}

// A crew pick writes nothing, and leaves the card open, when what the card
// offered is not so now: the yard of the link no longer exposes the crew member
// or says they are a user, the link is gone, or the sender is mapped to a user
// since. Each is told by the pick's own words.
func TestMappingCrewPickIsStaleWhenWhatWasOfferedIsNot(t *testing.T) {
	t.Parallel()
	y := crewYard(t)
	y.linkSays(t, "north", PeerRosterEntry{Name: "mayor", Kind: RosterCrew}, PeerRosterEntry{Name: "clerk", Kind: RosterCrew}, PeerRosterEntry{Name: "tally", Kind: RosterCrew})
	var cards [4]OpenAsk
	var picks [4]int
	for i, who := range []struct{ sender, label string }{{"U1", "clerk@north"}, {"U2", "mayor@north"}, {"U3", "scribe@east"}, {"U4", "tally@north"}} {
		cards[i] = holdTalk(t, y, who.sender, "held")
		picks[i] = pickFor(t, y, cards[i].Bead, who.label)
	}
	// north leaves the clerk off its roster and says the mayor is a user, east
	// is unlinked, and ada is mapped to U4 behind its card; tally is still
	// exposed.
	y.linkSays(t, "north", PeerRosterEntry{Name: "mayor", Kind: RosterUser, Role: "user"}, PeerRosterEntry{Name: "tally", Kind: RosterCrew})
	if err := y.DeletePeer(y.ctx, "east", "mckean"); err != nil {
		t.Fatal(err)
	}
	mapBehindTheCards(t, y, "ada", "talk", Identity{ID: "U4"})

	for i, want := range []string{
		"names clerk@north, who is no crew member north exposes to this yard now: the card is from before that changed",
		"names mayor@north, who is no crew member north exposes to this yard now: the card is from before that changed",
		"names scribe@east, who is no crew member east exposes to this yard now: the card is from before that changed",
		"was written when U4 in talk was unmapped, and it names ada already: the card is from before that changed",
	} {
		if err := y.AnswerAsk(y.ctx, cards[i].Bead, cards[i].Ask, picks[i], "", "mckean", true, nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("the crew pick on the card for U%d = %v, want %q", i+1, err, want)
		}
		wantCardOpen(t, y, cards[i].Bead)
		if got := cardHeldCount(t, y, cards[i].Bead); got != 1 {
			t.Errorf("the stale pick on the card for U%d left %d held, want 1", i+1, got)
		}
	}
	if p := y.peerOf(t, "north"); len(p.Identities) != 0 {
		t.Fatalf("a stale pick wrote %+v", p.Identities)
	}
	if got := hookSeqs(t, y); len(got) != 0 {
		t.Fatalf("a stale pick delivered %v", got)
	}
}
