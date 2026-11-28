package pack_test

import (
	"testing"

	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/store"
)

func TestNounAndRecordNoun(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		kind      string
		frameOnly bool
		want      string
	}{
		{pack.KindSource, false, "connector"},
		{pack.KindSource, true, "connector"},
		{"", true, "frame"},
		{store.DepotGit, false, "line"},
		{store.DepotDir, false, "line"},
		{"", false, "line"},
	} {
		if got := pack.Noun(tc.kind, tc.frameOnly); got != tc.want {
			t.Errorf("Noun(%q, %v) = %q, want %q", tc.kind, tc.frameOnly, got, tc.want)
		}
	}

	for _, tc := range []struct {
		name string
		rec  store.PackImport
		want string
	}{
		{"depot line", store.PackImport{Pack: "starter", Depot: "web"}, "line"},
		{"depot line with source", store.PackImport{Pack: "desk", Depot: "web", Objects: []store.PackObject{{Kind: "source", Name: "crm"}}}, "line"},
		{"depot line with frame", store.PackImport{Pack: "webbrand", Depot: "web", Frame: "/home/packs/webbrand/frames/page.html"}, "line"},
		{"yard connector", store.PackImport{Pack: "linear", Objects: []store.PackObject{{Kind: "source", Name: "linear"}}}, "connector"},
		{"yard frame", store.PackImport{Pack: "pageframe", Frame: "/home/packs/pageframe/frames/page.html"}, "frame"},
		{"fallback", store.PackImport{Pack: "custom"}, "line"},
	} {
		if got := pack.RecordNoun(tc.rec); got != tc.want {
			t.Errorf("%s: RecordNoun(%+v) = %q, want %q", tc.name, tc.rec, got, tc.want)
		}
	}
}
