package cli

import (
	"fmt"
	"io"
	"strings"

	"yardr.dev/yardr/internal/store"
)

// printHarnessWords prints what h's file says of the harness's own program
// (store.HarnessWords): how its models are listed, what is seeded in its
// home, its memory switch and its brief flags. Each section is printed only
// where the file says it.
func printHarnessWords(w io.Writer, h store.Harness) {
	if m := h.Models; m != nil {
		fmt.Fprintln(w, "\nModels listed from the installed tool, for the group form")
		switch {
		case len(m.List) > 0:
			fmt.Fprintf(w, "  a fixed list: %s\n", strings.Join(m.List, ", "))
		case len(m.Run) > 0:
			fmt.Fprintf(w, "  the output of: %s\n", strings.Join(m.Run, " "))
		default:
			fmt.Fprintf(w, "  the text of: %s\n", m.File)
		}
		if m.From != "" {
			fmt.Fprintf(w, "  from the line matching: %s\n", m.From)
		}
		if m.To != "" {
			fmt.Fprintf(w, "  up to the line matching: %s\n", m.To)
		}
		if m.Pick != "" {
			fmt.Fprintf(w, "  each model: %s (its groups joined with /)\n", m.Pick)
		}
	}
	if s := h.Seed; s != nil {
		fmt.Fprintf(w, "\nSeeded in its home, ~/%s, where the file is there; set true and nothing else\n", s.File)
		if len(s.Trusted) > 0 {
			fmt.Fprintf(w, "  before a start in the home itself: %s ({dir} is the folder)\n", strings.Join(s.Trusted, " > "))
		}
		if len(s.Onboarded) > 0 {
			fmt.Fprintf(w, "  once a login the yard led is made: %s\n", strings.Join(s.Onboarded, " > "))
		}
	}
	if m := h.MemoryOff; m != nil {
		fmt.Fprintln(w, "\nIts own memory, switched off in a session the yard starts")
		if len(m.Env) > 0 {
			fmt.Fprintf(w, "  environment: %s (a key the env file sets wins)\n", strings.Join(m.Env, " "))
		}
		if len(m.Args) > 0 {
			fmt.Fprintf(w, "  arguments: %s\n", strings.Join(m.Args, " "))
		}
		if len(m.Unless) > 0 {
			fmt.Fprintf(w, "  left out when the group's args hold: %s\n", strings.Join(m.Unless, " "))
		}
	}
	if h.MemoryDir != "" {
		fmt.Fprintf(w, "\nIts own memory of a project, counted by yardr doctor: ~/%s\n", h.MemoryDir)
	}
	if len(h.BriefArgs) > 0 {
		fmt.Fprintf(w, "\nBrief flags, to read a brief outside the tree: %s ({dir} is the brief's directory)\n", strings.Join(h.BriefArgs, " "))
	}
}
