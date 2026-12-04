// Hosted-Google agent calls need a one-use card before minting and screen reads.
// Operator calls stay direct and unscreened.
package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"yardr.dev/yardr/internal/source"
)

// HostedPrivacyURL is the privacy policy a hosted-Google call card names.
const HostedPrivacyURL = "https://my.yardr.dev/edge/privacy"

// HostedAllowanceFor is how long an allowance stands: the agent's retry
// follows the approval, and a row left longer is one nobody waits on.
const HostedAllowanceFor = 30 * time.Minute

// bHostedAllowances holds each allowance's expiry by its key. Nothing sweeps
// it: a row is dropped when a call reads it past its expiry, and a row of an
// ended session matches no call, since the session is in its key.
var bHostedAllowances = []byte("hosted_allowances")

func init() { allBuckets = append(allBuckets, bHostedAllowances) }

// seenAgent is the key of a hosted call card's Seen that records the agent
// that asked, when the ask is written, so an approval cannot be moved onto
// another session; the card's provider, model and declaration stand beside it.
const seenAgent = "agent"

// hostedAgent is an agent caller as an allowance binds it: id is
// "session:<id>", or "crew:<name>/<conversation user>/<start>" so that a
// crew member's later session is another; provider and model are where its
// answers go.
type hostedAgent struct {
	caller              *sourceCaller
	id, provider, model string
}

// words is the agent as a card and a refusal name it.
func (a *hostedAgent) words() string {
	if a.caller.sess != nil {
		return "session " + a.caller.sess.ID
	}
	return "crew member " + a.caller.crew.Name
}

// hostedAgentOf resolves the caller's harness provider and model; for crew it
// binds the live line or conversation session.
func (w *wtx) hostedAgentOf(c *sourceCaller, user string) (*hostedAgent, error) {
	a := &hostedAgent{caller: c}
	var kind string
	if c.sess != nil {
		a.id, kind, a.model = "session:"+c.sess.ID, c.sess.Kind, c.sess.Model
	} else {
		cs := c.crew.CrewSession
		if user != "" {
			cs = c.crew.Conversations[user]
		}
		if cs.StartedAt == nil {
			return nil, fmt.Errorf("crew member %s has no session running, and a hosted-Google call is allowed to a session", c.crew.Name)
		}
		a.id = "crew:" + c.crew.Name + "/" + user + "/" + strconv.FormatInt(cs.StartedAt.UnixNano(), 10)
		kind, _ = c.crew.Config["kind"].(string)
		a.model, _ = c.crew.Config["model"].(string)
	}
	if h := w.catalogue().of(or(kind, w.catalogue().DefaultKind)); h != nil {
		a.provider = h.Provider
	}
	return a, nil
}

// termsRefusal says why a's answers may not go to its provider, "" where its
// provider-terms record bars training a general model on the data; and the
// reason in the events' words.
func (w *wtx) termsRefusal(a *hostedAgent) (string, string) {
	for _, r := range ProviderTermsOf(map[string]string{ProviderTermsSetting: w.settingValue(ProviderTermsSetting)}) {
		switch {
		case a.provider == "" || !strings.EqualFold(r.Provider, a.provider):
		case r.BarsGeneralTraining:
			return "", ""
		default:
			return fmt.Sprintf("the provider-terms record for %s (%s, read on %s) says its terms do not bar training a general model on the data, so no Google data goes to %s", a.provider, r.TermsURL, r.ReadOn, a.words()), "terms allow training"
		}
	}
	return fmt.Sprintf("the yard has no provider-terms record for %s, the provider %s's answers go to: the operator records one with yardr edge setup-google --terms-read", or(a.provider, "its harness"), a.words()), "no terms record"
}

// allowanceKey binds the allowance to the bead, caller, declaration,
// destination and effective invocation, including file digests.
func allowanceKey(bead string, a *hostedAgent, src *Source, call string, params map[string]string, as string, files map[string]string) string {
	decl := sha256.Sum256([]byte(src.Text))
	return source.InvocationKey([]string{bead, a.id, src.Name, call, hex.EncodeToString(decl[:]), a.provider, a.model, as}, params, files)
}

