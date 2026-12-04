package source

import (
	"strings"
	"testing"
)

// hostedDecl is a source that the edge can mint for: its account is the one
// non-secret mint input, and it names the scopes the hosted mint must see.
const hostedDecl = `name: calendar
base: https://api.example.com
credential:
  env: TOKEN
  mint:
    - name: ACCOUNT
      secret: false
  mint_scopes: [https://api.example.com/auth/calendar]
calls:
  ping: { kind: read, request: { method: GET, path: /ping } }
`

// A setup card offers the choice of sign-in only where the yard is connected
// to an edge and every source of the connector can be minted for there: the
// first choice, which is the default, is yardr's own, and the sentence names the
// connector and the edge's page for it, never a connect link under it. Any
// source that names no scope, no single non-secret account input or no
// credential at all takes the choice away, and the card is as it was.
func TestSignInOffer(t *testing.T) {
	parse := func(text string) *Declaration {
		t.Helper()
		d, err := Parse("test", []byte(text))
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	hosted := parse(hostedDecl)
	noScopes := parse(strings.Replace(hostedDecl, "  mint_scopes: [https://api.example.com/auth/calendar]\n", "", 1))
	secretAccount := parse(strings.Replace(hostedDecl, "      secret: false\n", "", 1))
	noCredential := parse("name: plain\nbase: https://api.example.com\ncalls:\n  ping: { kind: read, request: { method: GET, path: /ping } }\n")

	choices, says := SignInOffer("calendar", "https://edge.example.net", []*Declaration{hosted, hosted})
	if strings.Join(choices, ",") != "yardr,gws" {
		t.Errorf("choices = %q, want yardr first and gws second", choices)
	}
	if len(says) != 1 || !strings.Contains(says[0], "Connect calendar at https://edge.example.net/connectors/google,") ||
		strings.Contains(says[0], "/connect?") || strings.Contains(says[0], "/connectors/google/") {
		t.Errorf("says = %q, want the one sentence naming the connector and the edge's page for it", says)
	}
	for name, tc := range map[string]struct {
		edge  string
		decls []*Declaration
	}{
		"no edge link":                {"", []*Declaration{hosted}},
		"no source":                   {"https://edge.example.net", nil},
		"a source with none":          {"https://edge.example.net", []*Declaration{hosted, noScopes}},
		"a secret account":            {"https://edge.example.net", []*Declaration{secretAccount}},
		"a source with no credential": {"https://edge.example.net", []*Declaration{hosted, noCredential}},
		"an unread source":            {"https://edge.example.net", []*Declaration{hosted, nil}},
	} {
		if choices, says := SignInOffer("calendar", tc.edge, tc.decls); choices != nil || says != nil {
			t.Errorf("%s: SignInOffer = %q, %q, want none", name, choices, says)
		}
	}
}

// An approval that names no sign-in takes the card's first choice; one the card
// offered is kept; any other is refused in words that say what the card
// offered, and a card that offered none takes none and refuses a pick.
func TestPickSignIn(t *testing.T) {
	offered := []string{SignInYardr, SignInGWS}
	for name, tc := range map[string]struct {
		offered []string
		pick    string
		want    string
		refuse  string // "" is no refusal
	}{
		"none named":              {offered, "", SignInYardr, ""},
		"the first":               {offered, SignInYardr, SignInYardr, ""},
		"the second":              {offered, SignInGWS, SignInGWS, ""},
		"not offered":             {offered, "oauth", "", "the card offers the sign-in yardr or gws: --sign-in takes one of them"},
		"a card with none":        {nil, "", "", ""},
		"none offered, one named": {nil, SignInGWS, "", "the card offers no sign-in to choose"},
	} {
		got, err := PickSignIn(tc.offered, tc.pick)
		if got != tc.want || (err == nil) != (tc.refuse == "") || (err != nil && !strings.Contains(err.Error(), tc.refuse)) {
			t.Errorf("%s: PickSignIn(%q, %q) = %q, %v; want %q, refusal %q", name, tc.offered, tc.pick, got, err, tc.want, tc.refuse)
		}
	}
}
