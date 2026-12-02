package blobpart_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/blobpart"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// picture is a PNG's signature and then bytes, so that the type the store
// reads from the parts together is an image's: 308 bytes, which the tests
// send as parts of 100.
var picture = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte("shed "), 60)...)

func hashOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func yard(t *testing.T) *store.Store {
	t.Helper()
	return storetest.Open(t, filepath.Join(t.TempDir(), "yard.db"))
}

// partFiles are the names of the files the parts wait in.
func partFiles(t *testing.T, st *store.Store) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(st.HomeDir(), store.BlobsDir, "parts"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func partPath(st *store.Store, user, hash string) string {
	name := hash
	if user != "" {
		name = hex.EncodeToString([]byte(user)) + "." + hash
	}
	return filepath.Join(st.HomeDir(), store.BlobsDir, "parts", name)
}

// send sends data[from:to] as one part of the file data, as user.
func send(ctx context.Context, st *store.Store, user string, data []byte, from, to int) (*blobpart.Answer, error) {
	return blobpart.Put(ctx, st, user, hashOf(data), int64(len(data)), int64(from), data[from:to])
}

// Parts sent in order make the blob a whole put makes, put as the caller's
// device puts it, and leave no part file.
func TestPartsInOrderMakeTheBlob(t *testing.T) {
	t.Parallel()
	st := yard(t)
	ctx := store.WithVia(context.Background(), "jo", "phone")
	for _, c := range []struct{ from, to int }{{0, 100}, {100, 200}} {
		got, err := send(ctx, st, "jo", picture, c.from, c.to)
		if err != nil || got.Received != int64(c.to) || got.Blob != nil {
			t.Fatalf("the part to %d is answered %+v, %v; want %d held and no blob", c.to, got, err, c.to)
		}
	}
	got, err := send(ctx, st, "jo", picture, 200, len(picture))
	if err != nil || got.Received != int64(len(picture)) || got.Blob == nil {
		t.Fatalf("the last part is answered %+v, %v; want the whole file held and its blob", got, err)
	}
	if by, err := st.BlobPutBy(ctx, got.Blob.Hash); err != nil || by != "jo" {
		t.Errorf("the blob is put by %q, %v; want jo, whose device sent the parts", by, err)
	}
	whole, err := st.PutBlob(ctx, picture)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Blob, whole) || got.Blob.Type != "image/png" || got.Blob.Hash != hashOf(picture) {
		t.Errorf("the blob is %+v, want the one a whole put answers, %+v", got.Blob, whole)
	}
	if kept, err := os.ReadFile(st.BlobPath(whole.Hash)); err != nil || !bytes.Equal(kept, picture) {
		t.Errorf("the yard keeps %d bytes (%v), want the picture's %d", len(kept), err, len(picture))
	}
	if left := partFiles(t, st); len(left) != 0 {
		t.Errorf("part files %v stay after the file is whole", left)
	}
}

// A part that lies within what is held changes nothing and is answered what
// is held, and so is a part with no bytes, which is how a device asks where
// the yard is.
func TestAResentPartChangesNothing(t *testing.T) {
	t.Parallel()
	st := yard(t)
	ctx := context.Background()
	if got, err := blobpart.Put(ctx, st, "jo", hashOf(picture), int64(len(picture)), 0, nil); err != nil || got.Received != 0 || len(partFiles(t, st)) != 0 {
		t.Fatalf("a part with no bytes of an upload not begun is answered %+v, %v with files %v; want 0 held and no file", got, err, partFiles(t, st))
	}
	for _, c := range []struct{ from, to int }{{0, 100}, {100, 200}} {
		if _, err := send(ctx, st, "jo", picture, c.from, c.to); err != nil {
			t.Fatal(err)
		}
	}
	path := partPath(st, "jo", hashOf(picture))
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ from, to int }{
		"the first part again":     {0, 100},
		"a part within the held":   {120, 180},
		"the whole of what's held": {0, 200},
		"a part with no bytes":     {200, 200},
		"one at the very start":    {0, 0},
	} {
		got, err := send(ctx, st, "jo", picture, c.from, c.to)
		if err != nil || got.Received != 200 || got.Blob != nil {
			t.Errorf("%s is answered %+v, %v; want 200 held and no blob", name, got, err)
		}
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if after.Size() != 200 || !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("the part file is %d bytes, last written %v, after the resends; want 200 bytes, last written %v", after.Size(), after.ModTime(), before.ModTime())
	}
	if got, err := send(ctx, st, "jo", picture, 200, len(picture)); err != nil || got.Blob == nil {
		t.Fatalf("the part after the resends is answered %+v, %v; want the blob", got, err)
	}
}

