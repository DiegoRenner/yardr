package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"yardr.dev/yardr/internal/store"
)

// upgradeScriptSources are the scripts a yard installs by hand from the
// depot's checkout into <home>/scripts (docs/line.md, "Setup"), by their path
// in the checkout. Each keeps its base name there, as install(1) leaves it.
// The packs' copies under <home>/packs are not here: a pack import owns those.
var upgradeScriptSources = []string{
	"contrib/assembly/merge-local",
	"contrib/assembly/integrate-train",
	"contrib/assembly/pr-train",
	"contrib/assembly/pr-merge",
	"contrib/assembly/merge-pr",
	"contrib/assembly/open-pr",
	"contrib/assembly/post-review",
	"contrib/assembly/pr-ci",
	"contrib/deploy/deploy-dokku",
	"contrib/deploy/deploy-void",
	"contrib/peer/return-branch",
	"contrib/byhand/take-branch",
}

// upgradeScriptCheckWait bounds one sh -n. A syntax check takes milliseconds,
// and a shell that hangs must not hold the upgrade, with every yard's gate
// file, behind it.
const upgradeScriptCheckWait = 10 * time.Second

// upgradeScripts is what one upgrade did to the scripts of the covered yards.
type upgradeScripts struct {
	// replaced is each script this run replaced or added, for a rollback to
	// put back.
	replaced []upgradeScriptSwap
	// failed is whether a script could not be refreshed, each said on warn.
	failed bool
}

// upgradeScriptSwap is one script of one yard that the run replaced, or
// added where the yard had none: an added one has no .previous, and a
// rollback removes it.
type upgradeScriptSwap struct {
	dir, name string
	added     bool
}

// upgradeScriptsInstall refreshes the scripts each covered yard already has
// from the depot's checkout, so a landed fix to one is live for the next
// landing as the binary is. A script missing from a yard's <home>/scripts is
// added only where one of that yard's groups runs it (groupsOf, nil reading
// as no groups): adding the group is the operator's consent, and a yard that
// never set a group up has no use for the script. A script is replaced only
// when its bytes differ, and only by a file that passes sh -n. One that
// cannot be refreshed is kept as it is and said on warn; it never fails the
// upgrade, whose binary is installed and verified whatever happens here.
func upgradeScriptsInstall(ctx context.Context, checkout string, homes []string, groupsOf func(home string) []store.Group, warn io.Writer) *upgradeScripts {
	s := &upgradeScripts{}
	groups := make(map[string][]store.Group, len(homes))
	if groupsOf != nil {
		for _, home := range homes {
			groups[home] = groupsOf(home)
		}
	}
	for _, rel := range upgradeScriptSources {
		name := filepath.Base(rel)
		fresh, err := os.ReadFile(filepath.Join(checkout, filepath.FromSlash(rel)))
		if errors.Is(err, fs.ErrNotExist) {
			// A checkout without it has nothing to give.
			continue
		}
		if err != nil {
			fmt.Fprintf(warn, "warn: %s in %s could not be read, so the yards' %s is kept as it is: %v\n", rel, checkout, name, err)
			s.failed = true
			continue
		}
		for _, home := range homes {
			dir := filepath.Join(home, "scripts")
			have, err := os.ReadFile(filepath.Join(dir, name))
			if errors.Is(err, fs.ErrNotExist) {
				if !upgradeGroupsRun(groups[home], home, name) {
					continue
				}
				if err := os.MkdirAll(dir, 0o755); err != nil {
					fmt.Fprintf(warn, "warn: the script %s was not added: %v\n", filepath.Join(dir, name), err)
					s.failed = true
					continue
				}
				if err := upgradeScriptReplace(ctx, dir, name, fresh); err != nil {
					fmt.Fprintf(warn, "warn: the script %s was not added: %v\n", filepath.Join(dir, name), err)
					s.failed = true
					continue
				}
				s.replaced = append(s.replaced, upgradeScriptSwap{dir: dir, name: name, added: true})
				continue
			}
			if err != nil {
				fmt.Fprintf(warn, "warn: the script %s could not be read, so it is kept as it is: %v\n", filepath.Join(dir, name), err)
				s.failed = true
				continue
			}
			if bytes.Equal(have, fresh) {
				continue
			}
			if err := upgradeScriptReplace(ctx, dir, name, fresh); err != nil {
				fmt.Fprintf(warn, "warn: the script %s was not refreshed and is kept as it is: %v\n", filepath.Join(dir, name), err)
				s.failed = true
				continue
			}
			s.replaced = append(s.replaced, upgradeScriptSwap{dir: dir, name: name})
		}
	}
	return s
}

