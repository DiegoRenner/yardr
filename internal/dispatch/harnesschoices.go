package dispatch

import (
	"slices"

	"yardr.dev/yardr/internal/agents"
)

// loginChoice is one option of the first ask: a kind, and one of its
// methods ("" for a kind with none), or its API key.
type loginChoice struct {
	kind, method string
	apiKey       bool
}

// loginChoices are the kinds the yard can lead a login of, each by method,
// and each by API key: installed here, with a login recipe or login_env.
func (d *Dispatcher) loginChoices() []loginChoice {
	var out []loginChoice
	for _, h := range agents.Harnesses {
		if !d.harnessInstalled(h.Kind) {
			continue
		}
		for _, way := range agents.LoginWays(h) {
			switch way {
			case apiKeyMethod:
				out = append(out, loginChoice{kind: h.Kind, method: apiKeyMethod, apiKey: true})
			case h.Label:
				out = append(out, loginChoice{kind: h.Kind})
			default:
				out = append(out, loginChoice{kind: h.Kind, method: way})
			}
		}
	}
	return out
}

func (d *Dispatcher) harnessInstalled(kind string) bool {
	if d.HarnessInstalled != nil {
		return d.HarnessInstalled(kind)
	}
	return agents.Installed(kind)
}

func (c loginChoice) label() string {
	h, _ := agents.Lookup(c.kind)
	if c.method == "" {
		return h.Label
	}
	return h.Label + ": " + c.method
}

// leadChoices are the options of l's first ask, in its order: every
// installed kind's for a crew seat (offerLogin), and the kind's own alone for
// a sign-in asked from Providers, which picks a way and never another kind.
func (d *Dispatcher) leadChoices(l *harnessLead) []loginChoice {
	choices := d.loginChoices()
	if l.seat.member != "" {
		return choices
	}
	return slices.DeleteFunc(choices, func(c loginChoice) bool { return c.kind != l.seat.kind })
}
