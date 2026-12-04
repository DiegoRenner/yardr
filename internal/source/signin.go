package source

import (
	"fmt"
	"slices"
	"strings"
)

// The sign-in a setup card offers beside the preset pick, for a connector
// whose sources the edge can mint for: the card's own choice of where each
// token comes from. The store keeps the choice and the pick and decides
// nothing of what it says, which is the provider's.
const (
	// SignInYardr is yardr's own connection at the edge: the person connects
	// the account on the edge's page, and the yard asks the edge for each
	// token (the hosted mint).
	SignInYardr = "yardr"
	// SignInGWS is the login of the gws program on the yard's machine, which
	// the connector's own mint turns into each token.
	SignInGWS = "gws"
)

// HostedConnectURL is the page at the edge addr where a person connects the
// account the hosted mint mints for. A card links this page and never a
// connect link under it, so the disclosure the page opens with is read before
// the provider's own consent screen.
func HostedConnectURL(addr string) string { return addr + "/connectors/google" }

// HostedMintCommand is the mint_command line that makes the hosted mint of a
// source through the edge addr, in the words HostedGoogleMint reads back.
func HostedMintCommand(addr, source string) string {
	return "yardr edge mint-google " + addr + " " + source
}

// SignInOffer is the sign-in the setup card of pack offers when the yard is
// connected to the edge at edge ("" where it is not) and every one of decls
// declares a hosted account input and the scopes the hosted mint must see
// granted: the choices, the default first, and the card's one sentence that
// says what each does, which names the connector to connect and the edge's
// page for it. A card where any source cannot be minted through the edge
// offers none and says nothing, and is as it was. The sentence is a slice so
// a card appends it whether or not there is one.
func SignInOffer(pack, edge string, decls []*Declaration) (choices, says []string) {
	if edge == "" || len(decls) == 0 {
		return nil, nil
	}
	for _, d := range decls {
		if d == nil || d.Credential == nil || len(d.Credential.MintScopes) == 0 {
			return nil, nil
		}
		if _, ok := d.Credential.HostedAccountInput(); !ok {
			return nil, nil
		}
	}
	return []string{SignInYardr, SignInGWS}, []string{fmt.Sprintf("the sign-in is %s or %s (--sign-in <choice>; %s when none is given). %s: Connect %s at %s, read what that page says, then approve; the yard asks the edge for each token with the account, and no gws login is needed. %s: each token is minted from a gws login on this machine, as the connector's own mint does.",
		SignInYardr, SignInGWS, SignInYardr, SignInYardr, pack, HostedConnectURL(edge), SignInGWS)}
}

// PickSignIn is the sign-in an approval that names pick takes from the
// choices its card offered: none takes the first, the default, and a card
// that offered none takes none, which is the sign-in of a card from before the
// choice. A pick the card did not offer is refused in words that say what it
// offered.
func PickSignIn(offered []string, pick string) (string, error) {
	switch {
	case pick == "" && len(offered) > 0:
		return offered[0], nil
	case pick == "" || slices.Contains(offered, pick):
		return pick, nil
	case len(offered) == 0:
		return "", fmt.Errorf("the card offers no sign-in to choose: --sign-in is for a connector the edge can mint for")
	}
	return "", fmt.Errorf("the card offers the sign-in %s: --sign-in takes one of them", strings.Join(offered, " or "))
}
