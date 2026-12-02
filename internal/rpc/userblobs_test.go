package rpc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/store"
)

// blobYard is a mail yard whose listener's log is kept: jo the operator
// and sam, a device each.
func blobYard(t *testing.T) (*store.Store, http.Handler, *bytes.Buffer, string, string) {
	t.Helper()
	st, _, jo, sam := mailYard(t)
	var log bytes.Buffer
	u := NewUserServer(st, func(context.Context) string { return "south" },
		slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug})))
	return st, u.Handler(), &log, jo, sam
}

// A blob the disk would not take, or a part of one, fails on the yard's own
// file: a device that is no operator's is told that it failed and not on
// which file, and the full words are logged for the operator. A device of
// the operator is told the error, which names the file. A file over the
// yard's cap is a refusal, and reads whole to either device.
func TestUserPutBlobHeldWhenTheDiskFails(t *testing.T) {
	ctx := context.Background()

	t.Run("the write fails", func(t *testing.T) {
		st, h, log, jo, sam := blobYard(t)
		// A file where the blobs directory belongs: nothing can be kept.
		blobs := filepath.Dir(st.BlobPath(strings.Repeat("0", 64)))
		if err := os.RemoveAll(blobs); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(blobs, []byte("in the way"), 0o644); err != nil {
			t.Fatal(err)
		}
		put := `{"data":"` + base64.StdEncoding.EncodeToString([]byte("the shed from the phone")) + `"}`

		var held struct {
			Error *wireError `json:"error"`
		}
		raw := call(t, h, sam, "PutBlob", put)
		if err := json.Unmarshal([]byte(raw), &held); err != nil || held.Error == nil {
			t.Fatalf("sam's device is answered %s (%v), want an error", raw, err)
		}
		if held.Error.Message != callHeld {
			t.Errorf("sam's device is told %q, want %q", held.Error.Message, callHeld)
		}
		if strings.Contains(held.Error.Message, blobs) {
			t.Errorf("sam's device is told the file: %q", held.Error.Message)
		}
		if whole := call(t, h, jo, "PutBlob", put); !strings.Contains(whole, blobs) {
			t.Errorf("the operator's device is answered %s, want the error that names the file", whole)
		}
		// A part fails on the same file, and is told as a whole put is.
		held.Error = nil
		raw = call(t, h, sam, "PutBlobPart", apiPNGParts[0])
		if err := json.Unmarshal([]byte(raw), &held); err != nil || held.Error == nil || held.Error.Message != callHeld {
			t.Errorf("sam's device is answered %s to a part, want the error %q", raw, callHeld)
		}
		if whole := call(t, h, jo, "PutBlobPart", apiPNGParts[0]); !strings.Contains(whole, blobs) {
			t.Errorf("the operator's device is answered %s to a part, want the error that names the file", whole)
		}
		if !strings.Contains(log.String(), "a device's request failed on the yard's file") ||
			!strings.Contains(log.String(), blobs) {
			t.Errorf("the listener's log does not hold the full words:\n%s", log.String())
		}
	})

	t.Run("a file over the cap is refused whole", func(t *testing.T) {
		st, h, _, jo, sam := blobYard(t)
		if err := st.SetSetting(ctx, store.BlobMaxSetting, "100", "jo"); err != nil {
			t.Fatal(err)
		}
		data := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", 200)))
		want := "the file is 200 bytes, over the yard's limit of 100 (yardr settings set blob_max_bytes <bytes>)"
		for name, token := range map[string]string{"sam's device": sam, "the operator's device": jo} {
			var got struct {
				Error *wireError `json:"error"`
			}
			raw := call(t, h, token, "PutBlob", `{"data":"`+data+`"}`)
			if err := json.Unmarshal([]byte(raw), &got); err != nil || got.Error == nil {
				t.Fatalf("%s is answered %s (%v), want a refusal", name, raw, err)
			}
			if got.Error.Message != want {
				t.Errorf("%s is told %q, want the refusal whole %q", name, got.Error.Message, want)
			}
		}
	})
}

