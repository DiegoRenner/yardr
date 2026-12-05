package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/store"
)

func (a *app) packCmd() *cobra.Command {
	return a.packFamily(packUse, "A yard's way of working as a directory: flows, groups, roles, crew members",
		[]string{"check", "apply", "install", "needs", "export", "show", "list"}, nil)
}

func isLine(r store.PackImport) bool      { return pack.RecordNoun(r) == "line" }
func isConnector(r store.PackImport) bool { return pack.RecordNoun(r) == "connector" }

// packUse is the name of the family that yardr line and yardr connector took
// the place of. It still runs every verb, so what a script typed goes on
// working, but it is out of help and each verb says so as it runs.
const packUse = "pack"

// packNow is what yardr pack became, in the words its help and its notice
// share.
const packNow = "yardr pack is now yardr line (a depot's way of working) and yardr connector (a service the yard calls)"

// packNotice is the one line a verb of yardr pack prints on stderr before it
// runs. Stderr keeps stdout and --json what they were.
const packNotice = packNow + "; this ran as before."

// yardrNoun is the command a hint gives for a pack of the noun pack.Noun and
// pack.RecordNoun name: yardr connector for a connector, else yardr line. A
// frame alone has no command of its own, and its verbs run under either.
func yardrNoun(noun string) string {
	if noun == "connector" {
		return "yardr connector"
	}
	return "yardr line"
}

// familyWord is how a text that cannot tell which pack it is about names the
// command of the family: the word it was typed with, and for pack, which a
// person is not to type any more, both words that took its place.
func familyWord(use string) string {
	if use == packUse {
		return "line|connector"
	}
	return use
}

// example is one line of a verb's Example: the words after yardr and the
// family, and the noun they show.
type example struct{ noun, words string }

// examplesOf is the Example of a verb under the family use: line and
// connector show the examples of their own noun, yardr pack all of them.
func examplesOf(use string, all ...example) string {
	var lines []string
	for _, e := range all {
		if use == packUse || use == e.noun {
			lines = append(lines, "  yardr "+use+" "+e.words)
		}
	}
	return strings.Join(lines, "\n")
}

// packFamily builds a command group of the pack family (pack, line, connector)
// from the same subcommand constructors, adding only the named verbs. When
// keep is non-nil, list shows only records it accepts; the other verbs run
// identically under every spelling, and only their help names the family's
// own command.
func (a *app) packFamily(use, short string, verbs []string, keep func(store.PackImport) bool) *cobra.Command {
	cmd := &cobra.Command{Use: use, Short: short, Hidden: use == packUse}
	if use == packUse {
		cmd.Long = packNow + ". Every verb still runs as before and says so on stderr."
	}

	// What check, apply and show take for the pack, said once in each one's
	// help. The packs the binary carries are read from it: no Go names a
	// service that tells a user (main_test.go), so the help cannot list
	// them by hand.
	naming := `
<name> is a directory when it has a path separator in it
(packs/starter, ./mine, ~/lines/team), or a URL: the directory on a
web server (https://yardr.dev/packs/starter/), fetched when the command
runs; plain http is for a server on this machine only. Applied with
--yes it is read by no one: ` + use + ` check prints the digest
(digest sha256:<hex>, over pack.yaml and every file it names), and ` + use + ` apply
--sha256 <hex> refuses another digest. A bare word is a name:
of one this yard has imported (yardr ` + use + ` list), read again from where it
was imported from, else of one yardr carries in the binary (` + strings.Join(embeddedPacks(), ", ") + `). A name is never
tried as a directory: write ./starter for a directory of that name.
`

	for _, verb := range verbs {
		switch verb {
		case "check":
			cmd.AddCommand(a.packCheckCmd(naming, use))
		case "apply":
			cmd.AddCommand(a.packApplyCmd(naming, use))
		case "install":
			cmd.AddCommand(a.packInstallCmd(use))
		case "setup":
			cmd.AddCommand(a.connectorSetupCmd())
		case "needs":
			cmd.AddCommand(a.packNeedsCmd(use))
		case "export":
			cmd.AddCommand(a.packExportCmd(use))
		case "show":
			cmd.AddCommand(a.packShowCmd(naming, use))
		case "list":
			cmd.AddCommand(a.packListCmd(keep, use))
		default:
			panic("unknown pack verb: " + verb)
		}
	}
	if use == packUse {
		// The root's PersistentPreRunE stays the one cobra runs, so the
		// notice is each verb's own first act, not a pre-run of the group.
		for _, sub := range cmd.Commands() {
			run := sub.RunE
			sub.RunE = func(c *cobra.Command, args []string) error {
				fmt.Fprintln(c.ErrOrStderr(), packNotice)
				return run(c, args)
			}
		}
	}
	return cmd
}

