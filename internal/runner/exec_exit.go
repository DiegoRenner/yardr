package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"yardr.dev/yardr/internal/dispatch"
)

// An exec group with exit=outcome has its script's exit read by the yard: the
// handle carries exitKey, the file the process's exit is left in when it ends
// (the session log's name and ".exit"), and Exit reads it back. The file holds
// a line for each process that ended, "<pid> <start> <status>", the status as
// sh reports it (128 plus the signal for a process a signal ended), appended
// and found by pid and start time, so that the sessions of a group that sets
// log share one file. Two waiters leave a line: the reaper Start runs and,
// once a daemon has replaced itself and that goroutine is gone, Alive, which
// reaps the zombie nothing else waits for. A process that ended where neither
// could wait (the daemon restarted under another pid, leaving its children to
// init) has no line, and its session ends as died.
const exitKey = "exit"

// reapKey tells the process a reaper waits for from a later one with its pid.
type reapKey struct {
	pid   int
	start uint64
}

// exitBytes bounds what is read of the end of a log or an exit file.
const exitBytes = 64 << 10

// reap waits for cmd's process in the background, so that it does not linger
// as a zombie, and leaves its exit where Exit reads it when h names the file.
// The goroutine dies when the daemon replaces itself; Alive reaps then.
func (e *Exec) reap(cmd *exec.Cmd, h map[string]any) {
	path, _ := h[exitKey].(string)
	if path == "" {
		go func() { _ = cmd.Wait() }()
		return
	}
	pid := cmd.Process.Pid
	start, _ := UintOf(h["start"])
	key, done := reapKey{pid, start}, make(chan struct{})
	e.reaping.Store(key, done)
	go func() {
		// The line is written before Exit stops waiting for it.
		defer close(done)
		defer e.reaping.Delete(key)
		_ = cmd.Wait()
		// Nil where Alive reaped it first, which left the status itself.
		if ps := cmd.ProcessState; ps != nil {
			if ws, ok := ps.Sys().(syscall.WaitStatus); ok {
				e.leaveExit(path, pid, start, ws)
			}
		}
	}()
}

// reapExited reaps the session's process if it is a child of this daemon that
// has exited, which no reaper waits for any more, and leaves its exit when the
// handle names the file. It reports whether it reaped one.
func (e *Exec) reapExited(h map[string]any, pid int) bool {
	var ws syscall.WaitStatus
	if wpid, _ := syscall.Wait4(pid, &ws, syscall.WNOHANG, nil); wpid != pid {
		return false
	}
	if path, _ := h[exitKey].(string); path != "" {
		start, _ := UintOf(h["start"])
		e.leaveExit(path, pid, start, ws)
	}
	return true
}

// leaveExit appends the exit of the process pid, started at start, to path.
// A line that cannot be written leaves the session with no exit, which ends it
// as died, as it ended before the setting: said in the log.
func (e *Exec) leaveExit(path string, pid int, start uint64, ws syscall.WaitStatus) {
	code := ws.ExitStatus()
	if ws.Signaled() {
		code = 128 + int(ws.Signal())
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err == nil {
		_, err = fmt.Fprintf(f, "%d %d %d\n", pid, start, code)
		err = errors.Join(err, f.Close())
	}
	if err != nil && e.Log != nil {
		e.Log.Warn("exit of an exec session not recorded: its session ends as died", "pid", pid, "file", path, "err", err)
	}
}

// Exit is how the session's process ended and the end of its log
// (dispatch.Exiter). ok is false where the handle names no file (the group
// had no exit setting when the session started) or the file holds no line for
// this process. The process is gone when this is asked, and a reaper of this
// daemon that has not finished leaving its line is waited for, so that a pass
// that found the process gone does not find no exit.
func (e *Exec) Exit(ctx context.Context, h map[string]any, lines int) (dispatch.Exit, bool) {
	path, _ := h[exitKey].(string)
	pid, err := pidOf(h)
	if path == "" || err != nil {
		return dispatch.Exit{}, false
	}
	start, _ := UintOf(h["start"])
	if done, ok := e.reaping.Load(reapKey{pid, start}); ok {
		select {
		case <-done.(chan struct{}):
		case <-ctx.Done():
		}
	}
	code, ok := exitLine(path, pid, start)
	if !ok {
		return dispatch.Exit{}, false
	}
	x := dispatch.Exit{Code: code}
	if log, _ := h["log"].(string); log != "" {
		// A log that cannot be read says so without its local path in the note:
		// the exit moves the bead all the same.
		if b, err := readEnd(log, exitBytes); err != nil {
			x.Tail = "(log not readable)"
		} else {
			x.Tail = dispatch.CutTail(string(b), lines)
		}
	}
	return x, true
}

// exitLine is the status the last line of the file at path that names the
// process pid, started at start, holds.
func exitLine(path string, pid int, start uint64) (code int, ok bool) {
	b, err := readEnd(path, exitBytes)
	if err != nil {
		return 0, false
	}
	lines := strings.Split(string(b), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		var p, status int
		var st uint64
		if n, _ := fmt.Sscanf(lines[i], "%d %d %d", &p, &st, &status); n == 3 && p == pid && st == start {
			return status, true
		}
	}
	return 0, false
}

// readEnd is the last limit bytes of the file at path, from the start of a
// line: where the read begins inside the file, what precedes its first line
// break is left out, as part of a line it has no start of.
func readEnd(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	from := max(info.Size()-limit, 0)
	b, err := io.ReadAll(io.NewSectionReader(f, from, info.Size()-from))
	if _, rest, cut := bytes.Cut(b, []byte{'\n'}); err == nil && from > 0 && cut {
		b = rest
	}
	return b, err
}
