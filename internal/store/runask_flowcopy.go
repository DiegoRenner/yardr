// The flow copy-repo row of the run list (runList): the flows of a depot's
// repository copied into the store on a card, and copied only on the
// operator's approval. What the card does is CopyRepoFlows, so the card is
// weighty code, always: the copies are what every bead of the depot then
// follows, their stage files are what whoever works one is shown to do, and
// the repository's own files stop governing while the copies stand. The card
// shows each file and the store flow it becomes, what is kept as it is, and
// the commands that point each pointer back, which only the operator runs.
//
// The row is registered here, beside its functions, as the flow set row is
// (runask_flow.go), and not in runList's literal: runask.go stands at the
// file-size ceiling the test gate holds (.yardr/test).
package store

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

const flowCopyUse = "yardr flow copy-repo <depot> [<place>]"

func init() {
	runList = append(runList, runCommand{
		words:       []string{"flow", "copy-repo"},
		use:         flowCopyUse,
		description: "Copy a depot's repository flows into the yard store",
		parse:       parseFlowCopy,
		checkRun:    checkFlowCopy,
		cardRun:     (*wtx).flowCopyCard,
		stale:       (*wtx).flowCopyStale,
		weigh:       flowCopyWeight,
		runRun:      runFlowCopy,
		ready:       readyFlowCopy,
	})
}

// parseFlowCopy reads flow copy-repo <depot> [<place>].
func parseFlowCopy(rest []string) ([]string, error) {
	args, _, err := runWords(flowCopyUse, "flow copy-repo", "the operator's", rest, nil)
	if err != nil {
		return nil, err
	}
	if len(args) < 1 || len(args) > 2 {
		if len(args) == 0 {
			return nil, fmt.Errorf("--run takes yardr flow copy-repo <depot>: one depot, not 0 words")
		}
		return nil, fmt.Errorf("--run takes %s: one depot and an optional place, not %d words", flowCopyUse, len(args))
	}
	if len(args) == 2 && args[1] != "default" && !strings.HasPrefix(args[1], "type/") {
		return nil, fmt.Errorf("flow copy-repo place %s is neither default nor type/<type>", args[1])
	}
	return args, nil
}

// readyFlowCopy reads, before the write, the depot's repository flows, which
// the card is made from: git does not run inside a write. A repository that
// cannot be read refuses the card in git's words, since there is no copy to
// describe without it.
func readyFlowCopy(ctx context.Context, s *Store, _ AskRun, argv []string) (map[string]*RepoFlows, error) {
	repo, err := s.RepoFlows(ctx, argv[2])
	if err != nil {
		return nil, err
	}
	return map[string]*RepoFlows{argv[2]: repo}, nil
}

