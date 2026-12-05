// What a connector setup reads of the connector it sets up (the run-ask row
// is runask_connsetup.go): the server's reading of it within a card's bounds,
// its presets, the account its sources share, and the files a person's own
// credential is read from, which a setup never takes.
package store

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"yardr.dev/yardr/internal/source"
)

// AskPresetGrant is one source's calls of a preset: the source the pack
// declares, and what of it the preset grants, in the words yardr source
// grant takes (GrantRead for every read call, calls by name).
type AskPresetGrant struct {
	Source string   `json:"source"`
	Calls  []string `json:"calls"`
}

// AskPreset is one preset of a connector: the pack author's named
// grant suggestion, with what of each source it grants. The author's about
// line is no part of it: pack show prints it for the asker, and the card
// renders each preset's calls from the declarations.
type AskPreset struct {
	Name   string           `json:"name"`
	Grants []AskPresetGrant `json:"grants"`
}

// setupCard is the server's reading of the connector pack as a setup card
// holds it: of kind source, each declaration checked, within a card's
// bounds, with what the yard's copies of a source it would replace hold.
func (w *wtx) setupCard(pack string) (*PackReading, []AskSource, map[string]*source.Declaration, error) {
	reading, err := w.setupReading(pack)
	if err != nil {
		return nil, nil, nil, err
	}
	if reading == nil || reading.Name != pack {
		return nil, nil, nil, fmt.Errorf("connector %s: the server's reading named another connector: nothing was stored", pack)
	}
	if reading.Kind != "source" {
		if reading.Kind == "" {
			return nil, nil, nil, fmt.Errorf("connector setup sets up a connector, and %s is of no kind: it is the operator's to apply in a terminal (yardr line check %s shows its plan there)", pack, pack)
		}
		return nil, nil, nil, fmt.Errorf("connector setup sets up a connector, and line %s is kind %s: it is the operator's to apply in a terminal (yardr line check %s shows its plan there)", pack, reading.Kind, pack)
	}
	declTotal := 0
	carried := make([]AskSource, 0, len(reading.Sources))
	decls := map[string]*source.Declaration{}
	for _, s := range reading.Sources {
		d, norm, err := validatePackSource(s, "connector", pack)
		if err != nil {
			return nil, nil, nil, err
		}
		declTotal += len(s.Text)
		decls[d.Name] = d
		carried = append(carried, norm)
	}
	if declTotal > MaxRunPackDeclarations {
		return nil, nil, nil, fmt.Errorf("connector %s: its declarations run to %d bytes together: a card holds at most %d, so this is the operator's to set up in a terminal (yardr connector check %s shows it there)", pack, declTotal, MaxRunPackDeclarations, pack)
	}
	// What the yard's copies of a source the pack would replace hold, read
	// by the store itself through its home, with each file's diff.
	payload := 0
	for i := range carried {
		pay, err := w.packReplacement(&carried[i], decls[carried[i].Name], packTerminal("connector", pack))
		if err != nil {
			return nil, nil, nil, err
		}
		payload += pay
		for _, f := range carried[i].Files {
			payload += len(f.Text)
		}
	}
	if payload > MaxRunPackFiles {
		return nil, nil, nil, fmt.Errorf("connector %s: its carried file texts and diffs run to %d bytes: a card holds at most %d together, so this is the operator's to set up in a terminal (yardr connector check %s shows it there)", pack, payload, MaxRunPackFiles, pack)
	}
	return reading, carried, decls, nil
}

// setupPresets are the pack's presets as the setup card keeps them: the
// server's, checked against the declarations they grant. A pack with no
// presets is set up step by step: its grants have no names to pick.
func setupPresets(pack string, presets []AskPreset, decls map[string]*source.Declaration) ([]AskPreset, error) {
	if len(presets) == 0 {
		return nil, fmt.Errorf("connector %s carries no presets (yardr connector show %s prints a connector's): set it up step by step instead: a connector apply card, an account card per source, and a grant card per source and kind", pack, pack)
	}
	for _, p := range presets {
		if len(p.Grants) == 0 {
			return nil, fmt.Errorf("connector %s: its preset %s grants nothing: the connector is the operator's to check in a terminal (yardr connector check %s)", pack, p.Name, pack)
		}
		for _, g := range p.Grants {
			d, ok := decls[g.Source]
			if !ok {
				return nil, fmt.Errorf("connector %s: its preset %s names the source %s, which the connector does not declare: the connector is the operator's to check in a terminal (yardr connector check %s)", pack, p.Name, g.Source, pack)
			}
			if len(g.Calls) == 0 {
				return nil, fmt.Errorf("connector %s: its preset %s grants nothing of the source %s: the connector is the operator's to check in a terminal (yardr connector check %s)", pack, p.Name, g.Source, pack)
			}
			for _, what := range g.Calls {
				if err := grantable(d, what); err != nil {
					return nil, fmt.Errorf("connector %s: its preset %s: %v: the connector is the operator's to check in a terminal (yardr connector check %s)", pack, p.Name, err, pack)
				}
			}
		}
	}
	return presets, nil
}

// setupPresetsSeen fingerprints a setup card's presets: each name with the
// calls it grants per source. The author's about lines are no part of the
// card, as a declaration's about is no part of the apply card, so they are
// no part of it either.
func setupPresetsSeen(presets []AskPreset) string {
	var parts []any
	for _, p := range presets {
		parts = append(parts, p.Name)
		for _, g := range p.Grants {
			parts = append(parts, g.Source, g.Calls)
		}
	}
	return seen(parts...)
}

