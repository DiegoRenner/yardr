package cli

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"yardr.dev/yardr/internal/mcp"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// The help names what the server is built on and the revisions it
// speaks, as its floor asks: a person setting up a client reads here
// whether theirs can connect at all. It names the SDK and no version of
// it: a version in a help text goes stale at the next bump (this one read
// v1.7.0 under a go.mod that pinned v1.8.0), and go.mod says which.
func TestMCPHelpNamesTheSDKAndItsRevisions(t *testing.T) {
	t.Parallel()
	out, err := run(t, (&app{env: testEnv(t, t.TempDir())}).mcpCmd(), "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"official Go SDK for MCP", "modelcontextprotocol", "go-sdk",
		"2026-07-28", "2025-06-18", "2025-11-25",
		mcp.FloorMessage, "--connection", "answering one message by", "number with mail to its sender",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("yardr mcp --help lacks %q:\n%s", want, out)
		}
	}
	// A dotted number after the SDK's name is a version; the revisions it
	// speaks are dated with dashes, so they are not taken for one.
	if version := regexp.MustCompile(`go-sdk\W+v?\d+\.\d+`).FindString(out); version != "" {
		t.Errorf("yardr mcp --help names a version of the SDK (%q):\n%s", version, out)
	}
}

// The commands stand in the root's tree, where a client config's
// "yardr mcp" and "yardr mcp-channel" find them.
func TestMCPIsRegistered(t *testing.T) {
	t.Parallel()
	root := (&app{env: testEnv(t, t.TempDir())}).rootCmd()
	for _, want := range []string{"mcp", "mcp-channel"} {
		found := false
		for _, sub := range root.Commands() {
			found = found || sub.Name() == want
		}
		if !found {
			t.Errorf("the root has no %s command", want)
		}
	}
}

// The channel's help says what it tells and what it does not, how a client is
// set up to take it, and the revisions it handshakes on: a person setting it up
// reads here, and what the help promises about secrets and subscriptions is
// what the channel does (internal/mcp's tests).
func TestMCPChannelHelpSaysWhatItTellsAndHowToSetItUp(t *testing.T) {
	t.Parallel()
	out, err := run(t, (&app{env: testEnv(t, t.TempDir())}).mcpChannelCmd(), "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"new mail for you", "a new question waiting for you", "work that finished",
		"always told", "whether or not you have", "subscribed to them.",
		"yardr subscribe", "--done", "never with its words", "never through MCP",
		"--actor", "$YARDR_ACTOR", "2025-11-25", "2026-07-28",
		`"mcpServers"`, `"yardr-channel"`, `"args": ["mcp-channel"]`, "--dangerously-load-development-channels server:yardr-channel",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("yardr mcp-channel --help lacks %q:\n%s", want, out)
		}
	}
}

// yardr mcp serves a client that started it, over the streams that
// client speaks on (the process's own stdin and stdout in use; pipes
// of the test's here, through the mcpServe seam): a legacy handshake,
// the tools, and a filing whose history reads "ada via testconn".
// The socket half of that mark (the header) is internal/rpc's test;
// here the store is the command's own, as a test's is.
func TestMCPServeOverStdio(t *testing.T) {
	ctx := context.Background()
	st := storetest.New(t)
	if _, err := st.AddUser(ctx, "ada", "ada"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, store.OperatorSetting, "ada", "ada"); err != nil {
		t.Fatal(err)
	}
	if err := st.PutDepot(ctx, store.Depot{Name: "yardr", Kind: store.DepotDir, Path: t.TempDir()}, "ada"); err != nil {
		t.Fatal(err)
	}

	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdinR.Close()
	defer stdinW.Close()
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdoutR.Close()
	defer stdoutW.Close()
	was := mcpServe
	mcpServe = func(ctx context.Context, server *mcp.Server) error {
		return server.Serve(ctx, &sdkmcp.IOTransport{Reader: stdinR, Writer: stdoutW})
	}
	defer func() { mcpServe = was }()

	a := &app{st: st, actor: "ada", env: testEnv(t, t.TempDir())}
	cmd := a.mcpCmd()
	cmd.SetArgs([]string{"--connection", "testconn"})
	done := make(chan error, 1)
	go func() { done <- cmd.Execute() }()

	enc := json.NewEncoder(stdinW)
	dec := json.NewDecoder(stdoutR)
	send := func(v map[string]any) {
		t.Helper()
		if err := enc.Encode(v); err != nil {
			t.Fatal(err)
		}
	}
	next := func() map[string]any {
		t.Helper()
		var msg map[string]any
		if err := dec.Decode(&msg); err != nil {
			t.Fatalf("reading the server: %v", err)
		}
		return msg
	}
	call := func(id int, method string, params map[string]any) map[string]any {
		t.Helper()
		send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
		msg := next()
		if _, isErr := msg["error"]; isErr {
			t.Fatalf("%s answered %v", method, msg["error"])
		}
		return msg
	}

	hello := call(1, "initialize", map[string]any{
		"protocolVersion": "2025-11-25",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "stand-in", "version": "1"},
	})
	if result, _ := hello["result"].(map[string]any); result["protocolVersion"] != "2025-11-25" {
		t.Fatalf("the handshake answered %v", hello)
	}
	send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	list := call(2, "tools/list", map[string]any{})
	result, _ := list["result"].(map[string]any)
	tools, _ := result["tools"].([]any)
	if len(tools) != len(mcp.Tools()) {
		t.Fatalf("tools/list over stdio = %v", result)
	}
	filed := call(3, "tools/call", map[string]any{
		"name":      mcp.ToolAskForSomething,
		"arguments": map[string]any{"request": "Write the report"},
	})
	result, _ = filed["result"].(map[string]any)
	structured, _ := result["structuredContent"].(map[string]any)
	beadID, _ := structured["work"].(string)
	if beadID == "" {
		t.Fatalf("the filing over stdio answered %v", filed)
	}
	evs, err := st.Events(ctx, beadID, 10)
	if err != nil {
		t.Fatal(err)
	}
	marked := false
	for _, e := range evs {
		if e.Kind == "created" && store.Via(e) == "testconn" && e.Actor == "ada" {
			marked = true
		}
	}
	if !marked {
		t.Fatalf("the filed work's history is unmarked: %+v", evs)
	}

	// The client going away ends the server, cleanly.
	_ = stdinW.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("yardr mcp after the client left = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("yardr mcp did not end when the client went away")
	}
}

