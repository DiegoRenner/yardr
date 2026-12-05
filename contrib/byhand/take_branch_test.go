package byhand

// These tests run take-branch the way its exec group does, with the
// environment the exec runner gives it, against real git: the yard's
// checkout of a depot, a bare repository as its origin, and a clone of that
// as the person's machine, which pushes. The yardr the script calls is a
// stand-in: it prints a canned bead show --json, with take.base where the
// case has one, and records the done, note and hold it is given. Nothing is
// built and no server runs.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/scripttest"
)

func TestMain(m *testing.M) {
	// Nothing from a yardr (or git hook) running these tests may reach the
	// script or the git it runs.
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "YARDR_") || strings.HasPrefix(k, "GIT_") {
			os.Unsetenv(k)
		}
	}
	code := m.Run()
	scripttest.Remove()
	os.Exit(code)
}

const bead = "b1"

// world is one case's repositories and stand-in.
type world struct {
	repo, origin, laptop string
	base                 string // the commit the take named, on main
	bin, log, show       string // the stand-in yardr, what it recorded, what bead show prints
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{repo: scripttest.SeedRepo(t), origin: t.TempDir(), laptop: filepath.Join(t.TempDir(), "laptop")}
	scripttest.Git(t, w.origin, "init", "-q", "--bare", "-b", "main")
	scripttest.Git(t, w.repo, "commit", "-q", "--allow-empty", "-m", "base")
	scripttest.Git(t, w.repo, "remote", "add", "origin", w.origin)
	scripttest.Git(t, w.repo, "push", "-q", "origin", "main")
	scripttest.Git(t, filepath.Dir(w.laptop), "clone", "-q", w.origin, w.laptop)
	w.base = rev(t, w.repo, "main")

	dir := t.TempDir()
	w.bin, w.log, w.show = filepath.Join(dir, "yardr"), filepath.Join(dir, "calls"), filepath.Join(dir, "show.json")
	scripttest.Write(t, w.bin, fmt.Sprintf(`case "$1 $2" in
"bead show") cat '%[1]s'; exit ;;
esac
printf '%%s\n' "$*" >>'%[2]s'
case "$*" in *"--note -"*) cat >>'%[2]s' ;; esac
`, w.show, w.log))
	w.setBase(t, w.base)
	return w
}

// setBase writes what bead show prints: take.base in the metadata where base
// is not empty. The body names another commit as take.base inside its text,
// escaped as JSON escapes it, which the script must not read as the key.
func (w *world) setBase(t *testing.T, base string) {
	t.Helper()
	meta := `"model": "opus"`
	if base != "" {
		meta += `, "take.base": "` + base + `"`
	}
	show := `{
  "id": "` + bead + `",
  "body": "set \"take.base\": \"` + strings.Repeat("e", 40) + `\" by hand",
  "metadata": {` + meta + `}
}
`
	if err := os.WriteFile(w.show, []byte(show), 0o600); err != nil {
		t.Fatal(err)
	}
}

// push commits on the person's yard/<bead>, made from start where it is
// new, and pushes it; it returns the pushed head.
func (w *world) push(t *testing.T, start, msg string) string {
	t.Helper()
	if _, err := git(w.laptop, "rev-parse", "--verify", "-q", "refs/heads/yard/"+bead); err != nil {
		scripttest.Git(t, w.laptop, "switch", "-q", "-c", "yard/"+bead, start)
	}
	scripttest.Git(t, w.laptop, "commit", "-q", "--allow-empty", "-m", msg)
	scripttest.Git(t, w.laptop, "push", "-q", "origin", "yard/"+bead)
	return rev(t, w.laptop, "HEAD")
}

