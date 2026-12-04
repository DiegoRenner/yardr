package edgelink

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"slices"
	"strings"

	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
)

// MintGoogleThrough makes one signed mint call for account at the edge
// addr, as the hosted setup's probe and the server's in-process mint both
// make it: the yard's key loaded from peerKey, and the edge's key the one
// this yard pinned where its edge setting names addr, else the one a
// connect would fetch. The answer's token is the caller's to discard,
// check or hold; nothing here checks its scopes (CheckGoogleScopes).
func MintGoogleThrough(ctx context.Context, st store.API, peerKey string, hc *http.Client, addr, account string) (*GoogleMint, error) {
	client, edgeKey, yard, err := clientFor(ctx, st, peerKey, hc, addr)
	if err != nil {
		return nil, err
	}
	return client.MintGoogle(ctx, edgeKey, yard, account)
}

// clientFor is the client at the edge addr with the yard's key, loaded from
// peerKey, and the edge's key its answers are verified by: the one this yard
// pinned where its edge setting names addr, else the one a connect would
// fetch. A pin is never replaced by a later fetch.
func clientFor(ctx context.Context, st store.API, peerKey string, hc *http.Client, addr string) (*Client, string, ed25519.PrivateKey, error) {
	yard, err := store.Load(peerKey)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, "", nil, fmt.Errorf("this yard has no key, so it can sign nothing: connect it first (yardr edge connect <url> makes the pair)")
		}
		return nil, "", nil, err
	}
	settings, err := st.Settings(ctx)
	if err != nil {
		return nil, "", nil, err
	}
	client := &Client{URL: addr, HTTP: hc}
	edgeKey := ""
	if e, connected, perr := store.EdgeOf(settings); perr == nil && connected && e.URL == addr {
		edgeKey = e.Key
	}
	if edgeKey == "" {
		if edgeKey, err = client.Key(ctx); err != nil {
			return nil, "", nil, err
		}
	}
	return client, edgeKey, yard, nil
}

// CheckGoogleScopes refuses a mint answer whose granted scopes miss what
// the source's declaration names as needed (credential.mint_scopes),
// naming the source, the missing scope and where to reconnect: the scope
// check every hosted mint makes before its token is held, whose words
// the setup's probe and the in-process mint share. Needed is matched
// exactly, in declaration order; a source that declares no scope is not
// served, since treating that as no missing scopes would hand it a
// token unchecked. A stored declaration is the copy its apply made, so a
// yard that applied a pack before the pack declared its scopes holds one
// without them: where the caller knows the pack that declares them
// (pack.HostedMintPack), that refusal names it as the cure, and says
// nothing of one where pack is "". Pack is read for that refusal alone.
func CheckGoogleScopes(name, addr string, needed, granted []string, pack string) error {
	if len(needed) == 0 {
		cure := ""
		if pack != "" {
			cure = fmt.Sprintf("; re-apply its connector (`yardr pack apply %s`)", pack)
		}
		return fmt.Errorf("source %s declares no mint_scopes, so the hosted mint does not serve it%s", name, cure)
	}
	var missing []string
	for _, need := range needed {
		if !slices.Contains(granted, need) {
			missing = append(missing, need)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%s needs %s, missing from the Google connection's grant: reconnect at %s", name, strings.Join(missing, ", "), source.HostedConnectURL(addr))
	}
	return nil
}

// ProbeGoogle is ProbeMint at the edge addr, with the keys clientFor finds:
// the setup command's probe.
func ProbeGoogle(ctx context.Context, st store.API, peerKey string, hc *http.Client, home, addr string, src store.Source, d *source.Declaration) error {
	client, edgeKey, yard, err := clientFor(ctx, st, peerKey, hc, addr)
	if err != nil {
		return err
	}
	return client.ProbeMint(ctx, edgeKey, yard, home, src, d)
}

// ProbeMint is the one signed mint call that says whether src can be minted
// for through the edge: made with the account its env file (under home, or its
// own env_file) holds for the declaration's one non-secret mint input, and held
// to the scopes d declares. The token the edge answers is discarded with the
// probe. An error is why the hosted mint is not to be set, in words a person
// reads, and an edge's refusal stays reachable with errors.As on *Refused. The
// setup command and the server's carrying out of a setup share it, so what
// each says of a probe is one copy.
func (c *Client) ProbeMint(ctx context.Context, edgeKey string, yard ed25519.PrivateKey, home string, src store.Source, d *source.Declaration) error {
	input, ok := d.Credential.HostedAccountInput()
	if !ok {
		return errors.New("its declaration does not name exactly one non-secret mint input for the hosted mint's account, so there is nothing to probe with")
	}
	file := src.EnvFile
	if file == "" {
		file = source.EnvFile(home, src.Name)
	}
	account := ""
	if f, err := store.ReadEnvFile(file); err == nil {
		account = source.Lookup(f.Env, input)
	}
	if account == "" {
		return fmt.Errorf("its account %s is not set, so there is nothing to probe with", input)
	}
	mint, err := c.MintGoogle(ctx, edgeKey, yard, account)
	if err != nil {
		return err
	}
	// Only a declaration that names scopes is probed, so no cure is asked of
	// the refusal here: a copy that names none is stale, and the caller says so.
	return CheckGoogleScopes(src.Name, c.URL, d.Credential.MintScopes, mint.GrantedScopes, "")
}

// SetMint sets the hosted mint of the source name through this edge as the
// source's mint, as who, and verifies the setting back as the source's
// effective mint before it says it stands. It answers the mint_command it set.
func (c *Client) SetMint(ctx context.Context, st store.API, name, who string) (string, error) {
	command := source.HostedMintCommand(c.URL, name)
	if _, err := st.SetSource(ctx, name, store.SourceMintCommand, command, who); err != nil {
		return "", fmt.Errorf("source %s: set hosted mint: %w", name, err)
	}
	after, err := st.GetSource(ctx, name)
	if err != nil {
		return "", fmt.Errorf("source %s: read back hosted mint: %w", name, err)
	}
	if strings.Join(after.Mint, " ") != command {
		return "", fmt.Errorf("source %s: the hosted mint does not stand as the source's mint after setting it", name)
	}
	return command, nil
}
