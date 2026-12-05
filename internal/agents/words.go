package agents

import (
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"yardr.dev/yardr/internal/store"
)

// envEntry is a KEY=VALUE entry of an environment a file names.
var envEntry = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// checkWords holds h's harness words (store.HarnessWords) to their form: what
// the core cannot go by is refused with the file, as Harness.Check refuses the
// rest, here and not in the store, which reads no word of them.
func checkWords(h store.Harness) error {
	if m := h.Models; m != nil {
		ways := 0
		for _, set := range []bool{len(m.Run) > 0, m.File != "", len(m.List) > 0} {
			if set {
				ways++
			}
		}
		switch {
		case ways != 1:
			return fmt.Errorf("models: name exactly one of run, file and list")
		case len(m.List) > 0 && (m.From != "" || m.To != "" || m.Pick != ""):
			return fmt.Errorf("models: a list is the models as they stand, with no from, to or pick")
		case len(m.List) == 0 && m.Pick == "":
			return fmt.Errorf("models: pick is needed to read models from a command or a file")
		case slices.Contains(m.List, ""):
			return fmt.Errorf("models: an empty model in list")
		}
		if m.File != "" && (!strings.HasPrefix(m.File, "~/") || path.Clean(m.File) != m.File || strings.Contains(m.File, "..")) {
			return fmt.Errorf("models: file %q is not a clean path under the home (~/...)", m.File)
		}
		for _, word := range [][2]string{{"from", m.From}, {"to", m.To}, {"pick", m.Pick}} {
			if _, err := regexp.Compile(word[1]); err != nil {
				return fmt.Errorf("models: %s: %w", word[0], err)
			}
		}
	}
	if s := h.Seed; s != nil {
		if !filepath.IsLocal(s.File) {
			return fmt.Errorf("seed: file %q is not a path under the home", s.File)
		}
		if len(s.Trusted) == 0 && len(s.Onboarded) == 0 {
			return fmt.Errorf("seed: names no key, trusted or onboarded, to set")
		}
		if slices.Contains(s.Trusted, "") || slices.Contains(s.Onboarded, "") {
			return fmt.Errorf("seed: an empty key on a path")
		}
	}
	if m := h.MemoryOff; m != nil {
		switch {
		case len(m.Env) == 0 && len(m.Args) == 0:
			return fmt.Errorf("memory_off: names neither env nor args")
		case len(m.Unless) > 0 && len(m.Args) == 0:
			return fmt.Errorf("memory_off: unless without args, which is what it leaves out")
		}
		for i, e := range m.Env {
			if !envEntry.MatchString(e) {
				return fmt.Errorf("memory_off.env: entry %d: want KEY=VALUE", i+1)
			}
		}
	}
	if d := h.MemoryDir; d != "" && (!filepath.IsLocal(d) || !strings.Contains(d, "{project}")) {
		return fmt.Errorf("memory_dir: %q is no path under the home with {project} in it", d)
	}
	if len(h.BriefArgs) > 0 && !slices.ContainsFunc(h.BriefArgs, func(a string) bool { return strings.Contains(a, "{dir}") }) {
		return fmt.Errorf("brief_args: no {dir}, the directory the brief is in")
	}
	return nil
}
