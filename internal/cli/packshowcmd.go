package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/packs"
)

// packShowCmd is yardr pack show: what a pack says of itself that its plan
// does not print. naming is the paragraph on how a pack is named that check,
// apply and show share, and use the family whose help it is.
func (a *app) packShowCmd(naming, use string) *cobra.Command {
	var sf packFlags
	return &cobra.Command{
		Use: "show <name>", Short: "Print who published a line, connector or frame, its setup notes, yardmaster section, presets and script options (and, for starter, the yardmaster base)",
		Long: `Prints setup notes (pack.yaml's setup): the author's words
about what a setup takes — where in the service a webhook is made and which
events it needs, what an identity wants, how to test. They are the line's,
connector's or frame's, not checked by yardr, and are marked so, as an answer from a source is
marked as data. One without any says so. Then its yardmaster section
(crew's section), whole, under the same marking. Then its presets
(pack.yaml's presets), if it has any: its suggested grants, numbered in
file order, each with the calls it grants of each source. Then the env of
its script groups (groups.<group>.env), if it has any: the options an
import sets in the cmd of a group it creates.

For starter it prints last the yardmaster base yardr carries now: the
text a new yard's <home>/roles/yardmaster.md is seeded from (with
{{operator}} filled in there) and frozen as written. A yard already
seeded keeps its own file: comparing it with this is how an operator
sees that the base has moved, and takes it by hand if they want it.

When it says who published it (pack.yaml's author and id: a name, and
the address it is published at), that comes first, marked as its own
words, which yardr does not check.
` + naming,
		Example: examplesOf(use,
			example{"connector", "show linear"},
			example{"line", "show starter"}),
		Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			// As check: a directory pack is read before the yard is
			// asked anything, and a name is the yard's to resolve.
			_, _, p, err := a.openPack(c.OutOrStdout(), c.ErrOrStderr(), c.Context(), args[0], &sf, func() error { return a.onboard(c) }, false)
			if err != nil {
				return err
			}
			env := map[string]map[string]string{}
			for _, g := range p.Groups {
				if len(g.Env) > 0 {
					env[g.Name] = g.Env
				}
			}
			secFile, secText := packYardmasterSection(p), ""
			if secFile != "" {
				b, err := readPackSection(p, a.mailHome(), secFile)
				if err != nil {
					return fmt.Errorf("%s %s yardmaster section: %w", p.Noun(), p.Name, err)
				}
				secText = string(b)
			}
			v := map[string]any{"pack": p.Name}
			if p.Author != "" {
				v["author"] = p.Author
			}
			if p.ID != "" {
				v["id"] = p.ID
			}
			// The yardmaster base is yardr's, not the pack's: starter's
			// yardmaster text moved into the binary, and show is the
			// operator's way to read what a new yard would be seeded from.
			var base string
			if p.Name == packs.Starter {
				base = string(pack.YardmasterBase())
				v["yardmaster_base"] = base
			}
			if p.Setup == "" && secFile == "" && len(p.Presets) == 0 && len(env) == 0 && len(p.Needs) == 0 && base == "" {
				return a.out(c.OutOrStdout(), v, func(w io.Writer) {
					printPublisher(w, p)
					fmt.Fprintf(w, "%s %s carries no setup notes\n", p.Noun(), p.Name)
				})
			}
			if p.Setup != "" {
				v["file"], v["setup"] = p.Setup, p.SetupText
			}
			if secFile != "" {
				v["section_file"], v["section"] = secFile, secText
			}
			if len(p.Presets) > 0 {
				v["presets"] = p.Presets
			}
			if len(env) > 0 {
				v["env"] = env
			}
			if len(p.Needs) > 0 {
				v["needs"] = p.Needs
			}
			return a.out(c.OutOrStdout(), v, func(w io.Writer) {
				printPublisher(w, p)
				if p.Setup == "" {
					fmt.Fprintf(w, "%s %s carries no setup notes\n", p.Noun(), p.Name)
				} else {
					printSetup(w, p.Noun(), p.Name, p.Setup, p.SetupText)
				}
				if secFile != "" {
					fmt.Fprintln(w)
					printSection(w, p.Noun(), p.Name, secFile, secText)
				}
				if len(p.Presets) > 0 {
					fmt.Fprintln(w)
					printPresets(w, p)
				}
				if len(env) > 0 {
					fmt.Fprintln(w)
					printEnv(w, p)
				}
				if len(p.Needs) > 0 {
					fmt.Fprintln(w)
					printPackNeeds(w, p)
				}
				if base != "" {
					fmt.Fprintln(w)
					fmt.Fprintf(w, "the yardmaster base, as yardr carries it now (a new yard's roles/yardmaster.md is seeded from it and frozen there):\n\n%s", base)
				}
			})
		},
	}
}

// printPublisher prints who published a pack and where, as the pack says, in
// the paragraph pack show leads with: nothing for a pack that says neither.
// They are marked as the pack's own words, as its setup notes are, since
// nothing says that the pack is the author's or is served at the address.
func printPublisher(w io.Writer, p *pack.Pack) {
	var said []string
	if p.Author != "" {
		said = append(said, "by "+p.Author)
	}
	if p.ID != "" {
		said = append(said, "published at "+p.ID)
	}
	if len(said) > 0 {
		fmt.Fprintf(w, "%s %s, %s (from the %s, not checked by yardr)\n\n", p.Noun(), p.Name, strings.Join(said, ", "), p.Noun())
	}
}