// A file past what a device's call carries goes up in parts of 384 KiB, each
// call within the bound every call has, and ends as the blob a whole put of
// it gives.
func TestUserPutBlobPartsMakeTheBlobAWholePutMakes(t *testing.T) {
	ctx := context.Background()
	st, h, _, _, sam := blobYard(t)
	unit := []byte("a wall, a shed, a door. ")
	file := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat(unit, 3<<20/len(unit)+1)...)[:3<<20]
	sum := sha256.Sum256(file)
	hash := hex.EncodeToString(sum[:])

	const part = 384 << 10
	var answer struct {
		Result struct {
			Received int64          `json:"received"`
			Blob     *store.BlobRef `json:"blob"`
		} `json:"result"`
	}
	parts := 0
	for offset := 0; offset < len(file); offset += part {
		end := min(offset+part, len(file))
		body := fmt.Sprintf(`{"hash":%q,"bytes":%d,"offset":%d,"data":%q}`, hash, len(file), offset, base64.StdEncoding.EncodeToString(file[offset:end]))
		if len(body) >= maxUserCall {
			t.Fatalf("the part at %d is a call of %d bytes, not under the bound of %d", offset, len(body), maxUserCall)
		}
		raw := call(t, h, sam, "PutBlobPart", body)
		answer.Result.Blob = nil
		if err := json.Unmarshal([]byte(raw), &answer); err != nil || answer.Result.Received != int64(end) {
			t.Fatalf("the part at %d is answered %s, want %d held", offset, raw, end)
		}
		if last := end == len(file); (answer.Result.Blob != nil) != last {
			t.Fatalf("the part at %d is answered %s, want the blob on the last part alone", offset, raw)
		}
		parts++
	}
	if parts != 8 {
		t.Errorf("the file went in %d parts, want 8 of 384 KiB", parts)
	}
	whole, err := st.PutBlob(ctx, file)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(answer.Result.Blob, whole) {
		t.Errorf("the last part carries the blob %+v, want the one a whole put gives, %+v", answer.Result.Blob, whole)
	}
	if kept, err := os.ReadFile(st.BlobPath(hash)); err != nil || !bytes.Equal(kept, file) {
		t.Errorf("the yard keeps %d bytes (%v), want the file's %d", len(kept), err, len(file))
	}
	if left, _ := filepath.Glob(filepath.Join(st.HomeDir(), store.BlobsDir, "parts", "*")); len(left) != 0 {
		t.Errorf("part files %v stay after the file is whole", left)
	}
}

// A file put in parts is put by the device's user, as one put whole is: the
// yard serves it to that user's device before a mail or note names it. The
// parts another user's device sends of the same file are an upload of their
// own.
func TestUserPutBlobPartIsPutByTheDevicesUser(t *testing.T) {
	ctx := context.Background()
	st, h, _, jo, sam := blobYard(t)
	file := []byte("\x89PNG\r\n\x1a\n a door from the phone")
	sum := sha256.Sum256(file)
	hash := hex.EncodeToString(sum[:])
	half := len(file) / 2
	put := func(token string, offset int, data []byte) string {
		return call(t, h, token, "PutBlobPart", fmt.Sprintf(`{"hash":%q,"bytes":%d,"offset":%d,"data":%q}`, hash, len(file), offset, base64.StdEncoding.EncodeToString(data)))
	}
	put(sam, 0, file[:half])
	// The yard holds the first half for sam and none for jo, so the second
	// half is a gap to jo's device.
	if got := put(jo, half, file[half:]); !strings.Contains(got, "holds the first 0 bytes") {
		t.Errorf("jo's part of the file sam began is answered %s, want it refused as the first of an upload", got)
	}
	if got := put(sam, half, file[half:]); !strings.Contains(got, `"blob"`) {
		t.Fatalf("sam's last part is answered %s, want the blob", got)
	}
	if by, err := st.BlobPutBy(ctx, hash); err != nil || by != "sam" {
		t.Errorf("the file is put by %q (%v), want sam, whose device sent the parts", by, err)
	}
}

