// ProviderStep's cards have no terminal twin: group set has no --limit card,
// and the harness owns its logout. They are registered here because runask.go
// is at its ceiling.
package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

const providerUse, harnessLogoutUse = "yardr provider off|on <kind>", "yardr harness logout <kind>"

func init() {
	runList = append(runList, runCommand{
		words:       []string{"provider"},
		use:         providerUse,
		description: "Pause every group of a harness kind, or give each paused one its limit back",
		parse: func(rest []string) ([]string, error) {
			if len(rest) != 2 || (rest[0] != "off" && rest[0] != "on") {
				return nil, fmt.Errorf("--run takes %s: off or on, then one harness kind", providerUse)
			}
			return rest, nil
		},
		card:  (*wtx).providerCard,
		stale: (*wtx).providerStale,
		weigh: providerWeight,
		run:   runProvider,
	}, runCommand{
		words:       []string{"harness", "logout"},
		use:         harnessLogoutUse,
		description: "Remove a harness's sign-in from the yard: its API key and its own login",
		parse: func(rest []string) ([]string, error) {
			if len(rest) != 1 {
				return nil, fmt.Errorf("--run takes %s: one harness kind, not %d words", harnessLogoutUse, len(rest))
			}
			return rest, nil
		},
		card:  (*wtx).harnessLogoutCard,
		stale: (*wtx).providerStale,
		weigh: harnessLogoutWeight,
		run:   runHarnessLogout,
	})
}

// ProviderTurn does the step off, on or remove of kind at once, as the
// operator's paired device makes it, and files no card: it is the card's own
// write, so each refusal is the card's one line and the answer is what its
// approval answers. A sign-in is taken away by whoever may give one, and the
// pane a call comes from is its actor, not the name the call gives.
func (s *Store) ProviderTurn(ctx context.Context, kind, step, actor string) (done string, err error) {
	err = s.writeVia(ctx, func(w *wtx) error {
		actor, err := paneAuthor(w.Tx, callerOf(ctx), actor)
		if err != nil {
			return err
		}
		switch step {
		case "off", "on":
			done, err = runProvider(ctx, w, []string{"provider", step, kind}, actor, nil)
		case "remove":
			if err = w.may(ctx, actor, ActGiveHarnessKey, Object{Kind: KindHarness, Name: kind, Does: "remove the sign-in of " + kind}); err == nil {
				done, err = runHarnessLogout(ctx, w, []string{"harness", "logout", kind}, actor, nil)
			}
		default:
			err = fmt.Errorf("a provider is turned off or on, or its sign-in removed, not %q", step)
		}
		return err
	})
	return done, err
}

// providerGroups are the herdr groups that run kind, by their own kind or the
// yard's default_kind, or the one line why step (off, on or remove) is not
// for kind now. A kind with no group is off.
func (w *wtx) providerGroups(kind, step string) ([]Group, error) {
	label := w.catalogue().label(kind)
	if label == "" {
		return nil, fmt.Errorf("unknown harness kind %q", kind)
	}
	var groups []Group
	var crew []string
	paused := 0
	if err := each(w.Tx, bGroups, "", func(_ []byte, g *Group) error {
		k, err := w.kindOf(g.Config)
		if err == nil && g.Runner == "herdr" && k == kind {
			groups = append(groups, *g)
			if g.Limit == 0 {
				paused++
			}
		}
		return err
	}); err != nil {
		return nil, err
	}
	if err := each(w.Tx, bCrew, "", func(_ []byte, c *CrewMember) error {
		k, err := w.kindOf(c.Config)
		if err == nil && c.Runner == "herdr" && k == kind {
			crew = append(crew, c.Name)
		}
		return err
	}); err != nil {
		return nil, err
	}
	switch {
	case len(crew) > 0 && step != "on":
		return nil, fmt.Errorf("%s is run by crew %s: move them to another harness first", label, strings.Join(crew, ", "))
	case step == "remove" && paused < len(groups):
		return nil, fmt.Errorf("%s is on: turn it off first", label)
	case len(groups) == 0 && step != "remove":
		//lint:ignore ST1005 Providers shows the line to the person as a sentence
		return nil, fmt.Errorf("No group runs %s: %s", label, or(map[string]string{"off": "nothing to turn off"}[step], "make one in Build"))
	case step == "off" && paused == len(groups):
		return nil, fmt.Errorf("%s is off already", label)
	case step == "on" && paused == 0:
		return nil, fmt.Errorf("%s is on already", label)
	}
	return groups, nil
}

// providerLimit is the limit provider off or on leaves g with, and whether
// on gives it 1 because nothing was remembered.
func providerLimit(g Group, on bool) (limit int, none bool) {
	switch {
	case !on:
		return 0, false
	case g.Limit != 0:
		return g.Limit, false
	case g.PausedLimit > 0:
		return g.PausedLimit, false
	}
	return 1, true
}

// providerCard names each group the card changes, with its limit now and after.
func (w *wtx) providerCard(argv []string, _ bool) (AskRun, error) {
	on, kind := argv[1] == "on", argv[2]
	groups, err := w.providerGroups(kind, argv[1])
	if err != nil {
		return AskRun{}, err
	}
	does := []string{fmt.Sprintf("Pauses every group of %s, each remembering the limit it has, so that none starts a session.", w.catalogue().label(kind))}
	back := "yardr provider on " + kind
	if on {
		does[0], back = fmt.Sprintf("Gives each paused group of %s the limit it had before it was turned off.", w.catalogue().label(kind)), "yardr provider off "+kind
	}
	var fingerprint []any
	for _, g := range groups {
		fingerprint = append(fingerprint, g.Name, g.Limit, g.PausedLimit)
		limit, none := providerLimit(g, on)
		if limit == g.Limit {
			continue
		}
		line := fmt.Sprintf("group %s: limit %d now, %d after", g.Name, g.Limit, limit)
		if none {
			line += ", nothing remembered"
		}
		does = append(does, line+".")
	}
	return AskRun{Argv: argv, Does: does, Back: back, BackBy: "only the operator",
		Seen: map[string]string{strings.Join(argv, " "): seen(fingerprint...)}}, nil
}

