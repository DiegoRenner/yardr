package cli

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"yardr.dev/yardr/internal/store"
)

// askFiles puts the files of an ask in the yard, as bead note --file does, and
// gives them to q: files are its context, a before and an after, and each
// optionFiles entry, "<n>=<path>", is the file of option n. It refuses a
// combination the store will not take before putting any files, so a refused
// ask does not leave its attachments in the yard.
func askFiles(ctx context.Context, st store.API, q *store.Ask, files, optionFiles []string) error {
	if len(files)+len(optionFiles) == 0 {
		return nil
	}
	type optionFile struct {
		n    int
		path string
	}
	var opts []optionFile
	for _, spec := range optionFiles {
		num, path, ok := strings.Cut(spec, "=")
		n, err := strconv.Atoi(num)
		switch {
		case !ok || err != nil || path == "":
			return fmt.Errorf("--option-file %q: want <n>=<path>, the option's number and the file", spec)
		case len(q.Options) == 0:
			return fmt.Errorf("--option-file %q: the ask has no --option to give a file to", spec)
		case n < 1 || n > len(q.Options):
			return fmt.Errorf("--option-file %q: the ask has options 1..%d", spec, len(q.Options))
		case slices.ContainsFunc(opts, func(o optionFile) bool { return o.n == n }):
			return fmt.Errorf("--option-file %q: option %d has a file already, and an option has one", spec, n)
		}
		opts = append(opts, optionFile{n, path})
	}
	// The context first and then each option's in the order of the options,
	// as the ask's note carries them.
	slices.SortFunc(opts, func(a, b optionFile) int { return a.n - b.n })
	paths := slices.Clone(files)
	for _, o := range opts {
		paths = append(paths, o.path)
	}
	switch {
	case q.Secret != nil:
		return fmt.Errorf("a secret ask takes no --file and no --option-file: its answer is the value, typed where no agent is shown it")
	case q.Run != nil:
		return fmt.Errorf("a run ask takes no --file and no --option-file: its answer is the operator's approval of the command, or a decline")
	case q.DepotPush != nil:
		return fmt.Errorf("a depot-push ask takes no --file and no --option-file: its answer is the operator's approval, or a decline")
	case len(q.Move) > 0:
		return fmt.Errorf("--file and --option-file take no --move: the card of moves at decide quotes the question in words and would lose the files")
	case strings.Contains(q.To, "@"):
		return fmt.Errorf("--file and --option-file stay in the yard that asks: %s is of another yard, and no file crosses a link with an ask", q.To)
	}
	if n := len(paths); n > store.MaxNoteFiles {
		return fmt.Errorf("an ask carries at most %d files, not %d", store.MaxNoteFiles, n)
	}
	for _, path := range paths {
		if err := store.CheckBlobName(filepath.Base(path)); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	refs, err := putFiles(ctx, st, paths)
	if err != nil {
		return err
	}
	q.Files = refs[:len(files)]
	for i, o := range opts {
		q.Options[o.n-1].File = &refs[len(files)+i]
	}
	return nil
}
