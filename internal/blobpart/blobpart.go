// Package blobpart takes a file a device gives the yard in parts, each one
// call. A device's call is bounded (1 MiB through the edge) and PutBlob
// carries a file whole, in base64, in one call, so a file whose base64 is
// past that cannot be put that way. The parts wait in one file per upload
// under the blobs' directory until the file is whole and is the one the
// device named by its hash; the yard then keeps it with store.PutBlob as
// for a file put whole, so what it makes of the bytes (their type, the cap,
// whose device put them) is the store's and not this package's.
package blobpart

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"time"

	"yardr.dev/yardr/internal/store"
)

// partsDir is where the parts wait, under the blobs' directory. The blobs'
// prune reads the files of that directory and skips a directory, so it does
// not see this one.
const partsDir = "parts"

// Answer is what a part is answered: how many bytes of the file the yard
// holds, and, on the part that makes the file whole, the blob that PutBlob
// answers for the same bytes.
type Answer struct {
	Received int64          `json:"received"`
	Blob     *store.BlobRef `json:"blob,omitempty"`
}

// hashName is what a hash must be, since it names a file: what PutBlob
// answers for a blob, and what its mail and notes name one by.
var hashName = regexp.MustCompile(`^[0-9a-f]{64}$`)

// mu holds one call at a time: the socket and the listener each serve the
// call from an api of their own, over one directory.
var mu sync.Mutex

// Put takes the part data, which starts at byte offset of the file hash
// (size bytes in all, the SHA-256 of the whole file in hex), as user gives
// it. The file's size is held to the yard's cap at every part, with
// PutBlob's words, so a file over it is refused at the first and no part
// file is made.
//
// A part that starts where what is held ends is appended. A part that lies
// within what is held is a resend, answered with what is held and written
// nowhere; a part with no bytes is the same, which is how a device learns
// its place without a refusal to read it from. Any other part is refused
// with what is held in its words, and the device sends again from there.
// A part that would leave the file longer than size is refused.
//
// When what is held is the whole file its SHA-256 is checked against hash.
// A mismatch drops the parts and refuses, so the device sends the file again
// from its start; a match goes to st.PutBlob with ctx, so the type, the cap
// and whose device put it are as for a file put whole, and the parts go.
// That is tried at every call that leaves the whole file held, so a part
// sent again finishes an upload whose put failed on the disk.
//
// The parts wait in a file named by user and hash: one user's parts are no
// other's to complete or read, and the same file sent by two is two uploads.
// The user is "" for a call on the socket, which carries none.
func Put(ctx context.Context, st *store.Store, user, hash string, size, offset int64, data []byte) (*Answer, error) {
	switch {
	case !hashName.MatchString(hash):
		return nil, errors.New("hash is the SHA-256 of the whole file, in 64 characters of lowercase hex")
	case size < 1:
		return nil, errors.New("bytes is the size of the whole file, at least 1: a file of no bytes goes whole, with PutBlob")
	case offset < 0 || offset > size || int64(len(data)) > size-offset:
		return nil, fmt.Errorf("a part of %d bytes at offset %d lies outside the file's %d bytes", len(data), offset, size)
	}
	most, err := limit(ctx, st)
	if err != nil {
		return nil, err
	}
	if size > most {
		return nil, fmt.Errorf("the file is %d bytes, over the yard's limit of %d (yardr settings set %s <bytes>)", size, most, store.BlobMaxSetting)
	}

	mu.Lock()
	defer mu.Unlock()
	dir := filepath.Join(st.HomeDir(), store.BlobsDir, partsDir)
	sweep(dir)
	path := filepath.Join(dir, partName(user, hash))
	held, err := heldBytes(path)
	if err != nil {
		return nil, err
	}
	if held > size {
		// Only a device that named another size for the same hash holds
		// more than the file it now says it is sending.
		_ = os.Remove(path)
		return nil, fmt.Errorf("the yard held %d bytes of this file, more than the %d it is said to be: the parts are dropped, send the file again from offset 0", held, size)
	}
	switch end := offset + int64(len(data)); {
	case end <= held:
		// A resend, or a part with no bytes: nothing is written.
	case offset == held:
		if err := appendTo(path, data); err != nil {
			return nil, err
		}
		held = end
	default:
		return nil, fmt.Errorf("this part starts at offset %d, and the yard holds the first %d bytes of the file: send it again from offset %d", offset, held, held)
	}
	if held < size {
		return &Answer{Received: held}, nil
	}
	return finish(ctx, st, path, hash, size)
}

// limit is the yard's cap on a blob, as the store holds a put to it: a
// setting that does not parse counts as unset.
func limit(ctx context.Context, st *store.Store) (int64, error) {
	all, err := st.Settings(ctx)
	if err != nil {
		return 0, err
	}
	if n, err := strconv.ParseInt(all[store.BlobMaxSetting], 10, 64); err == nil && n > 0 {
		return n, nil
	}
	return store.DefaultBlobMax, nil
}

// partName is the name of the part file of the upload of hash by user. A
// user's name may hold a '/', and two users may differ only in case, so its
// bytes are written as lowercase hex to keep it out of the path and distinct
// on a case-folding filesystem.
func partName(user, hash string) string {
	if user == "" {
		return hash
	}
	return hex.EncodeToString([]byte(user)) + "." + hash
}

// heldBytes is how many bytes the part file at path holds, 0 for no file.
func heldBytes(path string) (int64, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	} else if err != nil {
		return 0, &store.OperationalError{Err: err}
	}
	return info.Size(), nil
}

// appendTo adds data to the part file at path. A write that fails part of
// the way leaves the part file with what was written, and the next call
// reads that as what is held, so the device is told where to go on from.
func appendTo(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return &store.OperationalError{Err: err}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return &store.OperationalError{Err: err}
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return &store.OperationalError{Err: err}
	}
	return nil
}

// finish keeps the whole file the part file at path holds, if it is the
// file hash names, and takes the parts away. A put the store did not take
// leaves them, for the part that tries again.
func finish(ctx context.Context, st *store.Store, path, hash string, size int64) (*Answer, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, &store.OperationalError{Err: err}
	}
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != hash {
		_ = os.Remove(path)
		return nil, fmt.Errorf("the %d bytes received are not the file the hash names (their SHA-256 is %x): the parts are dropped, send the file again from offset 0", size, sum)
	}
	ref, err := st.PutBlob(ctx, data)
	if err != nil {
		return nil, err
	}
	// The blob is kept whether or not its parts go: one that stays is swept
	// after BlobGrace, and a part sent again puts the same file again, which
	// the store answers as it did.
	_ = os.Remove(path)
	return &Answer{Received: size, Blob: ref}, nil
}

// sweep removes the part files that no part has been added to for
// store.BlobGrace, as the prune leaves a blob nothing names for that long:
// an upload a device walked away from. An append moves a file's time, so
// one that goes on is not swept. It is every call's to do, so that nothing
// has to run beside the yard, and what it cannot remove is no failure of
// the call it was made in: the next call tries it again.
func sweep(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	old := time.Now().Add(-store.BlobGrace)
	for _, e := range entries {
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() && info.ModTime().Before(old) {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}