// upgradeGroupsRun is whether one of groups runs the script name from home's
// scripts directory: the first word of its cmd, with a leading ~/ taken as
// the user's home (the shell expands it so when the exec runner runs the
// line), is <home>/scripts/<name>. Only an exec group has a cmd; another
// group's config names no script.
func upgradeGroupsRun(groups []store.Group, home, name string) bool {
	want := filepath.Join(home, "scripts", name)
	for _, g := range groups {
		cmd, _ := g.Config["cmd"].(string)
		fields := strings.Fields(cmd)
		if len(fields) == 0 {
			continue
		}
		path := fields[0]
		if rest, ok := strings.CutPrefix(path, "~/"); ok {
			user, err := os.UserHomeDir()
			if err != nil {
				continue
			}
			path = filepath.Join(user, rest)
		}
		if filepath.Clean(path) == want {
			return true
		}
	}
	return false
}

// upgradeScriptReplace puts fresh in dir/name as a new file, keeping the old
// bytes as name.previous, one generation, overwritten each time; where there
// is no old file, there is nothing to keep and no .previous. It never
// writes in place. sh reads a script as it runs, so overwriting one would
// change what a landing that is running reads next. A rename leaves that
// landing its old file, and the next landing starts on the new one.
func upgradeScriptReplace(ctx context.Context, dir, name string, fresh []byte) (err error) {
	live := filepath.Join(dir, name)
	next := filepath.Join(dir, "."+name+".new")
	// A leftover of a run that died is replaced, not written through: it
	// could be a link to somewhere else.
	_ = os.Remove(next)
	f, err := os.OpenFile(next, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(next)
		}
	}()
	_, err = f.Write(fresh)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	// The umask has had its say in OpenFile; the script runs by its name.
	if err = os.Chmod(next, 0o755); err != nil {
		return err
	}
	if err = upgradeScriptSyntax(ctx, next); err != nil {
		return err
	}
	// The recovery is kept before the replacement, so no script is ever
	// replaced without one, and after the new file is known good, so a
	// refused one costs the last generation nothing.
	if _, serr := os.Lstat(live); !errors.Is(serr, fs.ErrNotExist) {
		if err = copyFile(live, live+".previous"); err != nil {
			return fmt.Errorf("the old one could not be kept as %s.previous: %w", name, err)
		}
	}
	return os.Rename(next, live)
}

// upgradeScriptSyntax is why the shell refuses the script at path, nil when
// it parses. -n reads the script and runs none of it.
func upgradeScriptSyntax(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, upgradeScriptCheckWait)
	defer cancel()
	out, err := exec.CommandContext(ctx, "sh", "-n", path).CombinedOutput()
	if err == nil {
		return nil
	}
	if why, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n"); why != "" {
		return fmt.Errorf("the new file fails sh -n: %s", why)
	}
	return fmt.Errorf("the new file could not be checked with sh -n: %w", err)
}

// upgradeStalePackScript is an installed pack copy of a script the run
// refreshed whose bytes differ from the fresh ones: the import that owns
// it has not been re-applied since. Depot is a depot the pack is imported
// into, for the re-apply command, "" for a yard-wide import; recorded is
// whether any import of the pack is recorded at all.
type upgradeStalePackScript struct {
	pack, name string
	depot      string
	command    string
	recorded   bool
	readable   bool
}

// upgradeStalePackLine is the upgrade's line about the installed pack
// copies of the scripts it refreshed: each stale copy with the exact
// command that re-applies its pack, joined, or "" when none is stale.
// Only the run's refreshed scripts are compared, each against the
// <home>/packs/<pack>/scripts/<name> copies; the tree is not scanned.
// One installed copy serves every scope of a yard, so the re-apply names
// the pack's first recorded depot, whatever scope runs the copy. A copy
// with no recorded import is named with no command. Where several yards
// are covered, the line names each yard without exposing its home path.
func upgradeStalePackLine(checkout string, homes, names []string, packsOf func(home string) ([]store.PackImport, string, bool)) string {
	if len(homes) == 0 || len(names) == 0 {
		return ""
	}
	imports := make(map[string][]store.PackImport, len(homes))
	yardNames := make(map[string]string, len(homes))
	readable := make(map[string]bool, len(homes))
	usedNames := map[string]int{}
	for _, home := range homes {
		recs, yardName, ok := packsOf(home)
		if yardName == "" {
			yardName = "unnamed yard"
		}
		usedNames[yardName]++
		if usedNames[yardName] > 1 {
			yardName = fmt.Sprintf("%s (%d)", yardName, usedNames[yardName])
		}
		yardNames[home] = yardName
		if ok {
			imports[home] = recs
			readable[home] = true
		}
	}
	var out []string
	for _, name := range names {
		fresh, ok := upgradeScriptFresh(checkout, name)
		if !ok {
			continue
		}
		for _, home := range homes {
			copies, listed := upgradeStalePackCopies(home, name, fresh, imports[home])
			if !listed {
				out = append(out, "installed copies of "+name+" in "+yardNames[home]+" could not be listed, so staleness is unknown")
				continue
			}
			for _, stale := range copies {
				where := "packs/" + stale.pack + "/scripts/" + stale.name
				if len(homes) > 1 {
					where = "yard " + yardNames[home] + ": " + where
				}
				if !stale.readable {
					out = append(out, where+" could not be read, so its staleness is unknown")
					continue
				}
				if !readable[home] {
					out = append(out, where+" is stale; imports for "+yardNames[home]+" could not be read, so the re-apply command is unknown")
					continue
				}
				if !stale.recorded {
					out = append(out, where+" is stale; "+stale.pack+" has no recorded import, so re-apply it by hand")
					continue
				}
				command := stale.command
				if command == "" {
					command = "line"
				}
				cmd := "yardr " + command + " apply " + stale.pack
				if stale.depot != "" {
					cmd += " --depot " + stale.depot
				}
				cmd += " --replace scripts/" + stale.name
				out = append(out, where+" is stale until replaced: "+cmd)
			}
		}
	}
	return strings.Join(out, "; ")
}

