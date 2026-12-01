package dispatch

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"yardr.dev/yardr/internal/store"
)

// A crew session blocked at a dialog stands there until a person answers it
// in its pane, and the person who must is often away from any terminal. So
// the tell of a blocked session (crewBlocked) comes with a card among the
// operator's decisions: the pane's last lines, one option for each answer
// the screen numbers, and Restart. The yard knows no dialog by name. Any
// list of answers numbered 1, 2, 3 is read as one (dialogChoices), and a
// pick is pressed as the digit the screen numbers it with. A pane with no
// such list has the card's Restart alone.

// blockedDialogAskKey is a handle key of the crew session a card was put
// for: the journal the card is on, its ask, the digits of its choices (one
// character each, in the order of its options) and the seq at which the
// blocked spell it was put for began. A daemon that starts again finds the
// card here and carries it on.
const blockedDialogAskKey = "blocked_dialog_ask"

// dialogQuestion ends the question of every card, after the crew session's
// name. It is also what tells a card from the asks of a led login, which are
// the yard's on a crew journal too (store.BlockedDialogQuestion).
const dialogQuestion = store.BlockedDialogQuestion

// dialogAnswered is the event logged on the journal when a card was
// answered, with what the yard did of the pick.
const dialogAnswered = "blocked_dialog_answered"

// dialogShown is how many of the pane's last lines a card shows.
const dialogShown = 15

// choice is one answer a dialog numbers: the digit that picks it and its
// words.
type choice struct {
	key, text string
}

// choiceLine is one numbered answer as the harnesses draw it: a digit and a
// dot, behind the mark of the answer the cursor stands on (❯ in Claude Code,
// › in Codex, > in Kimi Code), which the other answers lack.
var choiceLine = regexp.MustCompile(`^\s*(?:❯|›|>)?\s*(\d)\.\s+(.+)$`)

// dialogChoices reads the answers a pane offers as a numbered list: the last
// run of consecutive lines of tail that are the answers 1, 2, 3, in order,
// and the nearest line above it that says something, which is the question.
// Anything else offers none: no such run, a run that does not begin at 1 (the
// screen's top cut the list off, or it is some other list), digits out of
// order, or a lone "1." that is a line of the agent's text and no choice.
// A digit is pressed into a pane on a person's word, so a list that is not
// read whole is not read.
func dialogChoices(tail string) (question string, choices []choice) {
	rows := strings.Split(tail, "\n")
	for i, r := range rows {
		rows[i] = strings.TrimRight(r, " \t\r")
	}
	end := len(rows)
	for end > 0 && !choiceLine.MatchString(rows[end-1]) {
		end--
	}
	start := end - 1
	for start > 0 && choiceLine.MatchString(rows[start-1]) {
		start--
	}
	if end-start < 2 {
		return "", nil
	}
	for i := start; i < end; i++ {
		m := choiceLine.FindStringSubmatch(rows[i])
		if m[1] != strconv.Itoa(i-start+1) {
			return "", nil
		}
		choices = append(choices, choice{key: m[1], text: strings.TrimSpace(m[2])})
	}
	for i := start - 1; i >= 0 && question == ""; i-- {
		question = strings.TrimSpace(rows[i])
	}
	return question, choices
}

// dialogMark is what a session's handle keeps of its card.
type dialogMark struct {
	journal string
	ask     uint64
	keys    string
	spell   uint64
}

// dialogMarkOf is the card the handle h names, nil for none.
func dialogMarkOf(h map[string]any) *dialogMark {
	m, _ := h[blockedDialogAskKey].(map[string]any)
	journal, _ := m["journal"].(string)
	keys, _ := m["keys"].(string)
	if journal == "" || metaSeq(m["ask"]) == 0 {
		return nil
	}
	return &dialogMark{journal: journal, ask: metaSeq(m["ask"]), keys: keys, spell: metaSeq(m["spell"])}
}

// markDialog keeps the card m on the handle of s's session, or takes the
// mark off for nil. It reports whether the handle says so now.
func (d *Dispatcher) markDialog(ctx context.Context, s *memberSession, m *dialogMark) bool {
	if m == nil {
		if s.st.Handle[blockedDialogAskKey] != nil {
			h := maps.Clone(s.st.Handle)
			delete(h, blockedDialogAskKey)
			d.setCrewHandle(ctx, s, h)
		}
		return s.st.Handle[blockedDialogAskKey] == nil
	}
	d.setCrewHandle(ctx, s, withHandle(s.st.Handle, blockedDialogAskKey,
		map[string]any{"journal": m.journal, "ask": m.ask, "keys": m.keys, "spell": m.spell}))
	return dialogMarkOf(s.st.Handle) != nil
}