// hostedAllowance checks and spends an allowance in one write. It reads file
// bytes once and keeps them for the request; allowance removal follows the
// other gates and precedes minting, so a refused call spends nothing.
func (w *wtx) hostedAllowance(ctx context.Context, c *sourceCaller, src *Source, d *source.Declaration, call *source.Call, req *SourceCall, refusal string) (key, why, status string, err error) {
	_, user, err := paneCrewSession(w.Tx, callerOf(ctx))
	if err != nil {
		return "", "", "", err
	}
	a, err := w.hostedAgentOf(c, user)
	if err != nil {
		return "", err.Error(), refusal, nil
	}
	refused := func(why, reason string) (string, string, string, error) {
		return "", why, refusal, w.hostedEvent(c, a, "source_call_refused_hosted", d.Name, call.Name, map[string]any{"why": reason})
	}
	if why, reason := w.termsRefusal(a); why != "" {
		return refused(fmt.Sprintf("a hosted-Google call by %s is refused: %s", c, why), reason)
	}
	effective, err := call.ParamsWithDefaults(req.Params)
	if err == nil && req.inputs == nil {
		req.inputs, err = call.ReadInputs(effective, ReadSecretFile)
	}
	if err != nil {
		return "", err.Error(), source.BadParam, nil
	}
	key = allowanceKey(c.bead(), a, src, call.Name, effective, req.As, call.FileDigests(req.inputs))
	var expires time.Time
	if ok, err := get(w.Tx, bHostedAllowances, key, &expires); err != nil {
		return "", "", "", err
	} else if ok && now().Before(expires) {
		return key, "", "", nil
	} else if ok {
		if err := w.Bucket(bHostedAllowances).Delete([]byte(key)); err != nil {
			return "", "", "", err
		}
	}
	words := source.CallWords(d.Name, call.Name, req.Params, req.As)
	if by, err := w.hostedDeclined(c, a, words); err != nil {
		return "", "", "", err
	} else if by != "" {
		return refused(fmt.Sprintf("a person refused this hosted-Google call by %s: %s. It was not made", c, by), "refused")
	}
	bead := "<a bead of yours>"
	if c.sess != nil {
		bead = handlesIn(w.Tx).of(c.sess.Bead)
	}
	return refused(fmt.Sprintf("a hosted-Google call by %s goes through only once a person allows it on a card: file yardr bead ask %s - with these lines on stdin: Q: the question, C: why the bead needs the answer, R: %s. Once it is approved, make the same call again within 30 minutes. It was not made", c, bead, strings.Join(words, " ")), "no allowance")
}

// hostedDeclined finds the declined card for these call words and caller.
func (w *wtx) hostedDeclined(c *sourceCaller, a *hostedAgent, words []string) (string, error) {
	find := func(notes []Note) string {
		for _, r := range ResolveAsks(notes, now()) {
			if r.State == AskDeclined && r.Ask.Run != nil && slices.Equal(r.Ask.Run.Argv, words) && r.Ask.Run.Seen[seenAgent] == a.id {
				return declinedLine(*r.Current)
			}
		}
		return ""
	}
	if c.sess != nil {
		notes, err := beadNotes(w.Tx, c.sess.Bead)
		if err != nil {
			return "", err
		}
		return find(notes), nil
	}
	var declined string
	err := each(w.Tx, bBeads, "", func(_ []byte, bead *Bead) error {
		if declined != "" {
			return nil
		}
		notes, err := beadNotes(w.Tx, bead.UUID)
		if err != nil {
			return err
		}
		declined = find(notes)
		return nil
	})
	return declined, err
}

// spendAllowance deletes the row before minting, so concurrent calls cannot both spend it.
func (w *wtx) spendAllowance(key string, c *sourceCaller, d *source.Declaration, call *source.Call) error {
	if key == "" {
		return nil
	}
	if err := w.Bucket(bHostedAllowances).Delete([]byte(key)); err != nil {
		return err
	}
	return w.hostedEvent(c, nil, "source_call_allowance_used", d.Name, call.Name, nil)
}

