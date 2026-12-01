package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/store"
)

// The tests' stores do not wait for the disk (store.NoSyncEnv). storetest
// says so for every other package's; it imports this one, so here it is
// said again.
func TestMain(m *testing.M) {
	if os.Getenv(store.NoSyncEnv) == "" {
		os.Setenv(store.NoSyncEnv, "1")
	}
	os.Exit(m.Run())
}

func TestProvidersListsGroupsCrewAndModels(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "yard.db"), agents.Catalogue())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close(context.Background())
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.SetSetting(ctx, store.DefaultKindSetting, "claude", "jo"))
	must(st.PutGroup(ctx, store.Group{Name: "builders", Runner: "herdr", Config: map[string]any{"kind": "claude", "model": "opus"}}, "jo"))
	_, err = st.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr", Config: map[string]any{"model": "sonnet"}}, "jo")
	must(err)
	_, err = st.PutCrew(ctx, store.CrewMember{Name: "coder", Runner: "herdr", Config: map[string]any{"kind": "codex"}}, "jo")
	must(err)

	oldModels, oldLister := providersModels, providersHasModelLister
	t.Cleanup(func() {
		providersModels, providersHasModelLister = oldModels, oldLister
	})
	providersHasModelLister = func(kind string) bool { return kind == "claude" || kind == "codex" }
	providersModels = func(h store.Harness, ctx context.Context) ([]string, error) {
		if h.Kind == "claude" {
			return []string{"opus", "sonnet"}, nil
		}
		if h.Kind == "codex" {
			return nil, errors.New("codex models unavailable")
		}
		return nil, nil
	}

	board, err := providersBoard(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	var claude *ProviderKind
	for i := range board.Kinds {
		if board.Kinds[i].Kind == "claude" {
			claude = &board.Kinds[i]
		}
		if board.Kinds[i].Kind == "grok" && board.Kinds[i].ModelsUnknown != "not in use" {
			t.Errorf("grok models_unknown = %q, want not in use", board.Kinds[i].ModelsUnknown)
		}
	}
	if claude == nil {
		t.Fatal("claude kind absent")
	}
	if !claude.InUse || len(claude.Groups) != 1 || claude.Groups[0].Name != "builders" || claude.Groups[0].Model != "opus" ||
		len(claude.Crew) != 1 || claude.Crew[0].Name != "yardmaster" || claude.Crew[0].Model != "sonnet" {
		t.Fatalf("claude row = %+v", claude)
	}
	if len(claude.Models) != 2 || claude.ModelsUnknown != "" {
		t.Fatalf("claude models = %v, unknown %q", claude.Models, claude.ModelsUnknown)
	}
	var codex *ProviderKind
	for i := range board.Kinds {
		if board.Kinds[i].Kind == "codex" {
			codex = &board.Kinds[i]
		}
	}
	if codex == nil || !codex.InUse || len(codex.Crew) != 1 || codex.Crew[0].Name != "coder" ||
		codex.Crew[0].Model != "" || codex.ModelsUnknown != "codex models unavailable" {
		t.Fatalf("codex row = %+v", codex)
	}
	data, err := json.Marshal(board)
	if err != nil {
		t.Fatal(err)
	}
	var encoded struct {
		Kinds []struct {
			Kind          string          `json:"kind"`
			Models        json.RawMessage `json:"models"`
			ModelsUnknown string          `json:"models_unknown"`
		} `json:"kinds"`
	}
	if err := json.Unmarshal(data, &encoded); err != nil {
		t.Fatal(err)
	}
	for _, row := range encoded.Kinds {
		if row.Kind == "codex" {
			if string(row.Models) != `[]` || row.ModelsUnknown != "codex models unavailable" {
				t.Fatalf("codex JSON row = %s", data)
			}
			return
		}
	}
	t.Fatalf("codex JSON row absent: %s", data)
}

// Only the process that owns the store records webhook deliveries or logs
// events of any kind; over the socket a client may log dispatch decisions
// and nothing else, so it cannot forge a `hook` event.
func TestSocketCannotForgeEvents(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "yard.db"), agents.Catalogue())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close(context.Background())
	sock := socket(t)
	h := Handler(st, nil)
	serve(t, sock, h.ServeHTTP)
	c := NewClient(sock)
	ctx := context.Background()

	for _, m := range []string{"RecordHook", "LogEvent"} {
		err := c.call(ctx, m, nil, "linear", map[string]any{"type": "comment"}, []byte("{}"))
		if err == nil || !strings.Contains(err.Error(), "no such method "+m) {
			t.Errorf("%s over the socket: %v", m, err)
		}
	}
	if err := c.LogDispatch(ctx, "", "hook", "hook:linear", map[string]any{"source": "linear"}); err == nil {
		t.Error("LogDispatch accepted a hook event")
	}
	if err := c.LogDispatch(ctx, "", "daemon_replaced", "yard", nil); err != nil {
		t.Fatalf("dispatch event: %v", err)
	}
	evs, err := st.Events(ctx, "", 10)
	if err != nil || len(evs) != 1 || evs[0].Kind != "daemon_replaced" {
		t.Fatalf("events: %+v %v", evs, err)
	}
}

