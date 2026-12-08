package web

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"yardr.dev/yardr/internal/store"
)

// An ask may name a default and a time (yardr bead ask --default 2 --by 4h):
// unanswered by then, the yard takes that option, marked as taken by default,
// and the person may change the pick while the bead is open (store.AskDefault).
// The web says it in three places. An open card says the option and the time,
// and marks the option's row. A card taken by default says when it was taken
// and offers Change. And Decide's list stands such asks in two groups of their
// own under the waits: an open one is no wait, since the yard takes it if
// nobody does and the agent that asked goes on with what it takes, so it
// counts in no "N wait for you" and lights no dot.

// defaultedDays is how far back Decide's list keeps an ask the yard took by
// default: the last days, so that a person who was away finds each one.
const defaultedDays = 3

// DefaultAsk is one ask that names a default, as Decide's list says it, and as
// /line carries it in two lists: an open ask the yard will take (Line.Defaulting,
// At the time it does) and one it took in the last days (Line.Defaulted, At when).
type DefaultAsk struct {
	Bead     string `json:"bead"`
	Title    string `json:"title"`
	Ask      uint64 `json:"ask"`
	Question string `json:"question"`
	Asker    string `json:"asker"`
	// Picks are the options the yard takes, or took, in card order, with
	// their labels in the same order, each on one line.
	Picks  []int     `json:"picks"`
	Labels []string  `json:"labels"`
	At     time.Time `json:"at"`
}

// pickText says picks as a card says them: the numbers, then the labels of the
// options they name, "2 · After Friday" and "1, 3 · The race; The slow test".
func pickText(picks []int, labels []string) string {
	text := numberList(picks)
	if len(labels) > 0 {
		text += " · " + strings.Join(labels, "; ")
	}
	return text
}

// pickLabels are the labels of the options nums name, in the order nums has
// them and each on one line; a number the ask has no option for names none.
func pickLabels(opts []store.AskOption, nums []int) []string {
	var out []string
	for _, n := range nums {
		if n >= 1 && n <= len(opts) {
			out = append(out, store.OneLine(opts[n-1].Label))
		}
	}
	return out
}

// DefaultLine is what an open card says above its answer row of the ask's
// default: "No answer by Tue 9 Dec 15:04: takes 2 · After Friday". It is "" for
// an ask that names none, and for a card taken by default, which says
// TakenLine in its place.
func (c AskCard) DefaultLine() string {
	if len(c.Default) == 0 || c.DefaultBy == "" || c.Taken != nil {
		return ""
	}
	return "No answer by " + c.DefaultBy + ": takes " + pickText(c.Default, pickLabels(c.Options, c.Default))
}

// TakenLine is what a card taken by default says: "Taken by default at 15:04:
// 2 · After Friday". A page that cannot tell when says it without the time.
func (c AskCard) TakenLine() string {
	if c.Taken == nil {
		return ""
	}
	line := "Taken by default"
	if c.Taken.At != "" {
		line += " at " + c.Taken.At
	}
	return line + ": " + pickText(c.Taken.Picks, pickLabels(c.Options, c.Taken.Picks))
}

// ChangeID is the id of the card's Change fold, which a page that reads itself
// again keeps (hx-preserve) so that a person who opened it, and the pick they
// made in it, are still there after the swap.
func (c AskCard) ChangeID() string {
	return elementID("change", c.Bead, strconv.FormatUint(c.Ask, 10))
}

// cardTaken is a card whose ask the yard took by default: the answer that
// stands is the yard's, until a person's newer pick replaces it.
type cardTaken struct {
	// At is when the yard took it, as a person reads a time (store.Clock), ""
	// where the page cannot tell.
	At string
	// Picks are the options it took, in card order, the ones the card draws
	// chosen in its Change.
	Picks []int
	// Open is whether the bead is open. A pick on a closed bead is refused, as
	// the default stands, so the card there offers no Change.
	Open bool
}

// taken is the Taken of the card of a, an ask the yard took by default: the
// options it took, and when, which the answer's own note says (the page reads
// the notes already) and not the time the ask named, which is later than the
// answer when the yard was not running at it.
func (p BeadPage) taken(a store.BeadAsk) *cardTaken {
	t := &cardTaken{Picks: a.Picks, Open: p.Bead.Status == "open"}
	if len(t.Picks) == 0 && a.Option != 0 {
		t.Picks = []int{a.Option}
	}
	t.Picks = slices.DeleteFunc(slices.Clone(t.Picks), func(n int) bool { return n < 1 || n > len(a.Options) })
	if at, ok := p.AskNotes.defaulted[a.Ask]; ok {
		t.At = store.Clock(at, time.Now())
	}
	return t
}

// tookDefault is when the yard took the default of r, and whether it did: the
// answer that stands is the yard's, which a person's later pick replaces.
func tookDefault(r store.ResolvedAsk) (time.Time, bool) {
	if r.AskErr != nil || r.State != store.AskAnswered || r.Current == nil || !r.Current.Answer.Default {
		return time.Time{}, false
	}
	return r.Current.Note.At, true
}