// flowCopyPlan is the plan of a copy of the depot the ask names, from the
// repository flows read before the write and the yard as it stands.
func (w *wtx) flowCopyPlan(run AskRun) (*copyPlan, error) {
	depot := run.Argv[2]
	repo := w.repos[depot]
	if repo == nil {
		return nil, fmt.Errorf("the flows of depot %s's repository were not read for this card: ask again", depot)
	}
	plan, err := w.planCopy(repo)
	if err != nil {
		return nil, err
	}
	if len(run.Argv) == 3 && run.Flow != "" {
		return nil, fmt.Errorf("flow copy-repo %s carries a flow without a place: give default or type/<type>", depot)
	}
	if len(run.Argv) == 4 {
		place := run.Argv[3]
		if run.Flow == "" {
			return nil, fmt.Errorf("flow copy-repo %s %s carries no flow: the flow goes beside --run, in --run-flow <file>", depot, place)
		}
		if len(run.Flow) > MaxRunFlow {
			return nil, fmt.Errorf("flow copy-repo %s %s: the flow it carries is %d bytes: a card shows it whole and holds at most %d", depot, place, len(run.Flow), MaxRunFlow)
		}
		if slices.Contains(plan.kept, place) {
			var name string
			for _, it := range plan.keptWords {
				if strings.HasPrefix(it, place+" ") {
					if _, rest, ok := strings.Cut(it, "(flow "); ok {
						name = strings.TrimSuffix(rest, ")")
					}
				}
			}
			return nil, fmt.Errorf("%s of depot %s governs from the store already (flow %s): change it with flow set %s", place, depot, name, name)
		}
		var found bool
		for i := range plan.items {
			it := &plan.items[i]
			if copyPlace(it.df.Type) != place {
				continue
			}
			found = true
			want, err := ParseFlow(run.Flow)
			if err != nil {
				return nil, err
			}
			want.Name = it.target
			if err := want.normalize(); err != nil {
				return nil, err
			}
			it.want = want
			it.files = it.files[:0]
			for _, stage := range want.Stages {
				sf := repo.StageFile(it.df.Flow.Name, stage)
				if sf == nil {
					continue
				}
				st, err := standStage(w.home, it.target, stage)
				if err != nil {
					return nil, err
				}
				it.files = append(it.files, copyFile{stage: stage, text: sf.Text, st: st})
			}
			keep := map[string]bool{}
			for _, f := range it.files {
				keep[f.stage] = true
			}
			it.dropped = nil
			for _, stage := range it.df.Flow.Stages {
				if !slices.Contains(want.Stages, stage) {
					it.dropped = append(it.dropped, stage)
				}
			}
			if it.stale, err = strayHomeStageFiles(filepath.Join(w.home, "flows", it.target), "", keep); err != nil {
				return nil, fmt.Errorf("flow %s: %w", it.target, err)
			}
			if it.stale, err = withoutKeptFiles(filepath.Join(w.home, "flows", it.target), it.stale, it.files); err != nil {
				return nil, err
			}
			break
		}
		if !found {
			places := make([]string, 0, len(plan.items)+len(plan.kept))
			for _, it := range plan.items {
				places = append(places, copyPlace(it.df.Type))
			}
			places = append(places, plan.kept...)
			slices.Sort(places)
			places = slices.Compact(places)
			return nil, fmt.Errorf("place %s is not governed by depot %s; it has %s", place, depot, strings.Join(places, ", "))
		}
	}
	if err := w.copyRepoStrays(plan); err != nil {
		return nil, err
	}
	return plan, nil
}

// strayBeadsForPlace catches beads stranded by a proposed replacement.
func (w *wtx) strayBeadsForPlace(plan *copyPlan, typ string, want *Flow) ([]string, error) {
	depot := plan.repo.Depot
	var out []string
	err := each(w.Tx, bBeads, "", func(_ []byte, r *beadRow) error {
		if r.Status == "closed" || r.Depot == nil || *r.Depot != depot || NotWork[r.Type] || PinnedFlow(&r.Bead) != "" {
			return nil
		}
		if typ != "" && r.Type != typ {
			return nil
		}
		if typ == "" && (w.Bucket(bFlowPtrs).Get([]byte(join(depot, r.Type))) != nil ||
			r.Type != "" && slices.ContainsFunc(plan.items, func(it copyItem) bool { return it.df.Type == r.Type })) {
			return nil
		}
		if !slices.Contains(want.Stages, r.Stage) {
			out = append(out, fmt.Sprintf("%s (%s)", r.ID, r.Stage))
		}
		return nil
	})
	return out, err
}

// checkFlowCopy is copying the flows as the asker: what names what runs on
// every bead of a depot is the operator's, which a run ask may propose. The
// plan is held first, so a depot with nothing to copy, a file that does not
// parse and a flow somebody follows are refused in their own words whoever
// asks.
func checkFlowCopy(ctx context.Context, w *wtx, run AskRun, actor string) error {
	plan, err := w.flowCopyPlan(run)
	if err != nil {
		return err
	}
	return w.may(ctx, actor, ActChangeFlow, Object{Kind: KindFlow, Name: plan.items[0].target, Ask: Askable})
}

// copyFilesWords counts stage files as a sentence says them.
func copyFilesWords(n int) string {
	switch n {
	case 0:
		return "no stage files"
	case 1:
		return "1 stage file"
	}
	return fmt.Sprintf("%d stage files", n)
}