// The witness header is the user and their authentication time in seconds
// since the epoch, apart by one space; anything else refuses the call. No
// second before the epoch counts: one names no authentication time, which
// the gate refuses in its own words.
func TestParseFreshWitness(t *testing.T) {
	t.Parallel()
	at := time.Unix(1_700_000_000, 0).UTC()
	for _, c := range []struct {
		name string
		raw  string
		want store.FreshWitness
		ok   bool
	}{
		{"user and time", "jo 1700000000", store.FreshWitness{User: "jo", AuthTime: at}, true},
		{"no time before the epoch", "jo 0", store.FreshWitness{User: "jo"}, true},
		{"before the epoch", "jo -3", store.FreshWitness{User: "jo"}, true},
		{"no user", " 1700000000", store.FreshWitness{}, false},
		{"no time", "jo", store.FreshWitness{}, false},
		{"no time after the space", "jo ", store.FreshWitness{}, false},
		{"a time that is no number", "jo now", store.FreshWitness{}, false},
		{"a second space", "jo 1700000000 x", store.FreshWitness{}, false},
		{"empty", "", store.FreshWitness{}, false},
	} {
		fw, err := parseFreshWitness(c.raw)
		if ok := err == nil; ok != c.ok {
			t.Errorf("%s: err = %v, want ok %v", c.name, err, c.ok)
			continue
		}
		if c.ok && fw != c.want {
			t.Errorf("%s: witness = %+v, want %+v", c.name, fw, c.want)
		}
	}
}

// A fresh sign-in crosses the socket on its header: the store's gate reads
// it back and witnesses the approval, a stale one is refused there, and a
// header that names no user and time refuses the call before it is made.
func TestSocketCarriesAFreshWitness(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "yard.db"), agents.Catalogue())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close(context.Background())
	ctx := context.Background()
	if err := st.SetSetting(ctx, store.OperatorSetting, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, store.WebJWTPrivilegedSessionMaxAgeSetting, "15m", "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr", Dir: "/yard",
		Config: map[string]any{"kind": "claude", "args": []string{"--careful"}}}, "jo"); err != nil {
		t.Fatal(err)
	}
	b, err := st.CreateBead(ctx, store.NewBead{Title: "the users"}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	ask := func(name string) uint64 {
		t.Helper()
		seq, err := st.AddAsk(ctx, b.ID, store.Ask{Question: "Add " + name + "?",
			To: "jo", Context: []string{"they join the yard"},
			Run: &store.AskRun{Argv: []string{"user", "add", name}}}, "yardmaster")
		if err != nil {
			t.Fatal(err)
		}
		return seq
	}
	sock := socket(t)
	h := Handler(st, nil)
	serve(t, sock, h.ServeHTTP)
	c := NewClient(sock)

	seq := ask("bob")
	fresh := store.WithFreshWitness(ctx, "jo", time.Now())
	if _, err := c.ApproveAsk(fresh, b.ID, seq, "jo", true, nil); err != nil {
		t.Fatalf("approving over the socket under a fresh sign-in = %v", err)
	}
	if _, err := st.GetUser(ctx, "bob"); err != nil {
		t.Fatalf("the approval added no user: %v", err)
	}
	evs, err := st.Events(ctx, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	witnessed := false
	for _, e := range evs {
		if w, _ := e.Data["witness"].(string); w == store.WitnessFreshSignIn {
			witnessed = true
		}
	}
	if !witnessed {
		t.Fatalf("no event is witnessed a fresh sign-in: %+v", evs)
	}

	stale := ask("carol")
	if _, err := c.ApproveAsk(store.WithFreshWitness(ctx, "jo", time.Now().Add(-time.Hour)), b.ID, stale, "jo", true, nil); err == nil ||
		!strings.Contains(err.Error(), "outside the gateway's window") {
		t.Fatalf("approving over the socket under a stale sign-in = %v", err)
	}
	if _, err := st.GetUser(ctx, "carol"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("the refused approval added carol: %v", err)
	}

	// The same socket carries a local connection name through its header,
	// marking that call's write; a call without the header stays plain.
	if err := c.AddNote(store.WithConnection(ctx, "openclaw"), b.ID, "from my client", "jo"); err != nil {
		t.Fatal(err)
	}
	if err := c.AddNote(ctx, b.ID, "from a terminal", "jo"); err != nil {
		t.Fatal(err)
	}
	notes, err := st.Notes(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	var noteViasFromNotes []string
	noteViaBySeq := make(map[string]string)
	for _, n := range notes {
		if n.Kind == "note" {
			noteViasFromNotes = append(noteViasFromNotes, n.Via)
			noteViaBySeq[fmt.Sprint(n.Seq)] = n.Via
		}
	}
	if len(noteViasFromNotes) != 2 || noteViasFromNotes[0] != "openclaw" || noteViasFromNotes[1] != "" {
		t.Fatalf("the notes' via = %v, want openclaw then none", noteViasFromNotes)
	}
	noteEvents, err := st.Events(ctx, b.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	var noteVias []string
	for _, e := range noteEvents {
		if e.Kind == "noted" {
			if seq, ok := e.Data["note"]; ok {
				if _, matches := noteViaBySeq[fmt.Sprint(seq)]; matches {
					noteVias = append(noteVias, store.Via(e))
				}
			}
		}
	}
	if len(noteVias) != 2 || noteVias[0] != "openclaw" || noteVias[1] != "" {
		t.Fatalf("the noted events' via = %v, want openclaw then none", noteVias)
	}

	req := httptest.NewRequest(http.MethodPost, "/call/Head", strings.NewReader("[]"))
	req.Header.Set(FreshWitnessHeader, "bogus")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var r struct {
		Error *wireError `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if r.Error == nil || r.Error.Message != "the call's fresh witness names no user and time" {
		t.Fatalf("a malformed witness header answers %+v", r.Error)
	}

	req = httptest.NewRequest(http.MethodPost, "/call/Head", strings.NewReader("[]"))
	req.Header.Set(DelegatedPackHeader, "0")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if r.Error == nil || r.Error.Message != "the call's delegated apply record names no id" {
		t.Fatalf("a malformed delegated pack header answers %+v", r.Error)
	}
}