// splitDefaulting separates the open asks that name a default and a time from
// the rest, by bead.
func splitDefaulting(asks map[string][]Reason) (plain, quiet map[string][]Reason) {
	plain, quiet = map[string][]Reason{}, map[string][]Reason{}
	for id, rs := range asks {
		for _, r := range rs {
			if len(r.Default) > 0 && r.By != nil {
				quiet[id] = append(quiet[id], r)
			} else {
				plain[id] = append(plain[id], r)
			}
		}
	}
	return plain, quiet
}

// defaultingAsk is the open ask r of the bead b as Decide's list says it.
func defaultingAsk(b store.Bead, r Reason) DefaultAsk {
	return DefaultAsk{Bead: b.ID, Title: b.Title, Ask: r.Ask, Question: r.Text, Asker: r.Asker,
		Picks: r.Default, Labels: pickLabels(r.Options, r.Default), At: *r.By}
}

// sortDefaulting puts the asks the yard takes soonest first.
func sortDefaulting(asks []DefaultAsk) {
	slices.SortStableFunc(asks, func(a, b DefaultAsk) int {
		return cmp.Or(a.At.Compare(b.At), strings.Compare(a.Bead, b.Bead), cmp.Compare(a.Ask, b.Ask))
	})
}

// defaultedAsks are the asks the yard took by default in the last defaultedDays,
// newest first, from the person's decided asks as the queue gives them (newest
// decision first). The queue does not say when an answer was written, so the
// bead's notes are read for the rows that are in the window, and the walk ends
// at the first that is not (a note's seq counts up across the yard, so the
// newest decision is the newest time): it costs what the group shows. A row whose ask a
// person has answered since is no longer the yard's, and is left out. A bead
// whose notes cannot be read is left out and logged, as a bead of a queue that
// cannot be read is everywhere.
func (s *Server) defaultedAsks(ctx context.Context, rows []store.DecidedAsk, now time.Time) ([]DefaultAsk, error) {
	out := []DefaultAsk{}
	cutoff := now.AddDate(0, 0, -defaultedDays)
	taken := map[string]map[uint64]time.Time{}
	for _, d := range rows {
		at, ok := taken[d.Bead]
		if !ok {
			notes, err := s.st.Notes(ctx, d.Bead)
			if err != nil {
				if ctx.Err() != nil {
					return nil, err
				}
				s.log.Error("web: bead notes for asks taken by default", "bead", d.Bead, "err", err)
				continue
			}
			at = map[uint64]time.Time{}
			for _, r := range store.ResolveAsks(notes, now) {
				if when, ok := tookDefault(r); ok {
					at[r.Note.Seq] = when
				}
			}
			taken[d.Bead] = at
		}
		when, ok := at[d.Ask]
		if !ok {
			continue
		}
		if when.Before(cutoff) {
			break
		}
		picks := d.Picks
		if len(picks) == 0 && d.Option != 0 {
			picks = []int{d.Option}
		}
		labels := d.PickLabels
		if len(labels) == 0 && d.OptionLabel != "" {
			labels = []string{d.OptionLabel}
		}
		labels = slices.Clone(labels)
		for i, l := range labels {
			labels[i] = store.OneLine(l)
		}
		out = append(out, DefaultAsk{Bead: d.Bead, Title: d.BeadTitle, Ask: d.Ask, Question: store.WithoutWeightMark(store.OneLine(d.Question)),
			Asker: d.Asker, Picks: picks, Labels: labels, At: when})
	}
	return out, nil
}

// defaultSections are Decide's two groups of asks that name a default, which
// stand under the waits: "Will take their default", the open ones in the order
// the yard takes them, each row naming its time at its end, and "Taken by
// default", the ones it took in the last days, newest first, each with how long
// ago. They are quiet: no dot, no rust. A group with no row is left out.
func defaultSections(l *Line, now time.Time) []listSection {
	var out []listSection
	rows := func(asks []DefaultAsk, verb string, end func(DefaultAsk) string) []listRow {
		var out []listRow
		for _, a := range asks {
			out = append(out, listRow{Href: beadHref(a.Bead), Name: a.Question, End: end(a),
				Lines: []listLine{{{Text: a.Bead, Code: true}, {Text: a.Title}}, {{Text: verb + " " + pickText(a.Picks, a.Labels)}}}})
		}
		return out
	}
	if len(l.Defaulting) > 0 {
		out = append(out, listSection{Title: "Will take their default", Count: strconv.Itoa(len(l.Defaulting)),
			Rows: rows(l.Defaulting, "takes", func(a DefaultAsk) string { return store.Clock(a.At, now) })})
	}
	if len(l.Defaulted) > 0 {
		out = append(out, listSection{Title: "Taken by default", Count: strconv.Itoa(len(l.Defaulted)),
			Rows: rows(l.Defaulted, "took", func(a DefaultAsk) string { return age(now.Sub(a.At)) })})
	}
	return out
}