// providerStale is both rows' stale: Seen holds what the card was drawn from.
func (w *wtx) providerStale(seq uint64, was, now AskRun) error {
	if key := strings.Join(was.Argv, " "); was.Seen[key] != now.Seen[key] {
		changed := "its groups or limits"
		if was.Argv[0] == "harness" {
			changed = "its key file or logout"
		}
		return fmt.Errorf("ask %d was written when %s stood otherwise: %s changed since. %s", seq, w.catalogue().label(was.Argv[len(was.Argv)-1]), changed, nothingRan)
	}
	return staleCard(seq, was, now)
}

// providerWeight weighs on, whose groups start sessions again; off is routine.
func providerWeight(_ *wtx, run AskRun) ([]AskWeight, error) {
	if run.Argv[1] != "on" {
		return nil, nil
	}
	return []AskWeight{weighs(WeightCode, fmt.Sprintf("the paused groups of %s, whose sessions the yard starts again as each group shows", run.Argv[2]))}, nil
}

// runProvider writes every group of the kind the card changes, in the one
// write of an approval or of ProviderTurn, through putGroup with the limit
// named: off remembers the limit it pauses from, and on clears what it gave back.
func runProvider(ctx context.Context, w *wtx, argv []string, actor string, _ *approvedOn) (string, error) {
	on := argv[1] == "on"
	groups, err := w.providerGroups(argv[2], argv[1])
	if err != nil {
		return "", err
	}
	var lines []string
	for _, g := range groups {
		was := g.Limit
		if g.Limit, _ = providerLimit(g, on); g.Limit == was {
			continue
		}
		g.PausedLimit = was
		if on {
			g.PausedLimit = 0
		}
		if err := putGroup(ctx, w, &g, actor, true); err != nil {
			return "", err
		}
		lines = append(lines, fmt.Sprintf("group %s: limit %d -> %d", g.Name, was, g.Limit))
	}
	return strings.Join(lines, "\n"), nil
}

// harnessLogout holds the remove card to the operator's key file and the
// harness's installed logout, after checking that the kind is off.
func (w *wtx) harnessLogout(kind string) (file string, there bool, logout []string, err error) {
	if _, err := w.providerGroups(kind, "remove"); err != nil {
		return "", false, nil, err
	}
	operator, err := operatorIn(w.Tx)
	if err == nil {
		file, err = HarnessKeyFile(w.storeHome(), kind, operator)
	}
	if err != nil {
		return "", false, nil, err
	}
	info, statErr := os.Lstat(file)
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return "", false, nil, fmt.Errorf("stat harness key file %s: %w", file, statErr)
	}
	if statErr == nil && !info.Mode().IsRegular() {
		return "", false, nil, fmt.Errorf("harness key file %s is not a regular file", file)
	}
	if h := w.catalogue().of(kind); h.Logout != nil && len(h.Logout.Argv) > 0 {
		if path, err := exec.LookPath(w.catalogue().Executable(kind)); err == nil {
			logout = append([]string{path}, h.Logout.Argv...)
		}
	}
	return file, statErr == nil, logout, nil
}

func (w *wtx) harnessLogoutCard(argv []string, _ bool) (AskRun, error) {
	file, there, logout, err := w.harnessLogout(argv[2])
	if err != nil {
		return AskRun{}, err
	}
	label := w.catalogue().label(argv[2])
	does := []string{fmt.Sprintf("Removes %s's sign-in from the yard. Its groups stay paused, and %s stays installed.", label, label),
		fmt.Sprintf("The operator has no %s API key file (%s): nothing to delete.", label, file),
		fmt.Sprintf("Runs no logout: %s is not installed on the yard's machine, or its harness file names none.", label)}
	if there {
		does[1] = fmt.Sprintf("Deletes the operator's %s API key file %s.", label, file)
	}
	if logout != nil {
		does[2] = fmt.Sprintf("Runs %s on the yard's machine, which signs %s out of its own login there.", strings.Join(logout, " "), label)
	}
	return AskRun{Argv: argv, Does: does, Seen: map[string]string{strings.Join(argv, " "): seen(file, there, logout)}}, nil
}

// harnessLogoutWeight is outside: the yard's machine is changed for good.
func harnessLogoutWeight(_ *wtx, run AskRun) ([]AskWeight, error) {
	return []AskWeight{weighs(WeightOutside, fmt.Sprintf("the sign-in of %s on the yard's machine, its API key file and its own login", run.Argv[2]))}, nil
}

// runHarnessLogout runs the sign-out, approved or ProviderTurn's, and returns its result.
func runHarnessLogout(ctx context.Context, w *wtx, argv []string, _ string, _ *approvedOn) (string, error) {
	file, there, logout, err := w.harnessLogout(argv[2])
	if err != nil {
		return "", err
	}
	lines := []string{"no API key file at " + file, "ran no logout"}
	if there {
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("delete %s: %w", file, err)
		}
		lines[0] = "deleted " + file
	}
	if logout != nil {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, logout[0], logout[1:]...).CombinedOutput()
		if lines[1] = "ran " + strings.Join(logout, " ") + ": " + strings.TrimSpace(string(out)); err != nil {
			return "", fmt.Errorf("%s; %s, which failed: %v", lines[0], lines[1], err)
		}
	}
	return strings.Join(lines, "\n"), nil
}