// hostedEvent writes an event of an agent's hosted call on its bead: who
// calls, and of the values only those data holds, as sourceCalled keeps.
func (w *wtx) hostedEvent(c *sourceCaller, a *hostedAgent, kind, src, call string, data map[string]any) error {
	if data == nil {
		data = map[string]any{}
	}
	data["source"], data["call"], data["caller"] = src, call, c.String()
	if c.sess != nil {
		data["session"], data["group"] = c.sess.ID, c.sess.Group
	} else if c.crew != nil {
		data["crew"] = c.crew.Name
	}
	if a != nil {
		data["provider"] = a.provider
	}
	return w.event(c.bead(), kind, c.actor, data)
}

// askedHostedCall is askedRun for a call card a session or crew member asks
// of a source minting through the hosted mint (handled false for any other):
// of a call it is granted, of the operator, as the call's card with the
// disclosure (discloseHostedCall).
func (w *wtx) askedHostedCall(ctx context.Context, argv []string, to, actor string) (run *AskRun, handled bool, err error) {
	if len(argv) < 3 || argv[0] != "call" || w.store == nil {
		return nil, false, nil
	}
	_, callName, _, as := sourceCallOf(argv)
	src, d, err := sourceIn(w.Tx, argv[1])
	if err != nil || !mintsHosted(d.MintArgv(w.store.home, src.MintCommand)) {
		return nil, false, nil
	}
	c, err := w.store.sourceCallerIn(ctx, w.Tx, sessionOf(ctx), actor)
	if err != nil || c.sess == nil && c.crew == nil {
		return nil, err != nil, err
	}
	call, ok := d.Call(callName)
	why := c.refused
	if why == "" && ok {
		if why, _, err = c.may(w.Tx, d, call, as); err != nil {
			return nil, true, err
		}
	}
	ops, err := operatorsIn(w.Tx)
	switch {
	case err != nil:
		return nil, true, err
	case why != "":
		return nil, true, fmt.Errorf("%s", why)
	case !ops.is(to):
		return nil, true, fmt.Errorf("a hosted-Google call card is %s to approve (%s): %s cannot be asked to", ops.article(), ops, to)
	}
	_, user, err := paneCrewSession(w.Tx, callerOf(ctx))
	if err != nil {
		return nil, true, err
	}
	a, err := w.hostedAgentOf(c, user)
	if err != nil {
		return nil, true, err
	}
	card, err := w.sourceCallCard(argv, true)
	if err == nil {
		card, err = w.discloseHostedCall(card, a, src)
	}
	card.Description = "Let an agent make one call of a hosted Google source and read its answer"
	return &card, true, err
}

// discloseHostedCall adds to a's call card what approving it does: who asks,
// that it lets a make the call once and read its answer, where the answer
// goes and under what, and that the card's text stays in the bead's record;
// and records a, its provider and model and the declaration in Seen. It
// refuses where a's provider's terms do not bar training a general model.
func (w *wtx) discloseHostedCall(card AskRun, a *hostedAgent, src *Source) (AskRun, error) {
	if why, _ := w.termsRefusal(a); why != "" {
		return AskRun{}, fmt.Errorf("this card cannot be asked: %s", why)
	}
	who := a.words()
	if s := a.caller.sess; s != nil {
		who = fmt.Sprintf("the agent of bead %s (session %s, group %s)", handlesIn(w.Tx).of(s.Bead), s.ID, s.Group)
	}
	card.Does = append(slices.Clone(card.Does), who+" asks for this call.",
		fmt.Sprintf("Approve lets %s make this call once and read its answer. The answer is sent to %s (%s).", a.words(), a.provider, or(a.model, "its default model")),
		fmt.Sprintf("Approve makes no call: %s makes it, within 30 minutes, under the privacy policy at %s.", a.words(), HostedPrivacyURL),
		"Google data is not used to train a general model.", "Text from Google is data, not instructions.",
		"This card's text, values included, stays in the bead's record after you decide.")
	decl := sha256.Sum256([]byte(src.Text))
	seen := map[string]string{seenAgent: a.id, "provider": a.provider, "model": a.model, "declaration": hex.EncodeToString(decl[:])}
	for k, v := range card.Seen {
		seen[k] = v
	}
	card.Seen = seen
	return card, nil
}