// A part that starts anywhere but where what is held ends is refused, with
// what is held in the words, and writes nothing; the part from there goes
// on.
func TestAGapIsRefusedWithWhatIsHeld(t *testing.T) {
	t.Parallel()
	st := yard(t)
	ctx := context.Background()
	if _, err := send(ctx, st, "jo", picture, 100, 200); err == nil || !strings.Contains(err.Error(), "holds the first 0 bytes") {
		t.Errorf("a part of an upload not begun that does not start at 0 is refused with %v, want the 0 held named", err)
	}
	if _, err := send(ctx, st, "jo", picture, 0, 100); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ from, to int }{
		"a gap":                {200, 308},
		"a part that overlaps": {50, 150},
		"no bytes past it":     {150, 150},
	} {
		_, err := send(ctx, st, "jo", picture, c.from, c.to)
		if err == nil || !strings.Contains(err.Error(), "holds the first 100 bytes") || !strings.Contains(err.Error(), "again from offset 100") {
			t.Errorf("%s is refused with %v, want the 100 held named, and offset 100", name, err)
		}
	}
	info, err := os.Stat(partPath(st, "jo", hashOf(picture)))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != 100 {
		t.Errorf("the part file is %d bytes after the refusals, want it as it was, 100", info.Size())
	}
	for _, c := range []struct{ from, to int }{{100, 200}, {200, 308}} {
		if got, err := send(ctx, st, "jo", picture, c.from, c.to); err != nil || got.Received != int64(c.to) {
			t.Fatalf("the part from %d after the refusals is answered %+v, %v", c.from, got, err)
		}
	}
	if _, err := st.Blob(hashOf(picture)); err != nil {
		t.Errorf("the file the parts made is not held: %v", err)
	}
}

// Parts that make a file other than the hash names are dropped whole and
// refused, nothing is kept, and the device may send the file again.
func TestAWrongHashDropsTheParts(t *testing.T) {
	t.Parallel()
	st := yard(t)
	ctx := context.Background()
	wrong := hashOf([]byte("not the picture"))
	for _, c := range []struct{ from, to int }{{0, 100}, {100, 200}} {
		if _, err := blobpart.Put(ctx, st, "jo", wrong, int64(len(picture)), int64(c.from), picture[c.from:c.to]); err != nil {
			t.Fatal(err)
		}
	}
	_, err := blobpart.Put(ctx, st, "jo", wrong, int64(len(picture)), 200, picture[200:])
	if err == nil || !strings.Contains(err.Error(), "not the file the hash names") || !strings.Contains(err.Error(), hashOf(picture)) {
		t.Fatalf("the last part is refused with %v, want the hash that names the file said", err)
	}
	if left := partFiles(t, st); len(left) != 0 {
		t.Errorf("part files %v stay after the refusal", left)
	}
	for _, hash := range []string{wrong, hashOf(picture)} {
		if _, err := st.Blob(hash); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("the yard holds %s after the refusal: %v", hash, err)
		}
	}
	if got, err := send(ctx, st, "jo", picture, 0, 100); err != nil || got.Received != 100 {
		t.Errorf("the file sent again is answered %+v, %v, want it begun", got, err)
	}
}

