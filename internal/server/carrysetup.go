package server

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
)

// The server's carrying out of an approved connector setup (the pack setup
// row of the run-ask list): the apply, the base, the account, the sign-in
// and the grants, once, in order, as the operator. The watcher takes the
// setup's carrying record like any other (carry.go). Before the first write
// the approval is held once more to the card it saw (HoldConnectorSetup);
// the apply step is the pack row's plan-again, holding and copy
// (carryPackApply), the account step points the connector's sources at the
// file the card named, and the grants step grants the preset's calls, one
// call a write. Each step is verified back before the next runs; a failure
// stops the rest and is recorded with what stands and the terminal
// commands that finish it.

// carrySetup carries out the approved connector setup run: held to its
// card, then the apply, the base, the account, the sign-in and the grants,
// each verified back. A failure of any step stops the rest and is recorded
// on the ask (FailCarry).
func (c *carrier) carrySetup(ctx context.Context, rec *store.Carry, run *store.AskRun) (string, string) {
	terminal := "yardr connector setup " + strings.Join(run.Argv[2:], " ")
	// What the card was held to at approval is held again before anything
	// is written: a connector, an account file or a grantee changed since
	// stops the carrying out whole, with nothing applied and nothing
	// granted.
	if err := c.st.HoldConnectorSetup(ctx, rec.Ask, *run); err != nil {
		return "", staleWords(err.Error(), terminal)
	}
	setup, err := c.st.ConnectorSetupOf(ctx, run.Argv, rec.Actor)
	if err != nil {
		return "", staleWords(fmt.Sprintf("ask %d: %v", rec.Ask, err), terminal)
	}
	res, plan, failure := c.carryPackApply(ctx, rec, run)
	if failure != "" {
		return "", failure
	}
	lines := packResultLines(res, plan, false)
	based, failure := c.carrySetupBase(ctx, rec, setup)
	if failure != "" {
		return "", failure
	}
	lines = append(lines, based...)
	account, failure := c.carrySetupAccount(ctx, rec, run, setup)
	if failure != "" {
		return "", failure
	}
	lines = append(lines, account)
	signed, failure := c.carrySetupSignIn(ctx, rec, setup)
	if failure != "" {
		return "", failure
	}
	lines = append(lines, signed...)
	grants, failure := c.carrySetupGrants(ctx, rec, setup)
	if failure != "" {
		return "", failure
	}
	return strings.Join(append(lines, grants...), "\n"), ""
}

// carrySetupBase is a setup's base step: each carried source whose
// declaration names region bases is set to the asked one, as the
// operator. Nothing is set where the ask chose none. It answers what it
// set, a line a source.
func (c *carrier) carrySetupBase(ctx context.Context, rec *store.Carry, setup *store.ConnectorSetup) ([]string, string) {
	if setup.Base == "" {
		return nil, ""
	}
	var lines []string
	for _, name := range setup.Carried {
		failed := func(err error) ([]string, string) {
			return nil, failWords(fmt.Sprintf("connector %s is applied, but the base of source %s was not set: %v", setup.Pack, name, err),
				"yardr source set "+name+" base="+setup.Base)
		}
		src, err := c.st.GetSource(ctx, name)
		if err != nil {
			return failed(err)
		}
		d, err := src.Declaration()
		if err != nil {
			return failed(err)
		}
		if len(d.Bases) == 0 {
			continue
		}
		saved, err := c.st.SetSource(ctx, name, store.SourceBase, setup.Base, rec.Actor)
		if err != nil {
			return failed(err)
		}
		url, _ := d.BaseURL(saved.Base)
		lines = append(lines, fmt.Sprintf("source %s: calls go to %s (base %s)", saved.Name, url, saved.Base))
	}
	return lines, ""
}

