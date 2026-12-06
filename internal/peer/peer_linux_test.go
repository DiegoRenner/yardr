package peer

import (
	"errors"
	"io/fs"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A process that exits while its stat is read is gone, as one that had
// exited before the open is: the open succeeds, /proc answers the read with
// ESRCH, and every caller takes only fs.ErrNotExist for no process.
// (yardr-sjgk: Exec.Alive returned it as a fault, and a pack contract test
// failed on it in CI.) Linux only, as the seam is: macOS's sysctl answers a
// missing process with no record, which is fs.ErrNotExist already.
func TestProcessExitingMidReadIsGone(t *testing.T) {
	// Serial: it swaps the package's read.
	old := readFile
	readFile = func(name string) ([]byte, error) {
		return nil, &fs.PathError{Op: "read", Path: name, Err: syscall.ESRCH}
	}
	t.Cleanup(func() { readFile = old })

	const pid = 4242
	_, err := Describe(pid)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a process that exits mid-read: %v, want %v", err, fs.ErrNotExist)
	}
	if !strings.Contains(err.Error(), strconv.Itoa(pid)) {
		t.Fatalf("%q does not name pid %d", err, pid)
	}
	if p, err := Parent(pid); err != nil || p != 0 {
		t.Fatalf("parent of a process that exits mid-read = %d, %v, want 0, nil", p, err)
	}
}

// Group lists a process group's members with their program and state, and
// a group with no process is an empty list, not an error.
func TestGroup(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
	pid := cmd.Process.Pid
	// The child is in its group from the fork, but runs sleep only after
	// exec: wait for the name and the sleep, not for wall time.
	var ms []Member
	fuse := time.Now().Add(10 * time.Second) // against a hang only
	for {
		var err error
		if ms, err = Group(pid); err != nil {
			t.Fatal(err)
		}
		if len(ms) == 1 && ms[0].Comm == "sleep" && ms[0].State == 'S' {
			break
		}
		if time.Now().After(fuse) {
			t.Fatalf("Group(%d) = %+v, want one sleep in state S", pid, ms)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if ms[0].PID != pid {
		t.Fatalf("Group(%d) = %+v, want pid %d", pid, ms, pid)
	}

	// No process has a pgid above pid_max, which is at most 2^22.
	if ms, err := Group(1 << 30); err != nil || len(ms) != 0 {
		t.Fatalf("Group of an empty group = %+v, %v, want none, nil", ms, err)
	}
}
