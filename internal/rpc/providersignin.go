package rpc

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/store"
)

// providerSignIn is ProviderStep's sign_in: the yard's own ask how the kind
// signs in (agents.SignInAsk) on the providers journal, marked in its metadata
// (store.JournalLoginAskKey) for the daemon to lead as it leads a crew
// session's. One login runs per kind: one led already answers with its ask.
func providerSignIn(ctx context.Context, st *store.Store, h store.Harness, journal *store.Bead, actor string) (*providerStepResult, error) {
	if led, err := signInLed(ctx, st, h.Kind, journal); led != nil || err != nil {
		return led, err
	}
	if !agents.Installed(h.Kind) {
		return nil, fmt.Errorf("%s is not installed on the yard's machine, so it cannot sign in yet", h.Label)
	}
	if len(agents.LoginWays(h)) == 0 {
		return nil, fmt.Errorf("%s has no sign-in the yard can lead: its harness file names no login recipe and no login_env", h.Label)
	}
	journal, err := providersJournal(ctx, st, journal, h.Kind, "sign_in")
	if err != nil {
		return nil, err
	}
	ask := agents.SignInAsk(h, actor)
	ask.Context = append(ask.Context, "requested_by: "+actor, agents.ProviderStepMarker(h.Kind, "sign_in"))
	seq, err := st.AddAsk(ctx, journal.ID, ask, "yard")
	if err != nil {
		return nil, fmt.Errorf("provider step: file the provider card: %w", err)
	}
	mark := map[string]any{store.JournalLoginAskKey(h.Kind): map[string]any{"journal": journal.ID, "ask": seq, "step": "pick", "kind": h.Kind}}
	if _, err := st.UpdateBead(ctx, journal.ID, store.BeadPatch{Metadata: mark}, store.Expect{}, "yard"); err != nil {
		return nil, fmt.Errorf("provider step: mark the sign-in for the daemon: %w", err)
	}
	_ = st.LogDispatch(ctx, journal.ID, "login_led", "yard", map[string]any{"kind": h.Kind, "step": "asked", "ask": seq,
		"reason": fmt.Sprintf("%s asked from Providers to sign %s in: the yard asked how (ask %d)", actor, h.Label, seq)})
	return &providerStepResult{Bead: journal.ID, Ask: seq}, nil
}

// signInLed is the ask of the sign-in of kind the yard leads now, or nil: by
// the providers journal's mark of the kind, or a live crew session's, each
// standing from the lead's first ask to its end. Only an ask the yard wrote
// counts: any agent may write a bead's metadata. Marks are read back as JSON.
func signInLed(ctx context.Context, st *store.Store, kind string, journal *store.Bead) (*providerStepResult, error) {
	var marks []map[string]any
	if journal != nil {
		m, _ := journal.Metadata[store.JournalLoginAskKey(kind)].(map[string]any)
		marks = append(marks, map[string]any{"journal": journal.ID, "ask": m["ask"], "step": m["step"], "kind": m["kind"]})
	}
	crew, err := st.Crew(ctx)
	if err != nil {
		return nil, fmt.Errorf("provider step: read the crew: %w", err)
	}
	for _, r := range crew {
		for _, s := range append([]store.CrewSession{r.CrewSession}, slices.Collect(maps.Values(r.Conversations))...) {
			if m, _ := s.Handle[store.HarnessLoginAskKey].(map[string]any); s.Live() && m != nil && m["kind"] == kind {
				marks = append(marks, m)
			}
		}
	}
	for _, m := range marks {
		bead, _ := m["journal"].(string)
		seq, _ := m["ask"].(float64)
		notes, err := st.Notes(ctx, bead)
		if err != nil {
			return nil, fmt.Errorf("provider step: read the sign-in's journal: %w", err)
		}
		valid := slices.ContainsFunc(notes, func(n store.Note) bool { return n.Seq == uint64(seq) && n.Author == "yard" })
		if bead == "yard-providers" {
			valid = agents.IsProviderSignInAsk(kind, m, notes)
		}
		if valid {
			return &providerStepResult{Bead: bead, Ask: uint64(seq)}, nil
		}
	}
	return nil, nil
}
