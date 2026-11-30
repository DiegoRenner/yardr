package isolatedyard

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/testload"
)

// stockMapping runs stock-mapping.
func stockMapping(t *testing.T, env []string, args ...string) (string, int) {
	t.Helper()
	return stockScript(t, "stock-mapping", env, args...)
}

// TestStockMappingRefuses holds stock-mapping to the two yards it takes, both
// made by `bare` and nothing has used, and the one it makes of them, and has
// it refuse any other before it runs a command in either: a directory of files
// stands for each yard (fakeStockYard), and its D/e fails the test when it is
// run.
func TestStockMappingRefuses(t *testing.T) {
	t.Parallel()
	yard := func(mark, herdr, used bool) func(*testing.T) string {
		return func(t *testing.T) string {
			t.Helper()
			return fakeStockYard(t, "stock-mapping", mark, herdr, used)
		}
	}
	// good is a yard the script takes: marked, with no herdr, and unused.
	good, noYard, madeByUp, used := yard(true, false, false), yard(false, false, false), yard(true, true, false), yard(true, false, true)
	named := func(yards ...func(*testing.T) string) func(*testing.T) []string {
		return func(t *testing.T) []string {
			var args []string
			for _, y := range yards {
				args = append(args, y(t))
			}
			return args
		}
	}
	usage := func([]string) string { return "usage: stock-mapping A B" }
	// refusing says what the script names of the yard it refuses: its letter and
	// its directory, so that the builder knows which of the two to look at.
	refusing := func(at int, letter, why string) func([]string) string {
		return func(args []string) string { return letter + " " + args[at] + " " + why }
	}
	for _, tc := range []struct {
		name string
		args func(t *testing.T) []string
		env  []string
		code int
		said func(args []string) string
	}{
		{"no yard named", named(), nil, 2, usage},
		{"one yard named", named(good), nil, 2, usage},
		{"three yards named", named(good, good, good), nil, 2, usage},
		{"A is no yard", named(noYard, good), nil, 2, refusing(0, "A", "was not made by isolated-yard")},
		{"B is no yard", named(good, noYard), nil, 2, refusing(1, "B", "was not made by isolated-yard")},
		{"A was made by up", named(madeByUp, good), nil, 1, refusing(0, "A", "was made by isolated-yard up")},
		{"B was made by up", named(good, madeByUp), nil, 1, refusing(1, "B", "was made by isolated-yard up")},
		{"A has been used", named(used, good), nil, 1, refusing(0, "A", "has a yard already")},
		{"B has been used", named(good, used), nil, 1, refusing(1, "B", "has a yard already")},
		{"A and B are one yard", func(t *testing.T) []string { d := good(t); return []string{d, d} }, nil, 2,
			func(args []string) string { return "A and B are the same yard (" + args[0] + ")" }},
		{"a fuse that is no number", named(good, good), []string{"STOCK_MAPPING_WAIT=ten"}, 2,
			func([]string) string { return "STOCK_MAPPING_WAIT must be a whole number of seconds" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			args := tc.args(t)
			out, code := stockMapping(t, tc.env, args...)
			if said := tc.said(args); code != tc.code || !strings.Contains(out, said) {
				t.Fatalf("stock-mapping %s: exit %d, printed %q; want exit %d and %q", strings.Join(args, " "), code, out, tc.code, said)
			}
			if strings.Contains(out, "ran a command in a yard it refuses") {
				t.Fatalf("stock-mapping ran a command in a yard it refuses: %q", out)
			}
		})
	}
}