func (a *app) packApplyCmd(naming, use string) *cobra.Command {
	var af importFlags
	apply := &cobra.Command{
		Use:   "apply <name> [--depot <depot>]",
		Short: "Import a line, connector or frame into the yard or a depot",
		Long: `Does what ` + use + ` check shows: prints the plan, with what the flags answer
filled in, asks for what a line or connector cannot say, then sets the yard to
its state. Everything is matched by name, so an object the yard has is overwritten
in what is carried, never added a second time, and keeps what is not carried
(a group's agent, model, arguments and members; a crew member's identity and
directory). Applying the same one again changes nothing and logs one pack_unchanged event,
and moves the yard's record of it to where and at which commit it was read
(yardr ` + use + ` list shows both).

New groups use the line's role, unless --depot-roles selects the depot's
.yardr/roles/<name>.md. New crew members use the line's role; existing prompts
stay. Applying a line writes only what the yard lacks of its flows, stage
files, roles, scripts, frame and pointers: matches are unchanged, differences
stay, and nothing is removed. --replace <file> sets the line's version of a
differing role, script or frame under <home>/packs/<name>/; edit stage files
with yardr flow set-stage and flows with yardr flow set.

What it asks, and the flag that answers instead:
  whether a group the yard has takes a group of   --group <line's>=<yard's>
  the line the yard lacks, as it is
  the agent and model of a group the yard lacks   --bind <group>=<kind>[:<model>][,<preset>]
  the members of a people group the yard lacks    --members <group>=a,b   (empty: anyone)
  which crew member takes one of the line         --crew <line's>=<yard's>
  the agent of a crew member the yard lacks       --bind crew:<line's>=<kind>[:<model>][,<preset>]
  which flow, when the line has several           --flow <name>
  whether a crew member may open threads in the   --open-threads <line's>=<source>,<source>
  sources the line asks for (open_threads)        (=none for no)
  whether a group's sessions or a crew member     --calls <group>=<source>:read,<call>
  may make the calls of a declared source the     --calls crew:<line's>=<source>:<call>
  line asks for (calls)                           (<source>:none for no)
<group> is the line's name for it (builders). Without a terminal nothing is
asked: a missing answer is an error, never a default, naming every missing
flag at once before anything else (--json: under missing), and --yes is
needed to apply. Either ends with exit status 2, and has written nothing:
the same command with those flags goes through.
The one exception is --group: nothing but the flag, or the last
import, has a group of the yard take the line's, and without either the
group is the depot's own, <depot>-<group>.

A group the line says binds as another (binds_as: the starter's
security-reviewers bind as reviewers) is asked nothing: it gets the agent,
model and arguments of that group, as the yard has them or as this import
binds them. --bind names the group to give it an agent of its own.

A group taken with --group stays the yard's: its agent, model, arguments,
limit, members and role are not changed, the plan names in a line what of the
line's it does not get, and no --prune removes it. In a terminal the import
asks for a group it would make whether one of the yard's of its kind takes
it instead (an agent group for an agent group, people for people), unless
--yes is given or --bind or --members names that group.

A line may ask that its crew member may open threads in a source. That is the
operator's to grant, so the import asks, last and with no as the default,
and only about a source this yard has a hook and a credential for; the plan
says what any other source lacks. Without a terminal, with --json or with
--yes, nothing is granted unless --open-threads says so, and the output
names the flag. Run by anyone but the operator the import does the rest and
grants nothing. An answer is recorded, so it is asked once.

A line may ask that the yards this one is linked with see its crew member
and may write to it (crew.<name>.expose_to_peers: true). That is the
operator's to grant too, per link, so the import asks "Expose <name> to
<peer>?" once per peer the yard has, last and with no as the default. A line
names no peer and no person, and sets nothing itself. No flag answers:
without a terminal, with --json or with --yes, nobody is exposed, and yardr
peer allow <peer> --expose <name> is the command that does. Run by anyone
but the operator the import does the rest and exposes nobody. An answer is
recorded by the peer, so it is asked once, and a peer linked later is asked
about by the next import.

A line may ask that a group's sessions or a crew member may make calls of a
declared source (groups.<group>.calls, crew.<name>.calls: { crm: [read,
note] }; read is every read call, an update is asked for by its name). That
is the operator's to grant too (yardr source grant), and is asked the same
way: last, once per group or crew member and source, with no as the
default, and only about a source whose env_file is set, so that an import
which adds the source asks nothing and the one after yardr source set asks.
Without a terminal, with --json or with --yes, nothing is granted unless
--calls says so. Run by anyone but the operator the import does the rest
and grants nothing. An answer is recorded, so it is asked once; a grant is
taken back with yardr source revoke.

A line may carry a stage map for a source (sources.<source>: as, hears):
which status an issue goes to when the bead tracking it enters a stage. The
import sets it, and the crew member it is acted on as, on the yard's hook of
that source; a hook that has another map gets the line's, and the plan shows
both. It never makes a hook: without one the import goes through, sets
nothing for that source and names the command, and the next apply sets it.
It never lets the crew member set a status either: until the operator has
(yardr crew set <crew member> set_state=<source>), the map moves nothing, and
the plan and the output say so. As with yardr hook add --as, only the
operator or that crew member's own session may have a hook act as a crew member:
run by anyone else the import does the rest and sets no map.

A line may also carry what a source's events say of a bead (sources.<source>:
says): lines of a filter over the event and the outcome it reports for the
train it is about, which the train's flow routes (yardr hook add --help). The
import sets the table on the same hook, and needs the hook alone: no crew
member acts, so nothing is asked and anyone who may apply the line sets it.

A connector or line may declare a source (sources.<name>: declaration: <file>): a
service outside the yard that yardr has no Go for, as yardr source add
takes it (yardr source --help). The import adds it under the declared name
for it, and replaces a declaration the yard has under that name, with every
changed call and a changed address in the plan. It carries no secret
and names no file of the yard. The file the source's credential is read
from is the server's to make granted calls with, so where a call of the
source is granted the plan says it is still to be set (yardr source set
<name> env_file=<file>); where none is and a crew member holds the key, it
says nothing of it: only yardr source check <name> wants the source's own
file. No user is told through it until one names it (yardr user set <user>
notify=<name> env_file=<file>): the plan and the output give the commands
that are owed. --source-env <source>=<file> and --notify
<user>=<source>[,<envfile>] set both as the import runs, as yardr source
set and yardr user set do, and are refused as there. Both are repeatable,
and the last wins for one source or user. Setting a source's file is the
operator's, and telling a user theirs or the operator's: run by anyone
else the import does the rest and sets neither. Neither is asked for:
nothing is set but what the flags give. A declaration
in a line has the keys ` + strings.Join(pack.DeclarationKeys, ", ") + `
and no other. As with yardr source add, adding a source is the operator's:
run by anyone else the import does the rest and adds none.

A connector (kind: source) is imported into the yard itself, and
into no depot: apply takes it without --depot, and refuses --depot for it.
It declares a source yardr has no Go for, with the commands for it,
which the import copies under <home>/sources/<name>/. The yard runs them
all but the git credential helper, which a depot's git runs. The source's
own credential file is still to be set where a call of it is granted
(yardr source set <name> env_file=<file>); where none is and a crew member
holds the key, the output says nothing of it. As for a declared source,
adding it is the operator's: run by anyone else the import adds none.

The one answer with a default is what a new group's or crew member's agent may
do without asking. <preset> names one of the agent's permission presets by
the label the group form shows (claude: auto, accept-edits, bypass,
read-only; none for no arguments). Left out, a terminal asks with the same
list, starting at the yard's own: on a yard made with yardr init
--permissions, that preset's flags for the agent's kind; else the arguments
yardr init gives it without one:
` + agents.UnattendedHelp() + `
Without a terminal, or with --yes, the agent gets that same yard default
without being asked. The plan prints the arguments each new group and crew
member gets. Those of a group or crew member the yard already has are
never touched.

Refused, changing nothing, while open beads sit in a stage the line's flow
lacks; the message names them. For a connector (kind: source), a declared
source it dropped is listed and removed only with --prune; applying a
line never removes what the yard has. A running
crew member whose role or subscriptions change is not restarted; the output
says so. After what it did come setup notes, when there are any, as
after ` + use + ` check. The import is recorded (yardr ` + use + ` list). See docs/lines.md.
` + naming,
		Example: examplesOf(use,
			example{"line", "apply starter --depot web"},
			example{"connector", "apply acme"},
			example{"line", "apply packs/starter --depot web --yes --crew yardmaster=boss \\\n    --bind builders=claude:opus --bind reviewers=codex,approve-for-me --members backlog= --members decisions=mckean"}),
		Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error { return a.packApplyRun(c, args[0], &af) },
	}
	af.packFlags.register(apply, "is")
	af.registerAnswers(apply)
	apply.Flags().BoolVar(&af.prune, "prune", false, "for a connector (kind: source): remove a declared source an earlier import brought and the connector has dropped since")
	apply.Flags().StringArrayVar(&af.replace, "replace", nil, "<file>: overwrite a differing file under <home>/packs/<name>/ (roles, scripts or the frame) with the original's bytes (repeatable)")
	return apply
}

func (a *app) packListCmd(keep func(store.PackImport) bool, use string) *cobra.Command {
	return &cobra.Command{
		Use: "list", Short: "List the lines, connectors and frames imported into this yard", Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			recs, err := st.Packs(c.Context())
			if err != nil {
				return err
			}
			if keep != nil {
				filtered := make([]store.PackImport, 0, len(recs))
				for _, r := range recs {
					if keep(r) {
						filtered = append(filtered, r)
					}
				}
				recs = filtered
			}
			return a.out(c.OutOrStdout(), recs, func(w io.Writer) {
				if len(recs) == 0 {
					// A connector is imported into the yard, so no depot.
					apply := "yardr " + familyWord(use) + " apply <dir>"
					if use != "connector" {
						apply += " --depot <depot>"
					}
					fmt.Fprintf(w, "nothing is imported (%s)\n", apply)
				}
				for i, r := range recs {
					if i > 0 {
						fmt.Fprintln(w)
					}
					printRecord(w, r)
				}
			})
		},
	}
}
