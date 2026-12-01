package dispatch

import (
	"cmp"
	"context"
	"math"
	"slices"

	"yardr.dev/yardr/internal/limits"
)

// What the daemon read of a provider's limits reaches the store as a
// limits_read event, because the process that serves ProviderStatus is the
// server, which holds none of the daemon's memory of them
// (limits_refresh.go). It is not one event for each run: a run is due every
// minute for each key and most answer what the one before did. An event is
// told where a person reading the windows would see a difference: the
// first answer since the daemon started, the plan, which windows there are,
// whether one is used up, when one resets, and how far one is used in steps
// of limitsReadBand points. What the store was told last is kept with the
// key's answer (limitsAnswer.told), under the lock the cache is, so a key
// is told again only by the daemon that started after it.

// limitsReadBand is the width, in points of used percent, of one step: a
// window that moves within one says nothing a person reading it would miss.
const limitsReadBand = 5

// noBand is the step of a window that says how far it is used in no number.
const noBand = math.MinInt

// limitsRead is an answer as limits_read tells it, kept to the facts whose
// change is worth an event; the event itself carries the report whole.
type limitsRead struct {
	plan string
	// unknown is why the provider gave no answer: the words of the failure,
	// "" for an answer.
	unknown string
	// windows are the report's, told apart by their model and label and in
	// that order, since a source whose command lists them from a map may
	// print them in another order each time.
	windows []limitsReadWindow
}

// limitsReadWindow is one window as limitsRead keeps it. It is comparable.
type limitsReadWindow struct {
	model, label string
	usedUp       bool
	// A reset is its exact instant; hasReset distinguishes no reset from the
	// Unix epoch, and the two parts keep it exact without a time zone.
	hasReset    bool
	resetSecond int64
	resetNano   int
	// band is how far it is used, as a step of limitsReadBand, or noBand.
	band int
}

// limitsReadOf is the answer a run came to, r, or the failure err where it
// has none, as limits_read keeps it.
func limitsReadOf(r *limits.Report, err error) limitsRead {
	if r == nil {
		if err == nil {
			return limitsRead{}
		}
		return limitsRead{unknown: err.Error()}
	}
	read := limitsRead{plan: r.Plan, windows: make([]limitsReadWindow, 0, len(r.Windows))}
	// A window that counts says how far it is used in two numbers
	// (quotaWindows), which one is not told apart from a percent; the
	// quota windows are one to each of r's, in order.
	quota := quotaWindows(r.Windows)
	for i, w := range r.Windows {
		fact := limitsReadWindow{model: w.Model, label: w.Label, usedUp: w.UsedUp(), band: noBand}
		if w.ResetsAt != nil {
			fact.hasReset = true
			fact.resetSecond = w.ResetsAt.Unix()
			fact.resetNano = w.ResetsAt.Nanosecond()
		}
		if p := quota[i].UsedPercent; p != nil {
			fact.band = int(math.Floor(*p / limitsReadBand))
		}
		read.windows = append(read.windows, fact)
	}
	slices.SortStableFunc(read.windows, func(a, b limitsReadWindow) int {
		if a.hasReset != b.hasReset {
			if a.hasReset {
				return 1
			}
			return -1
		}
		return cmp.Or(cmp.Compare(a.model, b.model), cmp.Compare(a.label, b.label),
			cmp.Compare(a.resetSecond, b.resetSecond), cmp.Compare(a.resetNano, b.resetNano), cmp.Compare(a.band, b.band))
	})
	return read
}

// same reports whether b says what a does: no event is told for it.
func (a limitsRead) same(b limitsRead) bool {
	return a.plan == b.plan && a.unknown == b.unknown && slices.Equal(a.windows, b.windows)
}

// tellLimitsRead logs a limits_read event for the answer a run of w came to
// (r, or err where it failed) when it differs from what the store was last
// told of w's key, and keeps it as told once the event is written, so that
// a write that failed is tried again by the next run. A source's own key is
// the machine's or a source's own, not a provider's, and a daemon that is
// stopping did not hear the provider out: neither is told.
//
// The two holds of the lock are not one, since the write is made outside
// it, as every run's is: the pass reads through it. A key is run once at a
// time and not again before its readers' age is out, which a write seldom
// outlasts, so nothing else tells the key between them. Where a write does,
// the next run tells what it finds against the memory as it stands, which
// can cost an event more than was needed.
func (d *Dispatcher) tellLimitsRead(ctx context.Context, w limitWant, r *limits.Report, err error) {
	if w.isSource || ctx.Err() != nil {
		return
	}
	read := limitsReadOf(r, err)
	d.limitsMu.Lock()
	told := d.limitsAsked[w.key].told
	d.limitsMu.Unlock()
	if told != nil && told.same(read) {
		return
	}
	// A failed run keeps no windows: it knows none, and the ones before it
	// are what ProviderStatus has from the event before.
	windows := []limits.Window{}
	if r != nil {
		windows = r.Windows
	}
	if err := d.Store.LogDispatch(ctx, "", "limits_read", actor, map[string]any{
		"source": w.answerer.Source, "provider": w.name, "login": limitsEnvScope(w.answerer.Env),
		"plan": read.plan, "windows": windows, "unknown": read.unknown,
	}); err != nil {
		if w.log != nil {
			w.log.Warn("limits_read event", "source", w.answerer.Source, "provider", w.name, "err", err)
		}
		return
	}
	d.limitsMu.Lock()
	if ans, ok := d.limitsAsked[w.key]; ok {
		ans.told = &read
		d.limitsAsked[w.key] = ans
	}
	d.limitsMu.Unlock()
}
