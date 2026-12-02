package rpc

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/limits"
	"yardr.dev/yardr/internal/store"
)

// providerStatusEvents is how many of the latest events of a kind
// ProviderStatus reads for what it says of the log: the log keeps more, and
// a provider or a kind that none of the latest events of its kind names is
// not said.
const providerStatusEvents = 500

// providerStatus answers ProviderStatus from the store alone: the sources'
// declarations, the groups and the events the daemon and its sessions
// logged. It runs no agent and no limits command, so a client may ask as
// often as it likes, where Providers runs the installed agents.
func providerStatus(ctx context.Context, st *store.Store) (*ProviderStatusBoard, error) {
	var board ProviderStatusBoard
	var err error
	if board.Limits, err = providerLimits(ctx, st); err != nil {
		return nil, err
	}
	if board.Kinds, err = providerKinds(ctx, st); err != nil {
		return nil, err
	}
	if board.Paused, err = providerPaused(ctx, st); err != nil {
		return nil, err
	}
	if board.SignedOut, err = providerSignedOut(ctx, st); err != nil {
		return nil, err
	}
	return &board, nil
}

// eventString is the string the event's data holds under key, "" for none.
func eventString(e store.Event, key string) string {
	s, _ := e.Data[key].(string)
	return s
}

// providerLimits is the latest limits_read event for each provider and
// login of a source, in that order, less the logins the daemon did not carry
// when it last started and has told nothing of since: one it no longer reads
// gets no more events, and its last answer would stand until others pushed it
// out.
func providerLimits(ctx context.Context, st *store.Store) ([]ProviderLimits, error) {
	events, err := st.EventsOfKind(ctx, "limits_read", providerStatusEvents)
	if err != nil {
		return nil, err
	}
	start, err := store.LastDaemonStartEvent(ctx, st)
	if err != nil {
		return nil, err
	}
	carried := startLogins(start)
	latest := map[[3]string]ProviderLimits{}
	for _, e := range events { // oldest first: a later event of a key replaces the earlier
		row := ProviderLimits{
			Source: eventString(e, "source"), Provider: eventString(e, "provider"), Login: eventString(e, "login"),
			At: e.At, Plan: eventString(e, "plan"), Windows: eventWindows(e.Data["windows"]), Unknown: eventString(e, "unknown"),
		}
		if carried != nil && e.Seq < start.Seq && !slices.Contains(carried, row.Login) {
			continue
		}
		latest[[3]string{row.Source, row.Provider, row.Login}] = row
	}
	out := make([]ProviderLimits, 0, len(latest))
	for _, row := range latest {
		out = append(out, row)
	}
	slices.SortFunc(out, func(a, b ProviderLimits) int {
		return cmp.Or(cmp.Compare(a.Source, b.Source), cmp.Compare(a.Provider, b.Provider), cmp.Compare(a.Login, b.Login))
	})
	return out, nil
}

// startLogins is the logins a start event says the daemon carries, nil for no
// start, a daemon from before it said so, or a list with a non-string entry:
// when the event cannot say which logins were carried, ProviderStatus leaves
// every row in.
func startLogins(start *store.Event) []string {
	if start == nil {
		return nil
	}
	b, err := json.Marshal(start.Data["logins"])
	if err != nil {
		return nil
	}
	var values []any
	if err := json.Unmarshal(b, &values); err != nil || values == nil {
		return nil
	}
	carried := make([]string, len(values))
	for i, value := range values {
		login, ok := value.(string)
		if !ok {
			return nil
		}
		carried[i] = login
	}
	return carried
}

// eventWindows is the windows an event carries, as the store gives them
// back: JSON decoded to what a map holds. None, or what is no list of
// windows, is no windows.
func eventWindows(v any) []limits.Window {
	var out []limits.Window
	if b, err := json.Marshal(v); err != nil || json.Unmarshal(b, &out) != nil {
		out = nil
	}
	if out == nil {
		out = []limits.Window{}
	}
	return out
}

// providerKinds says, for each harness kind in display order, which source
// and provider answer for it, as the daemon resolves a kind: from what the
// sources declare, without asking any. The home an answerer runs its
// command in is no part of that, and nothing is run, so none is given.
func providerKinds(ctx context.Context, st *store.Store) ([]ProviderKindSource, error) {
	as, err := limits.Answerers(ctx, st, "")
	if err != nil {
		return nil, err
	}
	out := make([]ProviderKindSource, 0, len(agents.Harnesses))
	for _, h := range agents.Harnesses {
		row := ProviderKindSource{Kind: h.Kind}
		if a, name, ok := limits.Resolve(as, h.Kind, ""); ok {
			row.Source, row.Provider = a.Source, name
		} else {
			row.Unknown = (&limits.NoSource{Kind: h.Kind}).Error()
		}
		out = append(out, row)
	}
	return out, nil
}

// providerPaused is each group that starts agents and has a limit of 0,
// which claims no bead until it is raised, with the kind its agents are.
func providerPaused(ctx context.Context, st *store.Store) ([]PausedGroup, error) {
	settings, err := st.Settings(ctx)
	if err != nil {
		return nil, err
	}
	def := settings[store.DefaultKindSetting]
	groups, err := st.Groups(ctx)
	if err != nil {
		return nil, err
	}
	out := []PausedGroup{}
	for _, g := range groups {
		if g.Limit != 0 || !g.StartsAgents(def) {
			continue
		}
		kind := g.Kind(def)
		if kind == "" {
			kind = agents.DefaultKind
		}
		out = append(out, PausedGroup{Group: g.Name, Kind: kind, PausedLimit: g.PausedLimit})
	}
	return out, nil
}

// providerSignedOut is each kind whose latest session_harness_error of the
// reason not_logged_in is later than its latest login_led that logged it in
// (the step logged_in, a login the yard led, or logged_in_elsewhere, one made
// outside it), by kind. The order of events is their seq, which no two share,
// where their times may.
func providerSignedOut(ctx context.Context, st *store.Store) ([]SignedOutKind, error) {
	rows, err := st.SignedOutKinds(ctx, providerStatusEvents)
	if err != nil {
		return nil, err
	}
	out := []SignedOutKind{}
	for _, row := range rows {
		out = append(out, SignedOutKind{Kind: row.Kind, At: row.At, Crew: row.Crew, Group: row.Group})
	}
	slices.SortFunc(out, func(a, b SignedOutKind) int { return cmp.Compare(a.Kind, b.Kind) })
	return out, nil
}
