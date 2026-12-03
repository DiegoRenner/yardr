package eta

import (
	"cmp"
	"context"
	"encoding/json"
	"time"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/limits"
	"yardr.dev/yardr/internal/store"
)

// RouteNow is a route as Routes answers it: the route, and what each link of
// its chain would do with a bead were the yard to judge it now.
type RouteNow struct {
	store.Route
	Now []LinkNow `json:"now,omitempty"`
}

// LinkNow is one link of a route's chain as judged now. State is one of the
// Link* constants; Why is Choose's words for a link held or unknown, and
// ResetsAt the reset the provider gave for the window that holds it.
type LinkNow struct {
	Group    string     `json:"group"`
	State    string     `json:"state"`
	Why      string     `json:"why,omitempty"`
	ResetsAt *time.Time `json:"resets_at,omitempty"`
}

// The states of a link (LinkNow.State).
const (
	LinkTakes   = "takes"
	LinkHeld    = "held"
	LinkPaused  = "paused"
	LinkUsedUp  = "used_up"
	LinkUnknown = "unknown"
	LinkWaits   = "waits"
)

// ProviderAnswer is what the store last holds of a source's provider limits,
// as the daemon told it: the windows of its last read, or why that read knew
// none. ok is false where nothing is held.
type ProviderAnswer func(source, provider string) (windows []limits.Window, unknown string, ok bool)

// RoutesNowViaStore is every route with its chain judged at now, as the
// dispatcher judges it (store.Route.ChooseAt), from what the store already
// holds: answer for a provider's windows, the source_read events for a
// source's own, the groups and the settings. It runs no limits command and
// starts nothing. A group paused (limit 0, as ProviderStatus has it) is
// paused before its condition is judged, and the chain goes on past it as the
// dispatcher's claim does. A group at its limit or with its runtime down is
// not judged: that is capacity, not the route.
func RoutesNowViaStore(ctx context.Context, st store.API, answer ProviderAnswer, now time.Time) ([]RouteNow, error) {
	routes, err := st.Routes(ctx)
	if err != nil {
		return nil, err
	}
	list, err := st.Groups(ctx)
	if err != nil {
		return nil, err
	}
	settings, err := st.Settings(ctx)
	if err != nil {
		return nil, err
	}
	as, err := limits.Answerers(ctx, st, "")
	if err != nil {
		return nil, err
	}
	reads, err := sourceReads(ctx, st)
	if err != nil {
		return nil, err
	}
	def := settings[store.DefaultKindSetting]
	groups := make(map[string]store.Group, len(list))
	for _, g := range list {
		groups[g.Name] = g
	}
	j := linkJudge{now: now, groups: groups, def: def, as: as, answer: answer, sources: reads}
	out := make([]RouteNow, 0, len(routes))
	for _, r := range routes {
		out = append(out, RouteNow{Route: r, Now: j.chain(r)})
	}
	return out, nil
}

// sourceReadEvents is how many of the latest source_read events
// RoutesNowViaStore reads: the log keeps more, and a source none of them names
// is judged as one the daemon has told nothing of.
const sourceReadEvents = 200

// sourceRead is what the daemon last told of a source's own answer: the
// provider the report named and its windows, or why it gave none.
type sourceRead struct {
	provider string
	windows  []limits.Window
	unknown  string
}

// sourceReads is the latest source_read event of each source that the daemon
// told after it last started. An older one is what a daemon that is gone read
// of a machine that has moved since, so it counts as none; the new daemon
// tells each source it reads again, as the first answer it has.
func sourceReads(ctx context.Context, st store.API) (map[string]sourceRead, error) {
	events, err := st.EventsOfKind(ctx, "source_read", sourceReadEvents)
	if err != nil {
		return nil, err
	}
	start, err := store.LastDaemonStartEvent(ctx, st)
	if err != nil {
		return nil, err
	}
	out := map[string]sourceRead{}
	for _, e := range events { // oldest first: a later event of a source replaces the earlier
		name, _ := e.Data["source"].(string)
		if name == "" || (start != nil && e.Seq < start.Seq) {
			continue
		}
		read := sourceRead{windows: eventWindows(e.Data["windows"])}
		read.provider, _ = e.Data["provider"].(string)
		read.unknown, _ = e.Data["unknown"].(string)
		out[name] = read
	}
	return out, nil
}

// eventWindows is the windows an event carries, as the store gives them back:
// JSON decoded to what a map holds. None, or what is no list of windows, is no
// windows. It is rpc's reading of a limits_read event's windows, which this
// package cannot call, since rpc imports it.
func eventWindows(v any) []limits.Window {
	var out []limits.Window
	if b, err := json.Marshal(v); err != nil || json.Unmarshal(b, &out) != nil {
		return nil
	}
	return out
}

// linkJudge judges the links of routes against one read of the store.
type linkJudge struct {
	now     time.Time
	groups  map[string]store.Group
	def     string
	as      []limits.Answerer
	answer  ProviderAnswer
	sources map[string]sourceRead
}

