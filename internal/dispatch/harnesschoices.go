package dispatch

import (
	"os/exec"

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
	_, err := exec.LookPath(agents.Executable(kind))
	return err == nil
}

func (c loginChoice) label() string {
	h, _ := agents.Lookup(c.kind)
	if c.method == "" {
		return h.Label
	}
	return h.Label + ": " + c.method
}
