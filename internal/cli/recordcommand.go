package cli

import (
	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/store"
)

// recordCommandNoun keeps a frame's display noun separate from its command family.
func recordCommandNoun(rec store.PackImport) string {
	if pack.RecordNoun(rec) == "connector" {
		return "connector"
	}
	return "line"
}