// carrySetupAccount is a setup's account step. An account taken from a
// source points every source of the connector that names the credential at
// that source's file, once the file is read again and found to hold the
// account the card showed (a source never uses an account no card showed);
// a kept one is verified to stand still; a new one writes nothing, and the
// line says the secret card gives it. It answers the line it adds.
func (c *carrier) carrySetupAccount(ctx context.Context, rec *store.Carry, run *store.AskRun, setup *store.ConnectorSetup) (string, string) {
	names := strings.Join(setup.Names, " and ")
	switch setup.Account {
	case store.AccountNew:
		return fmt.Sprintf("the account %s is not set: %s gives it", names, setupSecretAsk(rec.Bead, setup.Sources[0])), ""
	case store.AccountKeep:
		file, stands := c.setupAccountStands(ctx, setup.Sources[0], setup.Names)
		if !stands {
			return "", fmt.Sprintf("connector %s is applied, but the account %s kept no longer stands in its file. Ask for it again (%s), or type it with %s in a terminal, then grant the preset's calls: %s.",
				setup.Pack, names, setupSecretAsk(rec.Bead, setup.Sources[0]), setupKeyCommand(setup.Sources[0], setup.Names),
				strings.Join(setupGrantCommands(setup), "; "))
		}
		return fmt.Sprintf("the account %s is kept in %s", names, file), ""
	}
	// An account is taken from another source only where the credential
	// is minted (its inputs are an address and no secret), so the file is
	// held to the inputs it held, as the card fingerprinted them.
	if store.ConnectorAccountSeen(setup.File, setup.Names, true) != run.Seen["account "+setup.Account] {
		return "", staleWords(fmt.Sprintf("connector %s is applied, but the file %s of the source %s no longer holds the account %s as carded", setup.Pack, setup.File, setup.Account, names),
			"yardr connector setup "+strings.Join(run.Argv[2:], " "))
	}
	for _, src := range setup.Sources {
		if _, err := c.st.SetSource(ctx, src, store.SourceEnvFile, setup.File, rec.Actor); err != nil {
			return "", fmt.Sprintf("connector %s is applied, but the source %s was not pointed at %s: %v. Finish it with %s in a terminal, then grant the preset's calls: %s.",
				setup.Pack, src, setup.File, err, setupPointCommand(src, setup.File), strings.Join(setupGrantCommands(setup), "; "))
		}
	}
	// What stands is verified, never trusted: every source points at the
	// file.
	for _, src := range setup.Sources {
		if s, err := c.st.GetSource(ctx, src); err != nil || s.EnvFile != setup.File {
			return "", fmt.Sprintf("connector %s is applied, but the source %s does not point at %s after the pointing. Finish it with %s in a terminal, then grant the preset's calls: %s.",
				setup.Pack, src, setup.File, setupPointCommand(src, setup.File), strings.Join(setupGrantCommands(setup), "; "))
		}
	}
	return fmt.Sprintf("the account %s is set in %s, the source %s's", names, setup.File, setup.Account), ""
}

// setupPointCommand is the terminal command pointing the source at the file.
func setupPointCommand(src, file string) string {
	return fmt.Sprintf("yardr source set %s env_file=%s", src, file)
}

// setupAccountStands reports whether the account stands for src: its file
// holds every name the card asked for.
func (c *carrier) setupAccountStands(ctx context.Context, src string, names []string) (string, bool) {
	s, err := c.st.GetSource(ctx, src)
	if err != nil {
		return "", false
	}
	file := s.EnvFile
	if file == "" {
		file = source.EnvFile(c.home, src)
	}
	f, err := store.ReadEnvFile(file)
	if err != nil {
		return "", false
	}
	for _, n := range names {
		if source.Lookup(f.Env, n) == "" {
			return "", false
		}
	}
	return file, true
}

// setupStands words what stands once the apply and the account have run,
// for a failure after them.
func setupStands(setup *store.ConnectorSetup) string {
	if setup.Account == store.AccountNew {
		return fmt.Sprintf("connector %s is applied and its account %s is still to be given", setup.Pack, strings.Join(setup.Names, " and "))
	}
	return fmt.Sprintf("connector %s is applied and the account %s is set in %s", setup.Pack, strings.Join(setup.Names, " and "), setup.File)
}

// carrySetupGrants is a setup's grants step: the preset's calls of each
// source to each grantee, one call a write as the operator, each verified
// back. A call a grantee holds already is run past, as the grant row runs
// past grants held since. A failure stops the rest and names what stands
// with the commands that grant what is still missing.
func (c *carrier) carrySetupGrants(ctx context.Context, rec *store.Carry, setup *store.ConnectorSetup) ([]string, string) {
	var lines []string
	for _, t := range setup.To {
		for _, g := range setup.Preset.Grants {
			line, failure := c.carrySetupGrant(ctx, rec, setup, g, t)
			if failure != "" {
				return nil, failure
			}
			lines = append(lines, line)
		}
	}
	// What stands is verified, never trusted: every planned call is read
	// back from the yard.
	if missing := c.setupMissingGrants(ctx, setup); len(missing) > 0 {
		return nil, fmt.Sprintf("%s, but %s no longer stand after the granting. Finish it with %s in a terminal, or ask again if it is still wanted.",
			setupStands(setup), strings.Join(missing, ", "), strings.Join(setupGrantCommands(setup), "; "))
	}
	return lines, ""
}