// upgradeScriptFresh is the checkout's bytes of the source named name, or
// false when the checkout has no source of that name.
func upgradeScriptFresh(checkout, name string) ([]byte, bool) {
	for _, rel := range upgradeScriptSources {
		if filepath.Base(rel) != name {
			continue
		}
		fresh, err := os.ReadFile(filepath.Join(checkout, filepath.FromSlash(rel)))
		if err != nil {
			return nil, false
		}
		return fresh, true
	}
	return nil, false
}

// upgradeStalePackCopies are the installed pack copies of the refreshed
// script name under home whose bytes differ from fresh, each with its
// re-apply depot from the home's import records, in pack order. A copy
// that matches, and a pack without one, are no entry.
func upgradeStalePackCopies(home, name string, fresh []byte, recs []store.PackImport) ([]upgradeStalePackScript, bool) {
	entries, err := os.ReadDir(filepath.Join(home, "packs"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, true
	}
	if err != nil {
		return nil, false
	}
	var out []upgradeStalePackScript
	for _, e := range entries {
		have, err := os.ReadFile(filepath.Join(home, "packs", e.Name(), "scripts", name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		stale := upgradeStalePackScript{pack: e.Name(), name: name, readable: err == nil}
		if err != nil {
			out = append(out, stale)
			continue
		}
		if bytes.Equal(have, fresh) {
			continue
		}
		for _, r := range recs {
			if r.Pack == e.Name() {
				stale.depot, stale.recorded = r.Depot, true
				stale.command = recordCommandNoun(r)
				break
			}
		}
		out = append(out, stale)
	}
	return out, true
}

// names are the scripts the run replaced, once each, in the order of the
// sources; a script added to a yard that had none is not among them.
func (s *upgradeScripts) names() []string {
	return s.swapNames(false)
}

// swapNames are the scripts the run added (added) or replaced, once each, in
// the order of the sources.
func (s *upgradeScripts) swapNames(added bool) []string {
	var out []string
	for _, r := range s.replaced {
		if r.added == added && !slices.Contains(out, r.name) {
			out = append(out, r.name)
		}
	}
	return out
}

// summary is the upgrade's one line about the scripts: the names it added
// and those it refreshed, else "current", else that they were kept (the
// warnings say why). The added names come first, so that a line with
// refreshed names still ends in "refreshed", which is what merge-local reads
// the names by.
func (s *upgradeScripts) summary() string {
	var parts []string
	if added := s.swapNames(true); len(added) > 0 {
		parts = append(parts, strings.Join(added, ", ")+" added")
	}
	if names := s.names(); len(names) > 0 {
		parts = append(parts, strings.Join(names, ", ")+" refreshed")
	}
	switch {
	case len(parts) > 0:
		return strings.Join(parts, ", ")
	case s.failed:
		return "kept as they were, see the warnings above"
	default:
		return "current"
	}
}

// putBack undoes the run's replacements, each from its name.previous, when
// the upgrade rolls back: the scripts belong with the binary they were
// refreshed for. A script the run added had nothing before it, so it is
// removed. It returns the names it put back; one it cannot is said on warn
// with where its old bytes are.
func (s *upgradeScripts) putBack(warn io.Writer) []string {
	var out []string
	for _, r := range s.replaced {
		live := filepath.Join(r.dir, r.name)
		if r.added {
			if err := os.Remove(live); err != nil && !errors.Is(err, fs.ErrNotExist) {
				fmt.Fprintf(warn, "warn: the script %s, added by this upgrade, could not be removed: %v\n", live, err)
				continue
			}
		} else if err := os.Rename(live+".previous", live); err != nil {
			fmt.Fprintf(warn, "warn: the script %s could not be put back: %v; the one it replaced is %s.previous\n", live, err, live)
			continue
		}
		if !slices.Contains(out, r.name) {
			out = append(out, r.name)
		}
	}
	return out
}