// run runs take-branch as its exec group does and returns its exit code and
// what the stand-in recorded.
func (w *world) run(t *testing.T, env ...string) (int, string) {
	t.Helper()
	if err := os.WriteFile(w.log, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("./take-branch")
	cmd.Env = append(scripttest.GitEnv(), "YARDR_BEAD="+bead, "YARDR_DEPOT=web", "YARDR_DEPOT_PATH="+w.repo,
		"YARDR_DEPOT_KIND=git", "YARDR_BASE=main", "YARDR_BRANCH=yard/"+bead, "YARDR_BIN="+w.bin)
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	code := 0
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	calls, rerr := os.ReadFile(w.log)
	if rerr != nil {
		t.Fatal(rerr)
	}
	t.Logf("take-branch printed:\n%s\nthe stand-in yardr was given:\n%s", out, calls)
	if _, err := git(w.repo, "rev-parse", "--verify", "-q", "refs/yardr/returned/"+bead); err == nil {
		t.Error("the fetched ref refs/yardr/returned/" + bead + " was left behind")
	}
	return code, string(calls)
}

// outcome names how a run ended, from the first call the stand-in recorded.
func outcome(calls string) string {
	first, _, _ := strings.Cut(calls, "\n")
	switch {
	case strings.HasPrefix(first, "bead done "+bead+" --outcome failed"):
		return "failed"
	case strings.HasPrefix(first, "bead done "+bead):
		return "done"
	case strings.HasPrefix(first, "bead note "+bead) && strings.Contains(calls, "\nbead hold "+bead):
		return "hold"
	}
	return "none: " + calls
}

func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = scripttest.GitEnv()
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func rev(t *testing.T, dir, ref string) string {
	t.Helper()
	out, err := git(dir, "rev-parse", "--verify", ref)
	if err != nil {
		t.Fatalf("rev-parse %s in %s: %v: %s", ref, dir, err, out)
	}
	return out
}

func TestTakeBranch(t *testing.T) {
	for _, tc := range []struct {
		name   string
		env    []string
		remote string // replace origin's URL before the run
		// setup readies the world and returns the commit the local
		// yard/<bead> must be at after the run, "" for no branch.
		setup        func(t *testing.T, w *world) string
		want         string // the outcome
		words        string // in what the stand-in was given
		notWords     string // absent from what the stand-in was given
		mustNotExist string // local ref that must not be created
	}{{
		name:  "a good push",
		setup: func(t *testing.T, w *world) string { return w.push(t, w.base, "work") },
		want:  "done", words: "took yard/" + bead + " at ",
	}, {
		name:  "a depot with an empty base",
		env:   []string{"YARDR_BASE="},
		setup: func(t *testing.T, w *world) string { return w.push(t, w.base, "work") },
		want:  "done", words: "took yard/" + bead + " at ",
	}, {
		name: "unrelated history",
		setup: func(t *testing.T, w *world) string {
			scripttest.Git(t, w.laptop, "switch", "-q", "--orphan", "yard/"+bead)
			scripttest.Git(t, w.laptop, "commit", "-q", "--allow-empty", "-m", "elsewhere")
			scripttest.Git(t, w.laptop, "push", "-q", "origin", "yard/"+bead)
			return ""
		},
		want: "failed", words: "is not built on",
	}, {
		name:  "a missing branch",
		setup: func(t *testing.T, w *world) string { return "" },
		want:  "failed", words: "could not fetch yard/" + bead,
	}, {
		name:   "a fetch error does not disclose remote credentials",
		remote: "http://user:secret@127.0.0.1:0/repo",
		setup:  func(t *testing.T, w *world) string { return "" },
		want:   "failed", words: "unable to access 'http://127.0.0.1:0/repo",
		notWords: "secret",
	}, {
		name: "a branch for another bead",
		env:  []string{"YARDR_BRANCH=yard/other"},
		setup: func(t *testing.T, w *world) string {
			head := w.push(t, w.base, "work")
			scripttest.Git(t, w.laptop, "push", "-q", "origin", head+":refs/heads/yard/other")
			return ""
		},
		want: "hold", words: "is not this bead's branch",
		mustNotExist: "refs/heads/yard/other",
	}, {
		name: "no commit beyond the base",
		setup: func(t *testing.T, w *world) string {
			scripttest.Git(t, w.laptop, "push", "-q", "origin", w.base+":refs/heads/yard/"+bead)
			return ""
		},
		want: "failed", words: "no commit beyond it",
	}, {
		name: "a local branch the head does not come after",
		setup: func(t *testing.T, w *world) string {
			scripttest.Git(t, w.repo, "switch", "-q", "-c", "yard/"+bead)
			scripttest.Git(t, w.repo, "commit", "-q", "--allow-empty", "-m", "the yard's own")
			scripttest.Git(t, w.repo, "switch", "-q", "main")
			local := rev(t, w.repo, "yard/"+bead)
			w.push(t, w.base, "work")
			return local
		},
		want: "failed", words: "fast-forward only",
	}, {
		name: "no take.base",
		setup: func(t *testing.T, w *world) string {
			w.setBase(t, "")
			w.push(t, w.base, "work")
			return ""
		},
		want: "hold", words: "has no take.base",
	}} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			wantRef := tc.setup(t, w)
			if tc.remote != "" {
				scripttest.Git(t, w.repo, "remote", "set-url", "origin", tc.remote)
			}
			code, calls := w.run(t, tc.env...)
			if code != 0 {
				t.Fatalf("take-branch exited %d", code)
			}
			if got := outcome(calls); got != tc.want {
				t.Fatalf("outcome %s, want %s", got, tc.want)
			}
			if !strings.Contains(calls, tc.words) {
				t.Errorf("what the stand-in was given does not say %q", tc.words)
			}
			if tc.notWords != "" && strings.Contains(calls, tc.notWords) {
				t.Errorf("what the stand-in was given contains %q", tc.notWords)
			}
			got, _ := git(w.repo, "rev-parse", "--verify", "-q", "refs/heads/yard/"+bead)
			if got != wantRef {
				t.Errorf("the local yard/%s is at %q, want %q", bead, got, wantRef)
			}
			if tc.mustNotExist != "" {
				if got, err := git(w.repo, "rev-parse", "--verify", "-q", tc.mustNotExist); err == nil {
					t.Errorf("the local ref %s was created at %s", tc.mustNotExist, got)
				}
			}
		})
	}
}

