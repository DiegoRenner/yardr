package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"yardr.dev/yardr/internal/mcp"
)

// channelServer serves the channel over one carriage: the process's standard
// streams, as the client that started this process speaks over them, unless a
// test hands another (app.serveChannel).
type channelServer func(ctx context.Context, ch *mcp.Channel) error

// yardr mcp-channel is the yard's one-way channel into a person's running
// Claude Code session: what yardr mcp cannot do, since nothing the server
// sends between turns reaches the model there, and a client takes a server
// as a channel only on the handshake revisions. It is a server of its own in
// internal/mcp, acting as the user this run resolves to, as yardr mcp does.

func (a *app) mcpChannelCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "mcp-channel",
		Short: "Tell your Claude Code session your mail, questions and finished work as they happen, as a channel",
		Long: `Runs a Claude Code channel on the standard input and output your MCP
client started this process with: a server with no tools that tells that
client, as it happens and in the plain words the yardr mcp tools use, three
things for you:

  new mail for you                          (read_my_mail reads it)
  a new question waiting for you            (what_waits_for_me, answer)
  work that finished, or was closed early   (what_is_happening)

Mail and questions addressed to you are always told, whether or not you have
subscribed to them. Work is told only where your own subscriptions matched it,
as they match what your notifications tell (yardr subscribe; a --done
subscription hears of each piece of work once, as it is done), and no
subscription of yours is changed here. Nothing that happened before the channel
started is told: what waited is what the tools read.

A channel is one-way. An event marks nothing read and nothing answered, so
this runs beside yardr mcp in the same client, and what you do about an event
you do there. A question that asks for a secret is told as waiting, with its
number and where it is given, and never with its words: secrets are given in
the yard's own window, never through MCP.

Who it acts as is who this run acts as, as for yardr mcp: --actor where that
flag is given, else $YARDR_ACTOR, else your login name, looked up as a person
of the yard. Where that names no person of the yard the channel still answers
the handshake, says in its introduction that nothing will arrive and why, and
tells nothing.

Claude Code takes a server as a channel only when the session is started with
it named, and an organization's settings may not allow channels at all: see
Claude Code's documentation of channels, which is where the flag your version
takes is named. It does not register one that connects on MCP revision
2026-07-28, so this speaks the handshake revisions 2025-11-25 and earlier, and
refuses that one.`,
		Example: `  In the client's MCP configuration (the name is what the event's source says):
    {"mcpServers": {"yardr-channel": {"command": "yardr", "args": ["mcp-channel"]}}}
  While channels are a research preview, Claude Code is started with the channel named:
    claude --dangerously-load-development-channels server:yardr-channel`,
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			ctx := c.Context()
			st, err := a.store(ctx)
			if err != nil {
				return err
			}
			me, err := a.actingUser(ctx, st)
			if err != nil {
				return err
			}
			user := ""
			if me != nil {
				user = me.Name
			}
			ch := &mcp.Channel{
				Service: &mcp.Service{Yard: st, User: user},
				Log:     st,
				// The client's own standard error, which is where it keeps a
				// server's log: the protocol has the standard output.
				Warn: func(err error) { fmt.Fprintln(c.ErrOrStderr(), "yardr mcp-channel:", err) },
			}
			serve := a.serveChannel
			if serve == nil {
				serve = func(ctx context.Context, ch *mcp.Channel) error { return ch.Run(ctx) }
			}
			if err := serve(ctx, ch); err != nil {
				// A client that goes away ends the channel: that is the
				// session over, not a failure of the yard.
				if errors.Is(err, io.EOF) || errors.Is(ctx.Err(), context.Canceled) {
					return nil
				}
				return err
			}
			return nil
		},
	}
}