// A put the store cannot make leaves the parts where they are, so the last
// part sent again finishes the file.
func TestAFailedPutLeavesThePartsForTheLastPartAgain(t *testing.T) {
	t.Parallel()
	st := yard(t)
	ctx := context.Background()
	// A directory where the blob belongs: the store cannot keep the file.
	blob := st.BlobPath(hashOf(picture))
	if err := os.MkdirAll(blob, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ from, to int }{{0, 100}, {100, 200}} {
		if _, err := send(ctx, st, "jo", picture, c.from, c.to); err != nil {
			t.Fatal(err)
		}
	}
	var failed *store.OperationalError
	if _, err := send(ctx, st, "jo", picture, 200, len(picture)); !errors.As(err, &failed) {
		t.Fatalf("the last part is refused with %v, want the yard's own file failing", err)
	}
	if left := partFiles(t, st); len(left) != 1 {
		t.Fatalf("part files %v after the put failed, want the upload kept", left)
	}
	if err := os.Remove(blob); err != nil {
		t.Fatal(err)
	}
	got, err := send(ctx, st, "jo", picture, 200, len(picture))
	if err != nil || got.Received != int64(len(picture)) || got.Blob == nil {
		t.Fatalf("the last part sent again is answered %+v, %v; want the blob", got, err)
	}
	if left := partFiles(t, st); len(left) != 0 {
		t.Errorf("part files %v stay after the file is whole", left)
	}
}

// A file over the yard's cap is refused at its first part with the words
// of a put of it whole, and no part file is made.
func TestAFileOverTheCapIsRefusedAtTheFirstPart(t *testing.T) {
	t.Parallel()
	st := yard(t)
	ctx := context.Background()
	if err := st.SetSetting(ctx, store.BlobMaxSetting, "200", "jo"); err != nil {
		t.Fatal(err)
	}
	_, want := st.PutBlob(ctx, picture)
	if want == nil {
		t.Fatal("a put of the picture whole is not refused")
	}
	if _, err := send(ctx, st, "jo", picture, 0, 100); err == nil || err.Error() != want.Error() {
		t.Errorf("the first part is refused with %v, want the words of a whole put, %v", err, want)
	}
	if left := partFiles(t, st); len(left) != 0 {
		t.Errorf("part files %v are made for a file over the cap", left)
	}
	small := picture[:200]
	if got, err := send(ctx, st, "jo", small, 0, 200); err != nil || got.Blob == nil {
		t.Errorf("a file at the cap is answered %+v, %v, want it kept", got, err)
	}
}