// carrySetupGrant grants the preset's calls of one source to one grantee,
// running past what is held already, and words what the grantee may call.
func (c *carrier) carrySetupGrant(ctx context.Context, rec *store.Carry, setup *store.ConnectorSetup, g store.AskPresetGrant, t store.Grantee) (string, string) {
	src, err := c.st.GetSource(ctx, g.Source)
	if err != nil {
		return "", c.setupGrantFailure(ctx, setup,
			fmt.Sprintf("granting %s to %s failed: the source %s is not in the yard: %v", grantWords(g), granteeWords(t), g.Source, err))
	}
	d, err := src.Declaration()
	if err != nil {
		return "", c.setupGrantFailure(ctx, setup,
			fmt.Sprintf("granting %s to %s failed: %v", grantWords(g), granteeWords(t), err))
	}
	held := store.SourceGrant{Grantee: t}
	if grants, err := c.st.SourceGrants(ctx, g.Source); err != nil {
		return "", c.setupGrantFailure(ctx, setup,
			fmt.Sprintf("granting %s to %s failed: what %s holds is not read: %v", grantWords(g), granteeWords(t), granteeWords(t), err))
	} else {
		for _, h := range grants {
			if h.Grantee == t && h.As == "" {
				held = h
			}
		}
	}
	for _, call := range g.Calls {
		// A call held already is run past, as the grant row runs past
		// grants held since: by its name, or a read call through a
		// grant of read.
		if call == store.GrantRead && slices.Contains(held.Calls, store.GrantRead) {
			continue
		}
		if cc, ok := d.Call(call); ok && held.Covers(cc, "") {
			continue
		}
		given, err := c.st.GrantSource(ctx, g.Source, call, t, "", rec.Actor)
		if err != nil {
			return "", c.setupGrantFailure(ctx, setup,
				fmt.Sprintf("granting %s of the source %s to %s failed: %v", call, g.Source, granteeWords(t), err))
		}
		held = *given
	}
	return fmt.Sprintf("%s may call %s: %s", held.Holder(), g.Source, held.Words(d)), ""
}

// setupGrantFailure words a grants step that stopped on why: what stands —
// the apply and the account — with the commands that grant every call of
// the preset still missing, read back from the yard.
func (c *carrier) setupGrantFailure(ctx context.Context, setup *store.ConnectorSetup, why string) string {
	var missing []string
	for _, t := range setup.To {
		for _, g := range setup.Preset.Grants {
			for _, call := range g.Calls {
				if !c.setupGrantHeld(ctx, g.Source, call, t) {
					missing = append(missing, setupGrantCommand(g.Source, call, t))
				}
			}
		}
	}
	if len(missing) == 0 {
		return fmt.Sprintf("%s, but %s. Nothing further is missing: ask again if it is still wanted.", setupStands(setup), why)
	}
	return fmt.Sprintf("%s, but %s. Finish it with %s in a terminal, or ask again if it is still wanted.",
		setupStands(setup), why, strings.Join(missing, "; "))
}

// setupMissingGrants is every planned call of the preset no grantee holds,
// worded for the failure that names them.
func (c *carrier) setupMissingGrants(ctx context.Context, setup *store.ConnectorSetup) []string {
	var missing []string
	for _, t := range setup.To {
		for _, g := range setup.Preset.Grants {
			for _, call := range g.Calls {
				if !c.setupGrantHeld(ctx, g.Source, call, t) {
					missing = append(missing, fmt.Sprintf("%s of the source %s to %s", call, g.Source, granteeWords(t)))
				}
			}
		}
	}
	return missing
}

// setupGrantHeld reports whether the grantee holds the call of the source:
// by its name, or a read call through a grant of read. What cannot be read
// is not held: the failure then names it missing.
func (c *carrier) setupGrantHeld(ctx context.Context, src, call string, t store.Grantee) bool {
	s, err := c.st.GetSource(ctx, src)
	if err != nil {
		return false
	}
	d, err := s.Declaration()
	if err != nil {
		return false
	}
	grants, err := c.st.SourceGrants(ctx, src)
	if err != nil {
		return false
	}
	for _, g := range grants {
		if g.Grantee != t || g.As != "" {
			continue
		}
		if slices.Contains(g.Calls, call) {
			return true
		}
		if cc, ok := d.Call(call); ok && g.Covers(cc, "") {
			return true
		}
	}
	return false
}

// grantWords is the preset's calls of one source, in words.
func grantWords(g store.AskPresetGrant) string {
	return strings.Join(g.Calls, ", ") + " of the source " + g.Source
}

// granteeWords is who a grant is for, in words.
func granteeWords(t store.Grantee) string {
	if t.Crew != "" {
		return "crew " + t.Crew
	}
	return "group " + t.Group
}

// setupGranteeFlag is who a grant is for, as a grant command names them.
func setupGranteeFlag(t store.Grantee) string {
	if t.Crew != "" {
		return "--crew " + t.Crew
	}
	return "--group " + t.Group
}

// setupGrantCommand is the terminal command granting one call.
func setupGrantCommand(src, call string, t store.Grantee) string {
	return fmt.Sprintf("yardr source grant %s %s %s", src, call, setupGranteeFlag(t))
}

// setupGrantCommands are the terminal commands granting the preset whole.
func setupGrantCommands(setup *store.ConnectorSetup) []string {
	var cmds []string
	for _, t := range setup.To {
		for _, g := range setup.Preset.Grants {
			for _, call := range g.Calls {
				cmds = append(cmds, setupGrantCommand(g.Source, call, t))
			}
		}
	}
	return cmds
}

// setupKeyCommand is the terminal command typing the account.
func setupKeyCommand(src string, names []string) string {
	return fmt.Sprintf("yardr source key %s %s", src, strings.Join(names, " "))
}

// setupSecretAsk is the secret ask that gives the account, in words.
func setupSecretAsk(bead, src string) string {
	return fmt.Sprintf("yardr bead ask %s - --secret %s, with the question and where to get it on stdin", bead, src)
}