// setupAccount is the setup card's account: its names and the file of the
// first source that names it. One card carries one account choice: every
// source that names a credential must name the same one, by the shared
// account rule (source.SharesAccount); the file is the first such source's,
// in the pack's declaration order. A pack whose sources name different
// credentials is set up step by step, an account card per source. Where the
// first source already stands in the yard, it also says whether that file
// holds every name (given) or which it does not (missing).
func (w *wtx) setupAccount(pack string, carried []AskSource, decls map[string]*source.Declaration) ([]string, string, bool, []string, error) {
	var have []string
	settings := map[string]string{}
	byName := map[string]AskSource{}
	for i := range carried {
		d := decls[carried[i].Name]
		byName[carried[i].Name] = carried[i]
		if d.Credential == nil {
			continue
		}
		have = append(have, carried[i].Name)
		if src, _, err := sourceIn(w.Tx, carried[i].Name); err == nil {
			settings[carried[i].Name] = src.MintCommand
		} else if !errors.Is(err, ErrNotFound) {
			return nil, "", false, nil, err
		}
	}
	if len(have) == 0 {
		return nil, "", false, nil, fmt.Errorf("connector %s names no credential: no account is owed, so set it up step by step instead: a connector apply card, and a grant card per source and kind", pack)
	}
	for _, name := range have[1:] {
		first, second := byName[have[0]], byName[name]
		if !source.SharesAccount(decls[have[0]], decls[name], settings[have[0]], settings[name],
			carriedProgSHA(first), carriedProgSHA(second)) {
			return nil, "", false, nil, differentSetupCredentials(pack, have[0], name)
		}
	}
	d := decls[have[0]]
	account := d.Credential.MintOrStatic()
	file := ""
	standing := false
	if src, _, err := sourceIn(w.Tx, have[0]); err == nil {
		standing = true
		if src.EnvFile != "" {
			file = src.EnvFile
		} else if w.store != nil {
			file = source.EnvFile(w.store.home, have[0])
		}
	} else if !errors.Is(err, ErrNotFound) {
		return nil, "", false, nil, err
	} else if w.store != nil {
		file = source.EnvFile(w.store.home, have[0])
	}
	if !standing || w.store == nil || w.store.home == "" || file == "" {
		return account, file, false, nil, nil
	}
	f, err := ReadEnvFile(file)
	if err != nil {
		return account, file, false, append([]string{}, account...), nil
	}
	var missing []string
	for _, n := range account {
		if source.Lookup(f.Env, n) == "" {
			missing = append(missing, n)
		}
	}
	if len(missing) == 0 {
		return account, file, true, nil, nil
	}
	return account, file, false, missing, nil
}

func differentSetupCredentials(pack, first, second string) error {
	return fmt.Errorf("connector %s carries sources under different credentials (the source %s and the source %s): one card carries one account choice, so set it up step by step instead: a connector apply card, an account card per source, and a grant card per source and kind", pack, first, second)
}

// carriedProgSHA resolves a pack source's relative mint program to the
// sha256 of its carried bytes, false where the pack carries no such file.
func carriedProgSHA(carried AskSource) func(string) (string, bool) {
	return func(prog string) (string, bool) {
		for _, f := range carried.Files {
			if f.Program == prog {
				return f.SHA256, true
			}
		}
		return "", false
	}
}

// diskProgSHA resolves a yard source's relative mint program to the sha256
// of its copy's bytes under <home>/sources/<name>/, false where the copy
// cannot be read.
func diskProgSHA(home, name string) func(string) (string, bool) {
	return func(prog string) (string, bool) {
		data, err := os.ReadFile(filepath.Join(home, "sources", name, prog))
		if err != nil {
			return "", false
		}
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:]), true
	}
}

// userOwnedFiles are the resolved files a user's or crew member's
// credential is read from: each record's env file, or the yard's default
// for the name where none is set and the yard chooses one. A path that
// resolves to one of these is never a setup candidate, even where a
// hand-set source env_file points the two at one file.
func (w *wtx) userOwnedFiles() (map[string]bool, error) {
	owned := map[string]bool{}
	home := ""
	if w.store != nil {
		home = w.store.home
	}
	if err := each(w.Tx, bUsers, "", func(_ []byte, u *User) error {
		file, ok := effectiveEnvFile(home, u)
		if !ok {
			return nil
		}
		if resolved, err := resolvedEnvFile(file); err == nil {
			owned[resolved] = true
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if err := each(w.Tx, bCrew, "", func(_ []byte, r *CrewMember) error {
		file, _ := r.Config["env_file"].(string)
		if file == "" {
			var err error
			if file, err = crewEnvFile(home, r.Name); err != nil {
				return nil
			}
		}
		if resolved, err := resolvedEnvFile(file); err == nil {
			owned[resolved] = true
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return owned, nil
}

// userOwnedFile reports whether the candidate file path is a user's own:
// one of their effective files, or under the users or crew directories by
// default. Paths are compared resolved, so spellings and a link to the
// file count as the one file.
func userOwnedFile(path string, owned map[string]bool, home string) bool {
	resolved, err := resolvedEnvFile(path)
	if err != nil {
		return false
	}
	if owned[resolved] {
		return true
	}
	for _, dir := range []string{filepath.Join(home, "users"), filepath.Join(home, "crew")} {
		if d, err := resolvedEnvFile(dir); err == nil && (resolved == d || strings.HasPrefix(resolved, d+string(filepath.Separator))) {
			return true
		}
	}
	return false
}