// asked says s as the operator reads it on a card: the crew member, and the
// user of a conversation.
func (s memberSession) asked() string {
	if s.user == "" {
		return s.member.Name
	}
	return s.member.Name + " (for " + s.user + ")"
}

// waitingMail is the mail a person sent a crew session that it has not
// read: the oldest of it, and how many more.
type waitingMail struct {
	seq  uint64
	from string
	more int
}

// mailWaiting is the unread mail in s's slice of its member's inbox whose
// sender is a user of this yard: a person waits on the session. Mail from
// another crew member, from the yard or from another yard is no person's
// wait. Where the inbox cannot be read there is none.
func (d *Dispatcher) mailWaiting(ctx context.Context, s *memberSession) waitingMail {
	var w waitingMail
	page, err := d.Store.InboxFor(ctx, s.member.Name, s.user, 0)
	if err != nil || page.Total == 0 {
		return w
	}
	users, err := d.Store.Users(ctx)
	if err != nil {
		return w
	}
	people := map[string]bool{}
	for _, u := range users {
		people[u.Name] = true
	}
	for _, e := range page.Events {
		if e.Kind != "mail" || store.FromOutside(e) || !people[e.Actor] {
			continue
		}
		if w.seq == 0 {
			w.seq, w.from = e.Seq, e.Actor
		} else {
			w.more++
		}
	}
	return w
}

// blockedPane is what the tell of a blocked session knows of it: the spell
// it is in (the seq it began at), the end of its pane or why that could not
// be read, and the mail of a person that waits.
type blockedPane struct {
	spell   uint64
	tail    string
	readErr error
	waiting waitingMail
}

// dialogCard is the card of s's blocked session: the question, the lines that
// say what it is about, and an option for each answer the pane numbers, then
// Restart. It recommends nothing: the yard does not know what the person
// would answer. A runner that cannot press a key offers no choices, since
// nothing could carry out the pick, and the card has Restart alone.
func dialogCard(s *memberSession, runner Runner, operator string, p blockedPane) (store.Ask, []choice) {
	question, choices := dialogChoices(p.tail)
	if _, ok := runner.(KeyPresser); !ok {
		choices = nil
	}
	ask := store.Ask{Question: s.asked() + dialogQuestion, To: operator}
	if question != "" {
		ask.Context = append(ask.Context, "The pane asks: "+question)
	}
	// Quoted, so that what the pane says reads as the pane's and not the yard's.
	var shown []string
	for _, l := range strings.Split(p.tail, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			shown = append(shown, "│ "+l)
		}
	}
	ask.Context = append(ask.Context, shown[max(0, len(shown)-dialogShown):]...)
	if len(shown) == 0 {
		// Not the error: it is herdr's own words, which the event of the tell
		// keeps for the operator, and a card is read more widely.
		why := "Its pane shows no text."
		if p.readErr != nil {
			why = "Its pane could not be read."
		}
		ask.Context = append(ask.Context, why)
	}
	if w := p.waiting; w.seq != 0 {
		line := fmt.Sprintf("mail %d from %s waits unread", w.seq, w.from)
		if w.more > 0 {
			line += fmt.Sprintf(", and %d more from people", w.more)
		}
		ask.Context = append(ask.Context, line)
	}
	pane := s.member.Name + "'s pane"
	if s.user != "" {
		pane += " for " + s.user
	}
	for _, c := range choices {
		ask.Options = append(ask.Options, store.AskOption{Label: c.text,
			Consequence: fmt.Sprintf("presses %s in %s", c.key, pane)})
	}
	// A blocked agent is never idle, so its restart waits out the handoff
	// grace: what yardr crew restart does, said as it is.
	grace := durationOr(s.member.HandoffGrace, defaultHandoffGrace)
	ask.Options = append(ask.Options, store.AskOption{Label: "Restart " + s.asked(),
		Consequence: fmt.Sprintf("starts a fresh session as %s does: once its agent is idle, or after its handoff grace of %s",
			s.restartCmd(), round(grace))})
	return ask, choices
}

