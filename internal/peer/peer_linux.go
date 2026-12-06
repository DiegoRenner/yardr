package peer

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
)

// Linux reports the peer's credentials through SO_PEERCRED, and a
// process's state, start time and parent in /proc/<pid>/stat.
func peerPID(fd int) (int, error) {
	cred, err := unix.GetsockoptUcred(fd, unix.SOL_SOCKET, unix.SO_PEERCRED)
	if err != nil {
		return 0, err
	}
	return int(cred.Pid), nil
}

var procOnce = sync.OnceValue(func() bool {
	_, err := os.Stat("/proc/self/stat")
	return err == nil
})

// HaveStat is false where there is no /proc.
func HaveStat() bool { return procOnce() }

// session is the id of pid's session, which is its leader's pid.
func session(pid int) (int, error) { return unix.Getsid(pid) }

// readFile reads a file under /proc. It is a variable so that a test can
// hand stat the error a process that exits mid-read gives, which no real
// process can be made to give on demand.
var readFile = os.ReadFile

// procStat is what one read of /proc/<pid>/stat says. stat and group both
// read it through readStat, so the two cannot parse it apart.
type procStat struct {
	Stat
	comm string
	pgrp int
}

// stat reads /proc/<pid>/stat. The start time is in clock ticks after
// boot. A pid with no process is fs.ErrNotExist, and so is one that exits
// while its stat is read.
func stat(pid int) (Stat, error) {
	p, err := readStat(pid)
	return p.Stat, err
}

// group scans /proc for the processes of process group pgid. A process
// that goes between the listing and its read was not there.
func group(pgid int) ([]Member, error) {
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var ms []Member
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		p, err := readStat(pid)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if p.pgrp == pgid {
			ms = append(ms, Member{PID: pid, Comm: p.comm, State: p.State})
		}
	}
	// ReadDir sorts by name, and "10" comes before "9".
	slices.SortFunc(ms, func(a, b Member) int { return a.PID - b.PID })
	return ms, nil
}

func readStat(pid int) (procStat, error) {
	b, err := readFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if errors.Is(err, unix.ESRCH) {
		// A process that goes after the open found it answers the read with
		// ESRCH, where one gone before the open is ENOENT. Callers take only
		// fs.ErrNotExist for no process, so both must read as that.
		return procStat{}, fmt.Errorf("pid %d: %w", pid, fs.ErrNotExist)
	}
	if err != nil {
		return procStat{}, err
	}
	// The command name may hold spaces and parentheses: it is between the
	// first '(' and the last ')', and the fields resume after that. State is
	// field 3, ppid field 4, pgrp field 5, starttime field 22.
	i := bytes.LastIndexByte(b, ')')
	j := bytes.IndexByte(b, '(')
	if i < 0 || j < 0 || j > i {
		return procStat{}, fmt.Errorf("pid %d: unexpected stat %q", pid, b)
	}
	f := strings.Fields(string(b[i+1:]))
	if len(f) < 20 {
		return procStat{}, fmt.Errorf("pid %d: unexpected stat %q", pid, b)
	}
	ppid, err := strconv.Atoi(f[1])
	if err != nil {
		return procStat{}, fmt.Errorf("pid %d: ppid: %w", pid, err)
	}
	pgrp, err := strconv.Atoi(f[2])
	if err != nil {
		return procStat{}, fmt.Errorf("pid %d: pgrp: %w", pid, err)
	}
	start, err := strconv.ParseUint(f[19], 10, 64)
	if err != nil {
		return procStat{}, fmt.Errorf("pid %d: start time: %w", pid, err)
	}
	return procStat{
		Stat: Stat{State: f[0][0], Start: start, PPID: ppid},
		comm: string(b[j+1 : i]),
		pgrp: pgrp,
	}, nil
}