// TestStockMapping stocks two bare yards and reads back through yardr what the
// view of the first draws as the card that asks who an unmapped sender is: the
// one ask of the yard's, the sender it names, and the linked yard's crew
// member among its options. It starts two servers, two daemons and a pairing,
// and takes a port of a range that no other run of the script may take at the
// same moment, so like TestStockView it runs in the quiet run alone
// (docs/testing.md R6).
func TestStockMapping(t *testing.T) {
	if os.Getenv("YARDR_QUIET_RUN") == "" {
		t.Skip("stock-mapping's two yards, their daemons and a pairing take a minute, and the listener takes a port of a range one run at a time may have, so the test runs in the quiet run only, which sets YARDR_QUIET_RUN=1 (docs/testing.md R6)")
	}
	// Two yards of their own: a directory each under /tmp and a home that
	// nothing else shares. The first call of bare makes the test parallel.
	a := bare(t)
	b := bareEnv(t, nil)
	// Each wait of the script is written for an idle box, and the fuse of it is
	// scaled to the machine as this suite's own are.
	fuse := "STOCK_MAPPING_WAIT=" + strconv.Itoa(int(testload.Scale(60*time.Second)/time.Second))
	out, code := stockMapping(t, []string{fuse}, a, b)
	if code != 0 {
		t.Fatalf("stock-mapping %s %s: exit %d\n%s", a, b, code, out)
	}
	yardr := func(d, operator string, v any, args ...string) {
		t.Helper()
		if code := drive(t, d, v, append([]string{"--actor", operator}, args...)...); code != 0 {
			t.Fatalf("yardr %s in %s: exit %d, %+v", strings.Join(args, " "), d, code, v)
		}
	}

	// The card: the one open ask of the yard's on A, for ada, about a sender
	// that the script says it sent from.
	var asks []struct {
		Bead     string `json:"bead"`
		Ask      uint64 `json:"ask"`
		To       string `json:"to"`
		Question string `json:"question"`
		State    string `json:"state"`
	}
	yardr(a, "ada", &asks, "bead", "list", "--asked-by", "yard")
	if len(asks) != 1 || asks[0].To != "ada" || asks[0].State != "open" {
		t.Fatalf("A has asks %+v from the yard, want the one open card for ada", asks)
	}
	card := asks[0]
	m := regexp.MustCompile(`^A message reached linear from (\S+)\. Who is this\?$`).FindStringSubmatch(card.Question)
	if m == nil {
		t.Fatalf("the card asks %q, want \"A message reached linear from <the id>. Who is this?\"", card.Question)
	}
	sender := m[1]
	for _, line := range []string{
		"  delivery    from " + sender + ", held on the card",
		"  card        " + card.Bead + " ask " + strconv.FormatUint(card.Ask, 10) + " on A, to ada: " + card.Question,
	} {
		if !slices.Contains(strings.Split(out, "\n"), line) {
			t.Errorf("stock-mapping did not print %q", line)
		}
	}

	// What the card offers is what it kept when it was written, on the ask.
	var bead struct {
		Notes []struct {
			Kind string `json:"kind"`
			Seq  uint64 `json:"seq"`
			Text string `json:"text"`
		} `json:"notes"`
	}
	yardr(a, "ada", &bead, "bead", "show", card.Bead)
	var ask struct {
		Options []struct {
			Label string `json:"label"`
		} `json:"options"`
		Identity struct {
			Source string   `json:"source"`
			Sender string   `json:"sender"`
			Users  []string `json:"users"`
			Crew   []string `json:"crew"`
			Held   int      `json:"held"`
		} `json:"identity"`
	}
	found := false
	for _, n := range bead.Notes {
		if n.Kind == "ask" && n.Seq == card.Ask {
			found = true
			if err := json.Unmarshal([]byte(n.Text), &ask); err != nil {
				t.Fatalf("ask %d on %s is no JSON: %v\n%s", card.Ask, card.Bead, err, n.Text)
			}
		}
	}
	if !found {
		t.Fatalf("%s has no ask %d among its notes: %+v", card.Bead, card.Ask, bead.Notes)
	}
	var labels []string
	for _, o := range ask.Options {
		labels = append(labels, o.Label)
	}
	if !slices.Contains(labels, "mayor@north") {
		t.Errorf("the card offers %q, want the linked yard's mayor@north among them", labels)
	}
	if id := ask.Identity; id.Source != "linear" || id.Sender != sender || !slices.Equal(id.Users, []string{"ada", "jo"}) || !slices.Equal(id.Crew, []string{"mayor@north"}) || id.Held != 1 {
		t.Errorf("the card maps %+v, want linear's %s, the users ada and jo, the crew mayor@north and one delivery held", id, sender)
	}

	// The link the card's crew came from, and the two yards as the script
	// names them: A has the yardmaster removed, B has the mayor.
	var link struct {
		Peer struct {
			Name string `json:"name"`
			Said struct {
				Roster []struct {
					Name string `json:"name"`
					Kind string `json:"kind"`
				} `json:"roster"`
			} `json:"said"`
		} `json:"peer"`
	}
	yardr(a, "ada", &link, "peer", "show", "north")
	if r := link.Peer.Said.Roster; link.Peer.Name != "north" || len(r) != 1 || r[0].Name != "mayor" || r[0].Kind != "crew" {
		t.Errorf("A's link %+v, want north, which says that it exposes the crew member mayor", link.Peer)
	}
	crewOf := func(d, operator string) []string {
		t.Helper()
		var crew []struct {
			Name string `json:"name"`
		}
		yardr(d, operator, &crew, "crew", "list")
		var names []string
		for _, c := range crew {
			names = append(names, c.Name)
		}
		return names
	}
	if got := crewOf(a, "ada"); len(got) != 0 {
		t.Errorf("A has crew %q, want none: its yardmaster is removed, since a bare yard cannot start it", got)
	}
	if got := crewOf(b, "hal"); !slices.Equal(got, []string{"mayor"}) {
		t.Errorf("B has crew %q, want mayor alone", got)
	}
	for _, want := range []struct{ yard, operator, name string }{{a, "ada", "kestrel"}, {b, "hal", "north"}} {
		var name struct {
			Value string `json:"value"`
		}
		yardr(want.yard, want.operator, &name, "settings", "get", "name")
		if name.Value != want.name {
			t.Errorf("settings get name in %s: %q, want %s", want.yard, name.Value, want.name)
		}
	}

	// The listener is on the port the script printed, of the range it tries,
	// and each daemon runs: the script leaves them for the builder.
	port := regexp.MustCompile(`(?m)^listener: 127\.0\.0\.1:(\d+) is free`).FindStringSubmatch(out)
	if port == nil {
		t.Fatalf("stock-mapping named no port for the listener:\n%s", out)
	}
	if n, _ := strconv.Atoi(port[1]); n < 18700 || n > 18799 {
		t.Errorf("stock-mapping took port %d, want one from 18700 to 18799", n)
	}
	var addr struct {
		Value string `json:"value"`
	}
	yardr(a, "ada", &addr, "settings", "get", "hook_addr")
	if addr.Value != "127.0.0.1:"+port[1] {
		t.Errorf("A's hook_addr is %q, want the port the script printed, 127.0.0.1:%s", addr.Value, port[1])
	}
	for _, d := range []string{a, b} {
		var daemon struct {
			Running bool `json:"running"`
		}
		if code := drive(t, d, &daemon, "daemon", "status"); code != 0 || !daemon.Running {
			t.Errorf("the daemon of %s: exit %d, running %v; want it left running", d, code, daemon.Running)
		}
	}

	// The last lines are the two commands that serve the view of A, and the
	// README's section has the command that makes the yards and the same two,
	// so the one cannot drift from the other.
	readme, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(readme), "\n## Stocking a yard for the mapping card\n")
	if !ok {
		t.Fatal("the README has no section \"Stocking a yard for the mapping card\"")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	if !strings.Contains(section, "\ncontrib/isolated-yard/stock-mapping A B") {
		t.Error("the README's section does not hold the line contrib/isolated-yard/stock-mapping A B")
	}
	for _, line := range []string{
		a + "/e yardr web serve --as ada --addr 127.0.0.1:0 --pages-addr 127.0.0.1:0 > " + a + "/web.log 2>&1 &",
		a + "/e yardr web open --print",
	} {
		if !slices.Contains(strings.Split(out, "\n"), line) {
			t.Errorf("stock-mapping did not print %q", line)
		}
		if !strings.Contains(section, "\n"+strings.ReplaceAll(line, a, "A")) {
			t.Errorf("the README's section does not hold %q as a line", strings.ReplaceAll(line, a, "A"))
		}
	}

	// Yards it has stocked have a yard: a second run is refused, not stacked on
	// the first.
	if again, code := stockMapping(t, nil, a, b); code != 1 || !strings.Contains(again, "has a yard already") {
		t.Errorf("stock-mapping on the stocked yards: exit %d, printed %q; want exit 1 and a refusal", code, again)
	}
}