// raiseDialogCard puts the card for s's blocked spell on its member's journal
// and keeps it on the session's handle, and answers its ask: 0 where no card
// stands. A card that could not be put, or kept, is none, and the tell goes
// out without it: the mail is what reaches the person away from the yard.
func (d *Dispatcher) raiseDialogCard(ctx context.Context, runner Runner, s *memberSession, operator string, p blockedPane) uint64 {
	ask, choices := dialogCard(s, runner, operator, p)
	seq, err := d.Store.AddAsk(ctx, s.member.Journal, ask, actor)
	if err != nil {
		d.Log.Warn("card for a blocked crew session", "crew", s.member.Name, "session", s.label(), "err", err)
		return 0
	}
	keys := ""
	for _, c := range choices {
		keys += c.key
	}
	if !d.markDialog(ctx, s, &dialogMark{journal: s.member.Journal, ask: seq, keys: keys, spell: p.spell}) {
		// Nothing would carry it, and a card nobody carries stands until the
		// operator finds it out: a pick would press nothing.
		_ = d.Store.TakeBackAsk(ctx, s.member.Journal, seq, "the yard could not keep track of this card", actor)
		return 0
	}
	return seq
}

// carryDialog takes the card m of s's session as far as it goes on this pass:
// the answer to it is acted on, and a card whose session has left its
// question is taken back. blocked says whether the session stands blocked
// now, and spell the seq its present spell began at, 0 where that is not
// known. It reports whether it acted on an answer, and the tell that follows
// then waits for the next pass.
func (d *Dispatcher) carryDialog(ctx context.Context, runner Runner, s *memberSession, m *dialogMark, blocked bool, spell uint64) bool {
	ra, err := d.dialogAsk(ctx, m)
	if err != nil {
		d.Log.Warn("read a blocked-dialog card", "crew", s.member.Name, "session", s.label(), "err", err)
		return false
	}
	if ra == nil {
		// No such ask: as good as taken back.
		d.markDialog(ctx, s, nil)
		return false
	}
	// Still at the question the card was put for: blocked, and in the spell
	// it was put in. A session that was answered and came back to a dialog
	// is at another question, which a pick of this card must not answer.
	here := blocked && spell == m.spell
	switch ra.State {
	case store.AskAnswered:
		d.answerDialog(ctx, runner, s, m, ra, here)
		return true
	case store.AskOpen, store.AskAside:
		if here && s.st.RestartRequested == "" {
			return false
		}
		// Answered in the pane, restarted, or another question since: nobody
		// is left to answer this one.
		if err := d.Store.TakeBackAsk(ctx, m.journal, m.ask, s.asked()+" is no longer at the question", actor); err != nil {
			// Answered since it was read, which the next pass acts on, or
			// the store cannot be reached: the mark stays.
			d.Log.Warn("take back a blocked-dialog card", "crew", s.member.Name, "session", s.label(), "err", err)
			return false
		}
	}
	// Taken back, or declined, or ended by whoever asked: the mark has
	// nothing to carry.
	d.markDialog(ctx, s, nil)
	return false
}

// dialogAsk reads the ask the card m names with its state and answer: nil
// where the journal has no such ask.
func (d *Dispatcher) dialogAsk(ctx context.Context, m *dialogMark) (*store.ResolvedAsk, error) {
	notes, err := d.Store.Notes(ctx, m.journal)
	if err != nil {
		return nil, err
	}
	for _, a := range store.ResolveAsks(notes, d.now()) {
		if a.Note.Seq == m.ask && a.AskErr == nil {
			return &a, nil
		}
	}
	return nil, nil
}

