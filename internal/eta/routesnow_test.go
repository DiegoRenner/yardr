package eta_test

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/eta"
	"yardr.dev/yardr/internal/limits"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// Each link of a route is judged as the dispatcher would judge it now, from
// what the store holds: held by its condition with Choose's words, paused
// before its condition is read, unknown where nothing is held of a source it
// names, used up until its window resets, and a wait ends the chain. A source
// it names is judged by the last source_read the daemon told of it after it
// last started.
func TestRoutesNowJudgesEachLink(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := storetest.New(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := st.PutSource(ctx, "quokka.yaml", "name: quokka\nlimits:\n  command: [quokka-limits, \"{provider}\", --json]\n  kinds: { claude: anthropic, kimi: moonshot }\n", "jo")
	must(err)
	for _, g := range []store.Group{
		{Name: "builders", Runner: "herdr", Config: map[string]any{"kind": "claude"}, Limit: 2},
		{Name: "muse-builders", Runner: "herdr", Config: map[string]any{"kind": "claude"}, Limit: 2},
		{Name: "kimi-builders", Runner: "herdr", Config: map[string]any{"kind": "kimi"}, Limit: 2},
	} {
		must(st.PutGroup(ctx, g, "jo"))
	}
	_, err = st.SetGroup(ctx, "muse-builders", store.GroupEdit{Limit: new(int)}, "jo")
	must(err)
	for _, r := range []store.Route{
		{Stage: "new", Group: "builders", When: "Weekly<target+10", Else: []store.RouteGroup{{Name: "muse-builders"}}},
		{Stage: "review", Group: "builders", When: "machine.load<80"},
		{Stage: "land", Group: "kimi-builders", Else: []store.RouteGroup{{Name: store.RouteWait}}},
	} {
		_, err := st.AddRoute(ctx, r, "jo")
		must(err)
	}

	now := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	resets := now.Add(2 * time.Hour)
	used, target, full := 57.0, 37.9, 100.0
	answer := func(_, provider string) ([]limits.Window, string, bool) {
		switch provider {
		case "anthropic":
			return []limits.Window{{Label: "Weekly", UsedPercent: &used, TargetPercent: &target}}, "", true
		case "moonshot":
			return []limits.Window{{Label: "5h", UsedPercent: &full, ResetsAt: &resets}}, "", true
		}
		return nil, "", false
	}
	routes, err := eta.RoutesNowViaStore(ctx, st, answer, now)
	must(err)
	got := map[string][]eta.LinkNow{}
	for _, r := range routes {
		got[r.Stage] = r.Now
	}

	newNow := got["new"]
	if len(newNow) != 2 || newNow[0].Group != "builders" || newNow[0].State != eta.LinkHeld || !strings.Contains(newNow[0].Why, "Weekly") ||
		newNow[1] != (eta.LinkNow{Group: "muse-builders", State: eta.LinkPaused}) {
		t.Errorf("new: now = %+v, want builders held by Weekly, then muse-builders paused", newNow)
	}
	review := got["review"]
	if len(review) != 1 || review[0].Group != "builders" || review[0].State != eta.LinkUnknown || !strings.Contains(review[0].Why, "machine") {
		t.Errorf("review: now = %+v, want builders unknown, naming the machine it has no answer of", review)
	}
	land := got["land"]
	if len(land) != 2 || land[0].Group != "kimi-builders" || land[0].State != eta.LinkUsedUp || land[0].ResetsAt == nil || !land[0].ResetsAt.Equal(resets) ||
		land[1] != (eta.LinkNow{Group: store.RouteWait, State: eta.LinkWaits}) {
		t.Errorf("land: now = %+v, want kimi-builders used up until %s, then the wait", land, resets)
	}

	// With Weekly back under its target the first link takes, and nothing
	// after it is judged.
	used = 40
	routes, err = eta.RoutesNowViaStore(ctx, st, answer, now)
	must(err)
	for _, r := range routes {
		if r.Stage == "new" && !reflect.DeepEqual(r.Now, []eta.LinkNow{{Group: "builders", State: eta.LinkTakes}}) {
			t.Errorf("new, Weekly at 40%%: now = %+v, want builders takes alone", r.Now)
		}
	}

	// The review route names the machine: what the daemon told of it, as the
	// latest source_read of that source, judges it. None is unknown, in the
	// words it had before the daemon told any; a later one replaces an earlier,
	// another source's leaves it alone, a read that failed holds the link by its
	// words, and an answer from before the daemon last started is none.
	reviewNow := func() eta.LinkNow {
		t.Helper()
		routes, err := eta.RoutesNowViaStore(ctx, st, answer, now)
		must(err)
		for _, r := range routes {
			if r.Stage == "review" {
				if len(r.Now) != 1 {
					t.Fatalf("review: now = %+v, want one link", r.Now)
				}
				return r.Now[0]
			}
		}
		t.Fatal("no route of the review stage")
		return eta.LinkNow{}
	}
	tell := func(source, provider, unknown string, load float64) {
		t.Helper()
		windows := []limits.Window{}
		if unknown == "" {
			windows = append(windows, limits.Window{Label: "load", UsedPercent: &load})
		}
		must(st.LogDispatch(ctx, "", "source_read", "yard", map[string]any{
			"source": source, "provider": provider, "windows": windows, "unknown": unknown}))
	}
	none := eta.LinkNow{Group: "builders", State: eta.LinkUnknown,
		Why: "the limits of builders were not known: the yard keeps no answer of source machine to judge by"}
	for _, step := range []struct {
		what string
		tell func()
		want eta.LinkNow
	}{
		{"no source_read told", func() {}, none},
		{"the machine's load at 93%", func() { tell("machine", "machine", "", 93) },
			eta.LinkNow{Group: "builders", State: eta.LinkHeld, Why: "machine's load window is 93% used, the route asks under 80"}},
		{"the machine's load at 50% after it", func() { tell("machine", "machine", "", 50) },
			eta.LinkNow{Group: "builders", State: eta.LinkTakes}},
		{"another source's load at 99%", func() { tell("elsewhere", "elsewhere", "", 99) },
			eta.LinkNow{Group: "builders", State: eta.LinkTakes}},
		{"a read of the machine that failed", func() { tell("machine", "", "source machine: vm_stat: not found", 0) },
			eta.LinkNow{Group: "builders", State: eta.LinkHeld, Why: "source machine: vm_stat: not found"}},
		{"the daemon started after that read", func() {
			must(st.LogDispatch(ctx, "", "daemon_started", "yard", map[string]any{}))
		}, none},
		{"the machine's load at 93% again, told by the new daemon", func() { tell("machine", "machine", "", 93) },
			eta.LinkNow{Group: "builders", State: eta.LinkHeld, Why: "machine's load window is 93% used, the route asks under 80"}},
	} {
		step.tell()
		if got := reviewNow(); got != step.want {
			t.Errorf("review, %s: now = %+v, want %+v", step.what, got, step.want)
		}
	}
}