// channelOverPipes runs yardr mcp-channel as actor on pipes, as its client
// speaks to it (app.serveChannel), and answers what it takes to talk
// to it: a send, the next message the channel wrote, and the end of the
// client, which answers how the command ended.
func channelOverPipes(t *testing.T, st store.API, actor string) (send func(map[string]any), next func() map[string]any, leave func() error) {
	t.Helper()
	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, f := range []*os.File{stdinR, stdinW, stdoutR, stdoutW} {
			f.Close()
		}
	})
	// A fuse against a hang, not a measurement: what is read is on the pipe
	// as soon as the effect happens.
	if err := stdoutR.SetReadDeadline(time.Now().Add(30 * time.Second)); err != nil {
		t.Fatal(err)
	}
	cmd := (&app{st: st, actor: actor, env: testEnv(t, t.TempDir()),
		serveChannel: func(ctx context.Context, ch *mcp.Channel) error {
			return ch.Serve(ctx, &sdkmcp.IOTransport{Reader: stdinR, Writer: stdoutW})
		},
	}).mcpChannelCmd()
	cmd.SetArgs(nil)
	done := make(chan error, 1)
	go func() { done <- cmd.Execute() }()

	enc := json.NewEncoder(stdinW)
	dec := json.NewDecoder(stdoutR)
	send = func(v map[string]any) {
		t.Helper()
		if err := enc.Encode(v); err != nil {
			t.Fatal(err)
		}
	}
	next = func() map[string]any {
		t.Helper()
		var msg map[string]any
		if err := dec.Decode(&msg); err != nil {
			t.Fatalf("reading the channel: %v", err)
		}
		return msg
	}
	leave = func() error {
		_ = stdinW.Close()
		select {
		case err := <-done:
			return err
		case <-time.After(10 * time.Second):
			t.Fatal("yardr mcp-channel did not end when the client went away")
		}
		return nil
	}
	return send, next, leave
}

// handshake is a legacy client's: the result of its initialize, and then its
// word that it is ready.
func handshake(t *testing.T, send func(map[string]any), next func() map[string]any) map[string]any {
	t.Helper()
	send(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{
		"protocolVersion": "2025-11-25",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "stand-in", "version": "1"},
	}})
	hello, _ := next()["result"].(map[string]any)
	send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	return hello
}

// yardr mcp-channel tells the user the run acts as, over the streams its
// client started it with (pipes of the test's here): a legacy handshake that declares the channel and no
// tools, then the mail that arrives, as the channel event it is; and the
// client going away ends it, cleanly.
func TestMCPChannelServeOverStdio(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := storetest.New(t)
	for _, name := range []string{"ada", "bob"} {
		if _, err := st.AddUser(ctx, name, "ada"); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SetSetting(ctx, store.OperatorSetting, "ada", "ada"); err != nil {
		t.Fatal(err)
	}
	send, next, leave := channelOverPipes(t, st, "ada")

	hello := handshake(t, send, next)
	caps, _ := hello["capabilities"].(map[string]any)
	experimental, _ := caps["experimental"].(map[string]any)
	if _, ok := experimental["claude/channel"]; !ok || hello["protocolVersion"] != "2025-11-25" || hello["instructions"] != mcp.ChannelInstructions {
		t.Fatalf("the handshake answered %v", hello)
	}
	if _, tools := caps["tools"]; tools {
		t.Fatalf("a channel declared tools: %v", caps)
	}
	// The channel took the head of the log before it answered the handshake,
	// so mail sent now is after it, and is told.
	if err := st.Mail(ctx, "ada", "Is the shed painted?", "bob"); err != nil {
		t.Fatal(err)
	}
	event := next()
	params, _ := event["params"].(map[string]any)
	meta, _ := params["meta"].(map[string]any)
	content, _ := params["content"].(string)
	if event["method"] != "notifications/claude/channel" || meta["kind"] != "mail" || !strings.Contains(content, "Is the shed painted?") {
		t.Fatalf("the channel event = %v", event)
	}
	if err := leave(); err != nil {
		t.Fatalf("yardr mcp-channel after the client left = %v", err)
	}
}

// Where the actor is no person of the yard the channel still answers, and
// says why nothing will arrive.
func TestMCPChannelWithoutAPersonSaysWhy(t *testing.T) {
	t.Parallel()
	st := storetest.New(t)
	send, next, leave := channelOverPipes(t, st, "nobody")
	hello := handshake(t, send, next)
	if want := "Nothing will arrive on this channel. " + mcp.NoUserMessage; hello["instructions"] != want {
		t.Fatalf("the handshake answered %v, want the introduction %q", hello, want)
	}
	if err := leave(); err != nil {
		t.Fatalf("yardr mcp-channel after the client left = %v", err)
	}
}