// answerDialog does what the person picked on the card m, once. here says
// whether the session still stands at the question the card was put for.
// A digit is pressed only into a pane that still shows the choices the card
// had; where it does not, nothing is pressed and the person is told, since a
// pick that went nowhere without a word would read as one that was carried
// out. An answered ask cannot be taken back, so that is all that is done.
//
// The mark goes before the key is pressed or the restart asked for, so that a
// pass that cannot clear it does nothing and tries again, and a pick is never
// carried out twice: a second digit pressed after the dialog was answered
// would land in the next one. A key that could not be pressed is therefore
// told, not tried again.
func (d *Dispatcher) answerDialog(ctx context.Context, runner Runner, s *memberSession, m *dialogMark, ra *store.ResolvedAsk, here bool) {
	n, by := 0, ""
	if ra.Current != nil {
		n, by = ra.Current.Answer.Option, ra.Current.Note.Author
	}
	pick, press, why := "none", "", "left to the yard, which answers no dialog by itself"
	switch {
	case n >= 1 && n <= len(m.keys):
		pick = m.keys[n-1 : n]
		var err error
		if why, err = d.dialogStands(ctx, runner, s, m, ra, here); err != nil {
			// The pane could not be read: nothing is pressed, and the next
			// pass asks again.
			d.Log.Warn("read the pane of a blocked-dialog pick", "crew", s.member.Name, "session", s.label(), "err", err)
			return
		}
		if why == "" {
			press = pick
		}
	case n == len(m.keys)+1:
		// You decide, which the store adds to every card, is the one after.
		pick, why = "restart", ""
	}
	if !d.markDialog(ctx, s, nil) {
		return
	}
	data := s.who(map[string]any{"ask": m.ask, "by": by, "pick": pick})
	switch {
	case press != "":
		if err := runner.(KeyPresser).PressKey(ctx, s.st.Handle, press); err != nil {
			d.Log.Warn("press a blocked-dialog pick", "crew", s.member.Name, "session", s.label(), "key", press, "err", err)
			why, data["error"] = "the key could not be pressed", err.Error()
		}
	case pick == "restart":
		if err := d.Store.RequestRestartFor(ctx, s.member.Name, s.user, "restarted from the blocked-dialog card", "", actor); err != nil {
			d.Log.Warn("restart from a blocked-dialog card", "crew", s.member.Name, "session", s.label(), "err", err)
			why, data["error"] = "the restart could not be asked for", err.Error()
		}
	}
	// The error is the event's own, held from whoever the store tells the rest
	// to (eventDataTold); the why is the yard's words.
	if pick != "restart" && pick != "none" {
		data["pressed"] = why == ""
	}
	if why != "" {
		data["why"] = why
		if pick != "none" {
			d.dialogUnfulfilled(ctx, s, by, why)
		}
	}
	if err := d.Store.LogDispatch(ctx, s.member.Journal, dialogAnswered, actor, data); err != nil {
		d.Log.Warn("blocked-dialog answer event", "crew", s.member.Name, "session", s.label(), "err", err)
	}
}

// dialogStands says why a digit cannot be pressed into the pane of s's
// session for the card m, "" where it can: the session still stands at the
// question, its runner presses keys, and its pane, read afresh since the pick
// may be minutes old, shows the choices the card's options name. An error is a
// pane that could not be read.
func (d *Dispatcher) dialogStands(ctx context.Context, runner Runner, s *memberSession, m *dialogMark, ra *store.ResolvedAsk, here bool) (string, error) {
	_, presses := runner.(KeyPresser)
	switch {
	case !here:
		return s.asked() + " is no longer at the question", nil
	case !presses:
		return "its runner cannot press a key", nil
	}
	tail, err := d.blockedTail(ctx, runner, s)
	if err != nil {
		return "", err
	}
	const moved = "its pane no longer shows the choices of the card"
	_, fresh := dialogChoices(tail)
	if len(fresh) != len(m.keys) || len(ra.Ask.Options) < len(fresh) {
		return moved, nil
	}
	for i, c := range fresh {
		if c.key != m.keys[i:i+1] || c.text != ra.Ask.Options[i].Label {
			return moved, nil
		}
	}
	return "", nil
}

// dialogUnfulfilled tells the person who picked on a card that the pick was
// not carried out, and why: the operator, where the answer is from another
// yard.
func (d *Dispatcher) dialogUnfulfilled(ctx context.Context, s *memberSession, by, why string) {
	to := by
	if to == "" || strings.Contains(to, "@") {
		to = d.operatorName(ctx)
	}
	if to == "" {
		return
	}
	text := fmt.Sprintf("Your pick on the card of %s was not carried out: %s.", s.asked(), why)
	if err := d.Store.Mail(ctx, to, text, actor); err != nil {
		d.Log.Warn("tell of a blocked-dialog pick that was not carried out", "crew", s.member.Name, "session", s.label(), "err", err)
	}
}

// takeBackOrphan takes back the open ask a of the daemon on the journal of r,
// which nothing carries: a led login's, whose daemon stopped, or a card whose
// session was replaced. A card some session of r still names is carried
// there, never taken back here: the sweep reads the crew as the pass began,
// and a card put since is on no handle it read.
func (d *Dispatcher) takeBackOrphan(ctx context.Context, r store.CrewMember, a store.ResolvedAsk) {
	why := daemonStoppedWhy
	if strings.HasSuffix(a.Ask.Question, dialogQuestion) {
		now, err := d.Store.GetCrew(ctx, r.Name)
		if err != nil {
			return
		}
		for _, user := range append([]string{""}, slices.Sorted(maps.Keys(now.Conversations))...) {
			if m := dialogMarkOf(now.Session(user).Handle); m != nil && m.ask == a.Note.Seq {
				return
			}
		}
		why = r.Name + " is no longer at the question"
	}
	_ = d.Store.TakeBackAsk(ctx, r.Journal, a.Note.Seq, why, actor)
}