// chain is r's links judged in order, up to the one that takes the bead or
// cannot be judged, the wait, or the chain's end.
func (j linkJudge) chain(r store.Route) []LinkNow {
	// A route that names no group that starts agents, and no condition, is
	// not gated: its first group takes the bead, and nothing is read.
	quota := j.quota
	if !r.Gated(j.groups, j.def) {
		quota = nil
	}
	var out []LinkNow
	for _, rg := range r.Groups() {
		if rg.Name == store.RouteWait {
			return append(out, LinkNow{Group: rg.Name, State: LinkWaits})
		}
		if g, ok := j.groups[rg.Name]; ok && g.Limit == 0 && g.StartsAgents(j.def) {
			out = append(out, LinkNow{Group: rg.Name, State: LinkPaused})
			continue
		}
		// The link alone, so that each is judged with Choose's own words,
		// whether or not the links before it were paused.
		c := store.Route{Group: rg.Name, When: rg.When}.ChooseAt(j.now, quota, j.model)
		switch {
		case c.Group != "" && c.Unknown != "":
			return append(out, LinkNow{Group: rg.Name, State: LinkUnknown, Why: c.Unknown})
		case c.Group != "":
			return append(out, LinkNow{Group: rg.Name, State: LinkTakes})
		}
		for _, p := range c.Passed {
			l := LinkNow{Group: p.Group, State: LinkHeld, Why: p.Reason, ResetsAt: p.ResetsAt}
			if j.usedUp(rg.Name, p.ResetsAt) {
				l.State = LinkUsedUp
			}
			out = append(out, l)
		}
	}
	return out
}

// model is the group's configured model: no bead is given, so a per-model
// window counts for the model the group starts with by default.
func (j linkJudge) model(group string) string {
	m, _ := j.groups[group].Config["model"].(string)
	return m
}

// provider is the provider the agents of group burn, as the daemon resolves
// it from the group's kind and provider setting; ok is false for a group that
// starts no agents, or one no source answers for.
func (j linkJudge) provider(group string) (string, string, bool) {
	g, known := j.groups[group]
	if !known || !g.StartsAgents(j.def) {
		return "", "", false
	}
	kind := g.Kind(j.def)
	if kind == "" {
		kind = agents.DefaultKind
	}
	setting, _ := g.Config["provider"].(string)
	a, name, ok := limits.Resolve(j.as, kind, setting)
	return a.Source, name, ok
}

// quota is what the store holds of a group's provider, or of a source, as a
// condition reads it. Nothing held is an answer on its way (Pending): a
// named comparison it cannot show is unknown, not failed, since the daemon
// would ask before it judged. A source's own answer is the one the daemon last
// told as a source_read event, as a provider's is its last limits_read. A
// failed read is a remembered failure.
func (j linkJudge) quota(group, source string) store.Quota {
	if source != "" {
		read, ok := j.sources[source]
		switch {
		case !ok:
			return store.Quota{Unknown: "the yard keeps no answer of source " + source + " to judge by", Pending: true}
		case read.unknown != "":
			return store.Quota{Provider: cmp.Or(read.provider, source), Unknown: read.unknown}
		}
		return store.Quota{Provider: read.provider, Windows: quotaWindows(read.windows)}
	}
	g, known := j.groups[group]
	if !known || !g.StartsAgents(j.def) {
		return store.Quota{}
	}
	sourceName, name, ok := j.provider(group)
	if !ok {
		return store.Quota{Unknown: "no source answers for the provider of group " + group}
	}
	windows, unknown, ok := j.answer(sourceName, name)
	switch {
	case !ok:
		return store.Quota{Provider: name, Unknown: "the yard has not read the limits of " + name + " yet", Pending: true}
	case unknown != "":
		return store.Quota{Provider: name, Unknown: unknown}
	}
	return store.Quota{Provider: name, Windows: quotaWindows(windows)}
}

// usedUp reports whether the window that holds group is used up until a reset
// still ahead: one of its provider's windows at 100% that resets at resets.
func (j linkJudge) usedUp(group string, resets *time.Time) bool {
	if resets == nil || !resets.After(j.now) {
		return false
	}
	source, name, ok := j.provider(group)
	if !ok {
		return false
	}
	windows, _, _ := j.answer(source, name)
	for _, w := range quotaWindows(windows) {
		if w.UsedPercent != nil && *w.UsedPercent >= 100 && w.ResetsAt != nil && w.ResetsAt.Equal(*resets) {
			return true
		}
	}
	return false
}

// quotaWindows is windows as a route's condition reads them, as the
// dispatcher hands them to Choose: a provider that counts instead says the
// share in two numbers.
func quotaWindows(windows []limits.Window) []store.QuotaWindow {
	var out []store.QuotaWindow
	for _, w := range windows {
		qw := store.QuotaWindow{Label: w.Label, Model: w.Model, UsedPercent: w.UsedPercent, TargetPercent: w.TargetPercent, ResetsAt: w.ResetsAt}
		if qw.UsedPercent == nil && w.Used != nil && w.Limit != nil && *w.Limit > 0 {
			p := float64(*w.Used) * 100 / float64(*w.Limit)
			qw.UsedPercent = &p
		}
		out = append(out, qw)
	}
	return out
}