// flowCopyCard is the card of flow copy-repo <depot>: each repository file
// and the store flow it becomes, with its stage files and the pointer that
// leads to it, which of them replaces an unused earlier copy, what stays as
// it is in the store, that the repository's files then stop governing those
// flows, and the commands that point each pointer back, the depot's before
// the types' since a pointer of the depot stands in front of their files. The
// approval is held to the repository as it was read, and to the flows, the
// pointers and the targets as the card saw them (Seen).
func (w *wtx) flowCopyCard(run AskRun, _ bool) (AskRun, error) {
	plan, err := w.flowCopyPlan(run)
	if err != nil {
		return AskRun{}, err
	}
	depot := run.Argv[2]
	does := []string{fmt.Sprintf("copies the flows that govern depot %s from its repository, %s, into the yard store with their stage files, and points the depot at the copies, all at once. The copies are then changed with yardr flow set and yardr flow set-stage.", depot, plan.source())}
	var backs []string
	for _, it := range plan.items {
		whose := "the depot's beads"
		if it.df.Type != "" {
			whose = "its beads of type " + it.df.Type
		}
		line := fmt.Sprintf("%s becomes the store flow %s, for %s, with %s under %s.", it.df.Source.Path, it.target, whose, copyFilesWords(len(it.files)), HomeStageDir(w.home, it.target))
		if it.pointer != "" {
			line += fmt.Sprintf(" The pointer that leads %s to the repository's flow %s is replaced by one to the copy.", whose, it.pointer)
		}
		if it.replaced {
			line += " A store flow of that name stands in no use, the leftover of an earlier copy: it is replaced whole, and so are its stage files, any of which the repository has no file for being removed."
		}
		does = append(does, line)
		if it.want != nil {
			does = append(does, fmt.Sprintf("the flow of %s is not copied as the repository has it: it is changed as below", copyPlace(it.df.Type)))
			does = append(does, flowDiffLines(*it.df.Flow, *it.want)...)
			does = append(does, "The proposed flow, whole:")
			does = append(does, textLines(strings.TrimSpace(it.want.String()))...)
			if len(it.dropped) > 0 {
				does = append(does, "Stage files left behind for removed stages: "+strings.Join(it.dropped, ", ")+".")
			} else {
				does = append(does, "No stage files are left behind.")
			}
		}
		backs = append(backs, it.back)
	}
	if len(plan.keptWords) > 0 {
		does = append(does, "Already in the store, and left as they are: "+strings.Join(plan.keptWords, ", ")+".")
	}
	does = append(does, "While the copies stand, the repository's files above no longer govern those flows: a change that lands in "+RepoFlowDir+" is not read for them, and the copies change in the yard only. A flow pointed back at the repository leaves its copy in the store, unused, and a later copy replaces it.")
	copyKey, err := w.copySeen(plan)
	if err != nil {
		return AskRun{}, err
	}
	return AskRun{
		Argv:   run.Argv,
		Does:   does,
		Back:   strings.Join(backs, "; "),
		BackBy: "only the operator",
		Seen:   map[string]string{"repo " + depot: repoSeen(plan.repo), "copy " + depot: copyKey},
		Flow:   run.Flow,
	}, nil
}

// repoSeen is what a card keeps of the repository it read: the base commit
// whole for a git depot, and for a depot of a directory the files' own stamp
// (their paths, times and sizes), which moves with any of them.
func repoSeen(repo *RepoFlows) string {
	if repo.Commit != "" {
		return "repo@" + repo.Commit
	}
	return "repo (directory) " + seen(repo.stamp)
}

// repoWords says a repoSeen as a refusal names it.
func repoWords(kept string) string {
	if sha, ok := strings.CutPrefix(kept, "repo@"); ok {
		return "repo@" + shortSHA(sha)
	}
	return "repo (directory)"
}