// TestTakeBranchRetry is a second round: review failed the first push, the
// bead went back to the person, and their second push builds on the first.
// The review stage left the branch checked out in a worktree, which moves
// with it.
func TestTakeBranchRetry(t *testing.T) {
	w := newWorld(t)
	first := w.push(t, w.base, "work")
	if _, calls := w.run(t); outcome(calls) != "done" {
		t.Fatalf("the first round: outcome %s, want done", outcome(calls))
	}
	wt := filepath.Join(t.TempDir(), "wt")
	scripttest.Git(t, w.repo, "worktree", "add", "-q", wt, "yard/"+bead)
	if got := rev(t, wt, "HEAD"); got != first {
		t.Fatalf("the worktree is at %s, want %s", got, first)
	}
	second := w.push(t, "", "fix what review found")
	if _, calls := w.run(t); outcome(calls) != "done" {
		t.Fatalf("the second round: outcome %s, want done", outcome(calls))
	}
	if got := rev(t, w.repo, "yard/"+bead); got != second {
		t.Errorf("yard/%s is at %s, want %s", bead, got, second)
	}
	if got := rev(t, wt, "HEAD"); got != second {
		t.Errorf("the worktree's HEAD is at %s, want %s", got, second)
	}
	if out, err := git(wt, "status", "--porcelain"); err != nil || out != "" {
		t.Errorf("the worktree is not clean after the move: %v: %s", err, out)
	}
}

// A dir depot has no branch to take: the script refuses to run, before it
// asks the yard anything.
func TestTakeBranchDirDepot(t *testing.T) {
	w := newWorld(t)
	code, calls := w.run(t, "YARDR_DEPOT_KIND=dir")
	if code != 2 {
		t.Errorf("take-branch exited %d for a dir depot, want 2", code)
	}
	if calls != "" {
		t.Errorf("take-branch called yardr for a dir depot: %s", calls)
	}
}