// A file the yard holds but cannot read is told without the file: a
// device that is no operator's gets a 500 that says it failed and not on
// which file, and the full words are logged for the operator. A device of
// the operator gets the error, which names the file.
func TestUserBlobReadHeldWhenTheFileCannotBeRead(t *testing.T) {
	ctx := context.Background()
	st, h, log, jo, sam := blobYard(t)
	ref, err := st.PutBlob(ctx, []byte("\x89PNG\r\n\x1a\n the shed on its note"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddNote(ctx, "yd-shed", "hung the picture", "jo",
		store.BlobFile{Hash: ref.Hash, Name: "shed.png"}); err != nil {
		t.Fatal(err)
	}
	// A directory where the blob file was: the yard names it, but cannot
	// read it.
	path := st.BlobPath(ref.Hash)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}

	w := ask(h, http.MethodGet, "/user/blobs/"+ref.Hash, sam, nil)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("sam's device gets %d, want 500", w.Code)
	}
	if body := strings.TrimSpace(w.Body.String()); body != callHeld {
		t.Errorf("sam's device is told %q, want %q", body, callHeld)
	}
	if strings.Contains(w.Body.String(), path) {
		t.Errorf("sam's device is told the file: %q", w.Body.String())
	}
	w = ask(h, http.MethodGet, "/user/blobs/"+ref.Hash, jo, nil)
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), path) {
		t.Errorf("the operator's device gets %d %q, want the 500 that names the file", w.Code, w.Body.String())
	}
	if !strings.Contains(log.String(), "a file a device asked for could not be read") ||
		!strings.Contains(log.String(), path) {
		t.Errorf("the listener's log does not hold the full words:\n%s", log.String())
	}

	t.Run("an unclaimed device upload", func(t *testing.T) {
		st, h, log, _, sam := blobYard(t)
		data := base64.StdEncoding.EncodeToString([]byte("a picture not yet in a note"))
		raw := call(t, h, sam, "PutBlob", `{"data":"`+data+`"}`)
		var uploaded struct {
			Result struct {
				Hash string `json:"hash"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(raw), &uploaded); err != nil || uploaded.Result.Hash == "" {
			t.Fatalf("sam's upload is answered %s (%v), want a blob hash", raw, err)
		}
		path := st.BlobPath(uploaded.Result.Hash)
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}

		w := ask(h, http.MethodGet, "/user/blobs/"+uploaded.Result.Hash, sam, nil)
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("sam's device gets %d, want 500: %q", w.Code, w.Body.String())
		}
		if body := strings.TrimSpace(w.Body.String()); body != callHeld {
			t.Errorf("sam's device is told %q, want %q", body, callHeld)
		}
		if strings.Contains(w.Body.String(), path) {
			t.Errorf("sam's device is told the file: %q", w.Body.String())
		}
		if !strings.Contains(log.String(), "a device's request failed on the yard's file") ||
			!strings.Contains(log.String(), path) {
			t.Errorf("the listener's log does not hold the full words:\n%s", log.String())
		}
	})
}

// /user/blobs/note/<seq>/<n> serves a note's file at its stable address
// to any device: after a replace the same address serves the new bytes
// with their ETag, and a bad number answers as a missing blob.
func TestUserNoteBlob(t *testing.T) {
	ctx := context.Background()
	st, h, _, _, sam := blobYard(t)
	b, err := st.CreateBead(ctx, store.NewBead{Title: "a door"}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	page := []byte("<!DOCTYPE html><html><body>a door</body></html>")
	ref, err := st.PutBlob(ctx, page)
	if err != nil {
		t.Fatal(err)
	}
	note, err := st.AddNotedAs(ctx, b.ID, "the door, hung", "jo", "", store.BlobFile{Hash: ref.Hash})
	if err != nil {
		t.Fatal(err)
	}
	addr := "/user/blobs/note/" + strconv.FormatUint(note.Seq, 10) + "/1"
	w := ask(h, http.MethodGet, addr, sam, nil)
	if w.Code != http.StatusOK || w.Body.String() != string(page) || w.Header().Get("ETag") != `"`+ref.Hash+`"` {
		t.Fatalf("the stable page: %d %q ETag %q", w.Code, w.Body.String(), w.Header().Get("ETag"))
	}
	if w := ask(h, http.MethodGet, "/user/blobs/note/"+strconv.FormatUint(note.Seq, 10)+"/2", sam, nil); w.Code != http.StatusNotFound {
		t.Errorf("a bad number: %d, want 404", w.Code)
	}
	fresh := []byte("<!DOCTYPE html><html><body>a new door</body></html>")
	freshRef, err := st.PutBlob(ctx, fresh)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ReplaceNotePage(ctx, b.ID, note.Seq, 1, store.BlobFile{Hash: freshRef.Hash}, "jo"); err != nil {
		t.Fatal(err)
	}
	w = ask(h, http.MethodGet, addr, sam, nil)
	if w.Code != http.StatusOK || w.Body.String() != string(fresh) || w.Header().Get("ETag") != `"`+freshRef.Hash+`"` {
		t.Errorf("the stable page after a replace: %d %q ETag %q", w.Code, w.Body.String(), w.Header().Get("ETag"))
	}
}
