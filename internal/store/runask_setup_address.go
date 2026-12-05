// Where a connector setup's calls go: the region base the asker chose
// (--source-base), a bounded pick from what the declarations name. A host or
// a site the operator types is no word of a setup: a connector that declares
// one is set up step by step (readConnectorSetup).
package store

import (
	"fmt"

	"yardr.dev/yardr/internal/source"
)

// checkSetupBase holds the setup's region base to the pack's carried
// sources: "" is the declarations' own, and anything else is declared by
// every carried source that declares bases. A pack none of whose sources
// declares bases takes none.
func checkSetupBase(pack string, carried []AskSource, decls map[string]*source.Declaration, base string) error {
	if base == "" {
		return nil
	}
	any := false
	for _, c := range carried {
		d := decls[c.Name]
		if d == nil || len(d.Bases) == 0 {
			continue
		}
		any = true
		if err := d.CheckBase(base); err != nil {
			return err
		}
	}
	if !any {
		return fmt.Errorf("--source-base %s: connector %s declares no bases: none of its sources names region bases", base, pack)
	}
	return nil
}