// Part files that no part has been added to for the blobs' grace are
// removed by the next call, whoever's it is; one within it stays.
func TestAnOldPartIsRemoved(t *testing.T) {
	t.Parallel()
	st := yard(t)
	ctx := context.Background()
	others := map[string][]byte{"ada": []byte("a file of ada's, begun long ago"), "bo": []byte("a file of bo's, begun just now")}
	for user, data := range others {
		if _, err := send(ctx, st, user, data, 0, 10); err != nil {
			t.Fatal(err)
		}
	}
	long := time.Now().Add(-store.BlobGrace - time.Minute)
	recent := time.Now().Add(-store.BlobGrace + time.Minute)
	for user, at := range map[string]time.Time{"ada": long, "bo": recent} {
		if err := os.Chtimes(partPath(st, user, hashOf(others[user])), at, at); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := send(ctx, st, "jo", picture, 0, 100); err != nil {
		t.Fatal(err)
	}
	want := []string{hex.EncodeToString([]byte("bo")) + "." + hashOf(others["bo"]), hex.EncodeToString([]byte("jo")) + "." + hashOf(picture)}
	if got := partFiles(t, st); !slices.Equal(got, want) {
		t.Errorf("part files %v after the call, want %v: the old one gone and the rest kept", got, want)
	}
	if _, err := send(ctx, st, "ada", others["ada"], 10, 20); err == nil || !strings.Contains(err.Error(), "holds the first 0 bytes") {
		t.Errorf("a part of the upload that was swept is refused with %v, want it begun again from 0", err)
	}
}

// A user's parts are theirs: the same file sent by two is two uploads, and
// a name that holds a '/' makes no file outside the directory of the parts.
func TestAUsersPartsAreTheirOwn(t *testing.T) {
	t.Parallel()
	st := yard(t)
	ctx := context.Background()
	users := []string{"ada", "Ada", "ada/../../x", ""}
	for _, user := range users {
		if got, err := send(ctx, st, user, picture, 0, 100); err != nil || got.Received != 100 {
			t.Fatalf("%q's first part is answered %+v, %v", user, got, err)
		}
	}
	if got := partFiles(t, st); len(got) != len(users) {
		t.Errorf("part files %v, want one for each of %d uploads", got, len(users))
	}
	files := partFiles(t, st)
	for i, a := range files {
		for _, b := range files[i+1:] {
			if strings.EqualFold(a, b) {
				t.Errorf("part files %q and %q collide on a case-folding filesystem", a, b)
			}
		}
	}
	for dir, want := range map[string]int{
		filepath.Join(st.HomeDir(), store.BlobsDir):          1, // parts, and no file beside it
		filepath.Join(st.HomeDir(), store.BlobsDir, "parts"): len(users),
	} {
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != want {
			t.Errorf("%s holds %d entries (%v), want %d", dir, len(entries), err, want)
		}
	}
	got, err := send(ctx, st, "ada", picture, 100, len(picture))
	if err != nil || got.Received != int64(len(picture)) || got.Blob != nil && got.Blob.Hash != hashOf(picture) {
		t.Errorf("ada's second part is answered %+v, %v; want the file held, with nothing of the others in it", got, err)
	}
	if got := partFiles(t, st); len(got) != len(users)-1 {
		t.Errorf("part files %v after ada's upload is whole, want the other uploads", got)
	}
}

// A part the arguments rule out is refused whole, whatever is held, and a
// file whose size changes under its hash is dropped.
func TestAPartTheArgumentsRuleOutIsRefused(t *testing.T) {
	t.Parallel()
	st := yard(t)
	ctx := context.Background()
	size, hash := int64(len(picture)), hashOf(picture)
	for _, c := range []struct {
		name         string
		hash         string
		size, offset int64
		data         []byte
		want         string
	}{
		{"a hash in capitals", strings.ToUpper(hash), size, 0, picture[:100], "lowercase hex"},
		{"a hash too short", hash[:63], size, 0, picture[:100], "lowercase hex"},
		{"a hash that is a path", "../" + hash[3:], size, 0, picture[:100], "lowercase hex"},
		{"no size", hash, 0, 0, nil, "at least 1"},
		{"a negative offset", hash, size, -1, picture[:100], "outside the file"},
		{"a part past the end", hash, size, 250, picture[:100], "outside the file"},
		{"an offset past the end", hash, size, size + 1, nil, "outside the file"},
		{"an offset that would overflow", hash, size, 1<<63 - 1, picture[:100], "outside the file"},
	} {
		if _, err := blobpart.Put(ctx, st, "jo", c.hash, c.size, c.offset, c.data); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s is refused with %v, want %q", c.name, err, c.want)
		}
	}
	if left := partFiles(t, st); len(left) != 0 {
		t.Errorf("part files %v after the refusals", left)
	}
	if got, err := send(ctx, st, "jo", picture, 0, 100); err != nil || got.Received != 100 {
		t.Fatalf("the first part is answered %+v, %v", got, err)
	}
	if _, err := send(ctx, st, "jo", picture, 100, 200); err != nil {
		t.Fatal(err)
	}
	// 200 held, and the hash now said to be of a file of 150 bytes.
	_, err := blobpart.Put(ctx, st, "jo", hash, 150, 100, picture[100:150])
	if err == nil || !strings.Contains(err.Error(), "held 200 bytes of this file, more than the 150") {
		t.Errorf("a file whose size changed is refused with %v, want the 200 held and the 150 said", err)
	}
	if left := partFiles(t, st); len(left) != 0 {
		t.Errorf("part files %v after the size changed, want them dropped", left)
	}
}
