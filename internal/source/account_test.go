package source

import (
	"strings"
	"testing"
)

const shareDecl = `name: sharemail
base: https://sharemail.example.com
credential:
  env: SHARE_TOKEN
  mint: [SHARE_ACCOUNT]
  mint_command: [share-mint]
calls:
  ping: { kind: read, request: { method: GET, path: /ping } }
`

func shareParsed(t *testing.T, text string) *Declaration {
	t.Helper()
	d, err := Parse("share.yaml", []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func shaOf(sha string) func(string) (string, bool) {
	return func(string) (string, bool) { return sha, true }
}

// The same mint inputs, the same program bytes and the same arguments
// share one account.
func TestSharesAccountSameMint(t *testing.T) {
	a := shareParsed(t, shareDecl)
	b := shareParsed(t, shareDecl)
	if !SharesAccount(a, b, "", "", shaOf("abc"), shaOf("abc")) {
		t.Fatal("the same mint does not share")
	}
}

// A static credential never shares: one variable name across two services
// is coincidence, not sameness.
func TestSharesAccountStaticNever(t *testing.T) {
	static := `name: staticone
base: https://static.example.com
credential: { env: SHARE_TOKEN }
calls:
  ping: { kind: read, request: { method: GET, path: /ping } }
`
	a := shareParsed(t, shareDecl)
	b := shareParsed(t, static)
	if SharesAccount(a, b, "", "", shaOf("abc"), shaOf("abc")) {
		t.Fatal("a minted and a static credential share")
	}
	if SharesAccount(b, b, "", "", shaOf("abc"), shaOf("abc")) {
		t.Fatal("two static credentials with one name share")
	}
}

// The same mint names with different bytes are different mints.
func TestSharesAccountDifferentBytesBreak(t *testing.T) {
	a := shareParsed(t, shareDecl)
	b := shareParsed(t, shareDecl)
	if SharesAccount(a, b, "", "", shaOf("abc"), shaOf("def")) {
		t.Fatal("two mints under one name with different bytes share")
	}
}

// A program file the yard cannot read breaks sharing.
func TestSharesAccountUnreadableBreaks(t *testing.T) {
	a := shareParsed(t, shareDecl)
	b := shareParsed(t, shareDecl)
	unreadable := func(string) (string, bool) { return "", false }
	if SharesAccount(a, b, "", "", shaOf("abc"), unreadable) {
		t.Fatal("an unreadable mint program shares")
	}
}

// Different mint inputs are different accounts.
func TestSharesAccountDifferentInputsBreak(t *testing.T) {
	other := `name: sharemail
base: https://sharemail.example.com
credential:
  env: SHARE_TOKEN
  mint: [OTHER_ACCOUNT]
  mint_command: [share-mint]
calls:
  ping: { kind: read, request: { method: GET, path: /ping } }
`
	a := shareParsed(t, shareDecl)
	b := shareParsed(t, other)
	if SharesAccount(a, b, "", "", shaOf("abc"), shaOf("abc")) {
		t.Fatal("different mint inputs share")
	}
}

// A hand-set mint shares only where the full effective argv matches.
func TestSharesAccountHandSetMatches(t *testing.T) {
	a := shareParsed(t, shareDecl)
	b := shareParsed(t, shareDecl)
	if !SharesAccount(a, b, "/usr/bin/my-mint --fast", "/usr/bin/my-mint --fast", shaOf("abc"), shaOf("def")) {
		t.Fatal("the same hand-set mint argv does not share")
	}
}

// Differing hand-set arguments break sharing.
func TestSharesAccountHandSetArgsBreak(t *testing.T) {
	a := shareParsed(t, shareDecl)
	b := shareParsed(t, shareDecl)
	if SharesAccount(a, b, "/usr/bin/my-mint --fast", "/usr/bin/my-mint --slow", shaOf("abc"), shaOf("abc")) {
		t.Fatal("hand-set mints with differing arguments share")
	}
	if SharesAccount(a, b, "/usr/bin/my-mint", "/usr/bin/other-mint", shaOf("abc"), shaOf("abc")) {
		t.Fatal("hand-set mints with differing programs share")
	}
}

// openDecl is shareDecl with its mint inputs given: each a name, marked no
// secret where open says so.
func openDecl(inputs []string, open map[string]bool) string {
	var lines []string
	for _, n := range inputs {
		if open[n] {
			lines = append(lines, "    - { name: "+n+", secret: false }")
		} else {
			lines = append(lines, "    - "+n)
		}
	}
	return strings.Replace(shareDecl, "  mint: [SHARE_ACCOUNT]", "  mint:\n"+strings.Join(lines, "\n"), 1)
}

// The kind of account is the credential and the mint's input names,
// whatever program mints it: different mint bytes are the same kind, a
// static credential or other inputs are not. OpenAccount takes that kind
// only where both sides call every mint input no secret.
func TestSameAccountKindAndOpenAccount(t *testing.T) {
	static := strings.Replace(shareDecl, "  mint: [SHARE_ACCOUNT]\n  mint_command: [share-mint]\n", "", 1)
	one := []string{"SHARE_ACCOUNT"}
	two := []string{"SHARE_ACCOUNT", "SHARE_TENANT"}
	openOne := openDecl(one, map[string]bool{"SHARE_ACCOUNT": true})
	openTwo := openDecl(two, map[string]bool{"SHARE_ACCOUNT": true, "SHARE_TENANT": true})
	halfTwo := openDecl(two, map[string]bool{"SHARE_ACCOUNT": true})
	otherProg := strings.Replace(openOne, "[share-mint]", "[other-mint, --fast]", 1)
	for _, c := range []struct {
		name       string
		a, b       string
		kind, open bool
	}{
		{"the same inputs", shareDecl, shareDecl, true, false},
		{"another mint program", openOne, otherProg, true, true},
		{"a static credential", shareDecl, static, false, false},
		{"two static credentials", static, static, false, false},
		{"other inputs", openOne, openTwo, false, false},
		{"both open", openOne, openOne, true, true},
		{"one side's input secret", openOne, shareDecl, true, false},
		{"one of two inputs open", openTwo, halfTwo, true, false},
	} {
		a, b := shareParsed(t, c.a), shareParsed(t, c.b)
		if got := SameAccountKind(a, b); got != c.kind {
			t.Errorf("%s: SameAccountKind = %v, want %v", c.name, got, c.kind)
		}
		if got := OpenAccount(a, b); got != c.open {
			t.Errorf("%s: OpenAccount = %v, want %v", c.name, got, c.open)
		}
		if got := OpenAccount(b, a); got != c.open {
			t.Errorf("%s: OpenAccount turned round = %v, want %v", c.name, got, c.open)
		}
	}
	if SameAccountKind(nil, shareParsed(t, shareDecl)) || OpenAccount(shareParsed(t, openOne), nil) {
		t.Error("a missing declaration is a kind of account")
	}
}
