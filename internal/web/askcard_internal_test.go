package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/store"
)

// A card reads a text file by the hash its ask holds, and only a blob's name
// reaches the directory: a name that climbs out of it, or is no hash, is no
// file to read and draws as a link, whatever is at the end of the path.
func TestAskCardReadsOnlyABlobsName(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, store.BlobsDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "secret.txt"), []byte("not a blob"), 0o600); err != nil {
		t.Fatal(err)
	}
	hash := strings.Repeat("ab", 32)
	if err := os.WriteFile(store.BlobPath(home, hash), []byte("a draft"), 0o600); err != nil {
		t.Fatal(err)
	}
	text := "text/plain; charset=utf-8"
	if f := newAskFile(home, store.BlobRef{Hash: hash, Type: text, Name: "draft.txt"}); f.Kind != "text" || f.Text != "a draft" {
		t.Errorf("a text under its hash = %+v, want it shown", f)
	}
	for _, bad := range []string{"../secret.txt", "..", "", strings.Repeat("AB", 32), hash[:62], hash + "ab", "x/" + hash[2:]} {
		if f := newAskFile(home, store.BlobRef{Hash: bad, Type: text, Name: "draft.txt"}); f.Kind != "link" || f.Text != "" {
			t.Errorf("the hash %q = %+v, want a link and nothing read", bad, f)
		}
	}
}