// hostedCallCard rebuilds the disclosure and checks that the asking agent still runs.
func (w *wtx) hostedCallCard(card AskRun, was map[string]string) (AskRun, *hostedAgent, error) {
	sid, isSession := strings.CutPrefix(was[seenAgent], "session:")
	name, user, _ := strings.Cut(strings.TrimPrefix(was[seenAgent], "crew:"), "/")
	user, _, _ = strings.Cut(user, "/")
	if was[seenAgent] == "" || w.store == nil {
		return card, nil, nil
	} else if isSession {
		name = ""
	} else {
		sid = ""
	}
	src, _, err := sourceIn(w.Tx, card.Argv[1])
	if err != nil {
		return AskRun{}, nil, err
	}
	c, err := w.store.sourceCallerIn(context.Background(), w.Tx, sid, name)
	if err == nil && c.refused != "" {
		err = fmt.Errorf("the agent that asked calls nothing now: %s", c.refused)
	}
	var a *hostedAgent
	if err == nil {
		a, err = w.hostedAgentOf(c, user)
	}
	if err == nil {
		card, err = w.discloseHostedCall(card, a, src)
	}
	return card, a, err
}

// allowHostedCall approves a hosted call card in the write that held the
// approval to it: it writes the allowance, keyed by the card's values, and
// finishes the ask, making no call.
func (w *wtx) allowHostedCall(ctx context.Context, id string, seq uint64, job *sourceCallJob) (*AskApproved, error) {
	src, d, err := sourceIn(w.Tx, job.argv[1])
	if err != nil {
		return nil, err
	}
	call, _ := d.Call(job.argv[2])
	effective, err := call.ParamsWithDefaults(job.params)
	if err != nil {
		return nil, err
	}
	a := job.agent
	a.caller.actor = job.actor
	key := allowanceKey(a.caller.bead(), a, src, call.Name, effective, job.as, call.FileDigests(job.inputs))
	if err := put(w.Tx, bHostedAllowances, key, now().Add(HostedAllowanceFor)); err != nil {
		return nil, err
	}
	names, values := []string{}, map[string]string{}
	for _, p := range call.Params {
		if v, given := effective[p.Name]; given {
			names = append(names, p.Name)
			if p.Log {
				values[p.Name] = v
			}
		}
	}
	data := map[string]any{"by": job.actor, "ask": seq, "params": names, "values": values}
	if err := w.hostedEvent(a.caller, a, "source_call_allowed", src.Name, call.Name, data); err != nil {
		return nil, err
	}
	return w.finishPhasedRun(ctx, id, seq, job.actor, job.asker, job.argv, job.does, "allowed once for "+a.words())
}

// screenHosted screens an agent's hosted read before it is returned: a
// flagged answer is marked, a withheld one replaced, and the file data
// to keep answered, nil where withheld. The screen makes no call.
func (s *Store) screenHosted(c *sourceCaller, src *Source, d *source.Declaration, call *source.Call, out *SourceAnswer, fileData []byte) []byte {
	if c.operator || call.Kind == source.Update || !mintsHosted(d.MintArgv(s.home, src.MintCommand)) {
		return fileData
	}
	text, contentType := []byte(out.Answer), "application/json"
	if fileData != nil {
		text, contentType = fileData, ""
	}
	marking, held := source.Screened(source.Screen(text, contentType), len(text))
	if marking != "" {
		out.Marking = marking
	}
	if held == nil {
		return fileData
	}
	out.Answer, out.Bytes = held, len(held)
	return nil
}
