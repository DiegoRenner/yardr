package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// A sender can be a crew member of a linked yard, whose word is that yard's
// and no user's here (peeridentity.go). The mapping card offers each crew
// member the links expose to this yard, after the users, as <crew>@<peer>: no
// user's name has an "@", so none of their labels is one of these.

// crewParties are the crew members the linked yards expose to this one, by peer
// and then name (PeerParties): whom a card offers, and whom a pick of one is
// checked against.
func (w *wtx) crewParties() ([]PeerParty, error) {
	var peers []Peer
	if err := each(w.Tx, bPeers, "", func(_ []byte, p *Peer) error {
		peers = append(peers, *p)
		return nil
	}); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(PeerParties(peers), func(p PeerParty) bool { return p.Kind != RosterCrew }), nil
}

// offerCrew is the options the card for sender in source offers for them, each
// with the command its pick amounts to as a user's has, and their addresses as
// AskIdentity.Crew keeps them.
func (w *wtx) offerCrew(source, sender string) (crew []string, options []AskOption, err error) {
	parties, err := w.crewParties()
	if err != nil {
		return nil, nil, err
	}
	for _, p := range parties {
		crew = append(crew, p.Address())
		options = append(options, AskOption{
			Label:       p.Address(),
			Consequence: fmt.Sprintf("yardr peer identity %s %s --source %s --id %s", p.Peer, p.Name, source, sender),
		})
	}
	return crew, options, nil
}

// crewPick is the address option n names, ok false for a user's option, a fixed
// pick and any option of a card written before crew were offered.
func (id *AskIdentity) crewPick(n int) (addr string, ok bool) {
	if at := n - len(id.Users) - 1; at >= 0 && at < len(id.Crew) {
		return id.Crew[at], true
	}
	return "", false
}

// answerCrew maps the card's sender to the crew member addr in the write that
// records the answer (setPeerIdentity), and names on it what that released, as
// a user's pick does. A peer does not say who its own crew is on its own word,
// so a pick through that peer's reach is refused first, as an approval of the
// same command is (approveAsk). A sender mapped since the card was written, and
// a crew member the links no longer expose, are stale: nothing is written and
// the card stays open.
func (w *wtx) answerCrew(ctx context.Context, row *beadRow, note *Note, id *AskIdentity, ans Answer, actor, addr string) error {
	crew, peer, _ := strings.Cut(addr, "@")
	if reach := reachOf(ctx); reach != "" && reach == peer {
		return reachRefusal(ans.Ask, reach, actor, peerIdentityRule)
	}
	if err := w.mappingStale(id, ans.Ask); err != nil {
		return err
	}
	if parties, err := w.crewParties(); err != nil {
		return err
	} else if !slices.ContainsFunc(parties, func(p PeerParty) bool { return p.Address() == addr }) {
		return fmt.Errorf("ask %d names %s, who is no crew member %s exposes to this yard now: the card is from before that changed. %s", ans.Ask, addr, peer, nothingRan)
	}
	_, delivered, err := w.setPeerIdentity(ctx, peer, PeerIdentity{Source: id.Source, ID: id.Sender, Crew: crew}, actor, nil)
	if err != nil {
		return err
	}
	return w.recordDelivered(row, note, delivered[row.UUID])
}