// copySeen is what a card keeps of the copy it describes, whole: each flow
// as the repository has it, with its stage files, the store flow it becomes
// and whether that replaces one, the depot's pointers as they stand, and
// what stays in the store. Nothing the copy itself changes on disk is in it
// but whether a target is replaced, which a retried write reads back from its
// first attempt (copyMarked), so that a retry reads as the card it was.
func (w *wtx) copySeen(plan *copyPlan) (string, error) {
	depot := plan.repo.Depot
	var pointers [][2]string
	if err := each(w.Tx, bFlowPtrs, join(depot, ""), func(_ []byte, p *FlowPointer) error {
		if p.Depot == depot {
			pointers = append(pointers, [2]string{p.Type, p.Flow})
		}
		return nil
	}); err != nil {
		return "", err
	}
	type itemSeen struct {
		Type, From, Pointer, Target string
		Replaced                    bool
		Flow                        *Flow
		Files                       [][2]string
		Want                        *Flow
		Dropped                     []string
	}
	var items []itemSeen
	for _, it := range plan.items {
		is := itemSeen{it.df.Type, it.df.Source.Path, it.pointer, it.target, it.replaced, it.df.Flow, nil, it.want, it.dropped}
		for _, f := range it.files {
			is.Files = append(is.Files, [2]string{f.stage, stageDigest([]byte(f.text))})
		}
		items = append(items, is)
	}
	return seen(pointers, items, plan.keptWords), nil
}

// flowCopyStale says why the ask seq for flow copy-repo is approved no more:
// a commit landed in the depot's repository, or its directory's files
// changed, so that what the card copies is another, or the depot's pointers,
// a flow the copy would write over or the flows that stay in the store are
// not as the card saw them. What else the card says is the card's own again
// at approval (staleCard).
func (w *wtx) flowCopyStale(seq uint64, was, now AskRun) error {
	depot := was.Argv[2]
	if key := "repo " + depot; was.Seen[key] != now.Seen[key] {
		wasAt, nowAt := repoWords(was.Seen[key]), repoWords(now.Seen[key])
		if wasAt == nowAt {
			return fmt.Errorf("ask %d was written from the flow files of depot %s's directory as they were: they were changed since, so what it copies is another. %s", seq, depot, nothingRan)
		}
		return fmt.Errorf("ask %d was written from the repository of depot %s at %s, and it is at %s now: a commit landed since, so what it copies is another. %s", seq, depot, wasAt, nowAt, nothingRan)
	}
	if key := "copy " + depot; was.Seen[key] != now.Seen[key] {
		e := lastEvent(w.Tx, "flow_pointer_set", naming("depot", depot))
		return fmt.Errorf("ask %d was written when the flows that point depot %s, or the store flows the copy would write over, were another: they were changed since%s. %s", seq, depot, since(e), nothingRan)
	}
	return staleCard(seq, was, now)
}

// flowCopyWeight weighs a flow copy-repo card: the flows decide what runs on
// every bead of the depot, and their stage files are what it is worked by, so
// it is code, always.
func flowCopyWeight(_ *wtx, run AskRun) ([]AskWeight, error) {
	return []AskWeight{weighs(WeightCode, fmt.Sprintf("the flows that govern depot %s, which every bead of the depot then travels as the copies say, and their stage files, which whoever works a bead is shown as what to do there", run.Argv[2]))}, nil
}

// runFlowCopy copies the flows as actor, through the store function the
// terminal's flow copy-repo calls (copyRepoFlows, inside this write): the plan
// held once more, the operator's gate asked again, and flow_set and
// flow_pointer_set recorded for each flow, so what is written is what the card
// showed. It answers the flows it copied, as a line.
func runFlowCopy(ctx context.Context, w *wtx, run AskRun, actor string, _ *approvedOn) (string, error) {
	depot := run.Argv[2]
	repo := w.repos[depot]
	if repo == nil {
		return "", fmt.Errorf("the flows of depot %s's repository were not read for this approval: approve again", depot)
	}
	plan, err := w.flowCopyPlan(run)
	if err != nil {
		return "", err
	}
	res, err := w.copyRepoFlowsPlan(ctx, plan, actor)
	if err != nil {
		return "", err
	}
	names := make([]string, len(res.Flows))
	for i, f := range res.Flows {
		names[i] = f.Flow
	}
	noun := "flows"
	if len(names) == 1 {
		noun = "flow"
	}
	changed := ""
	if len(run.Argv) == 4 {
		changed = " with " + run.Argv[3] + " changed"
	}
	return fmt.Sprintf("depot %s: copied %d %s from %s into the store: %s%s", depot, len(names), noun, res.Source, strings.Join(names, ", "), changed), nil
}
