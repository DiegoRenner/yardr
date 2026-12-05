package rpc

import (
	"testing"

	"yardr.dev/yardr/internal/store"
)

// A connector setup card is held whole from a device that is no operator's:
// its --source-base can name a host of the operator's own, so the device is
// told the command's help line alone, with no words, no sentences and
// nothing its approval printed.
func TestWithoutRunWordsCutsAConnectorSetup(t *testing.T) {
	argv := []string{"pack", "setup", "acme", "--crew", "yardmaster", "--preset", "read", "--source-base", "eu", "--account", "acmeold"}
	run := &store.RunAsked{Argv: argv, Command: "yardr connector setup acme --crew yardmaster --preset read --source-base eu --account acmeold",
		Description: "Set up a connector: apply it, take its account, grant a preset's calls",
		Does:        []string{"the account ACME_ACCOUNT: taken from the source acmeold, whose file ~/.yardr/sources/acmeold.env holds it"},
		Pack:        &store.AskPack{Name: "acme", Kind: "source", Label: "embedded in yardr test"},
		Files:       []store.RunFile{{Name: "acme.yaml", Text: "base: https://acme.internal.example.com\n"}}}
	ran := &store.AskRan{Argv: argv, Result: "the account ACME_ACCOUNT is set in ~/.yardr/sources/acmeold.env, the source acmeold's"}
	bare, told := withoutRunWords(run, ran)
	if len(bare.Argv) != 0 || bare.Command != "" || len(bare.Does) != 0 || bare.Files != nil || bare.Description == "" {
		t.Errorf("the card told = %+v, want its help line alone", bare)
	}
	if len(told.Argv) != 0 || told.Result != "" {
		t.Errorf("what ran, told = %+v, want nothing of it", told)
	}
	if len(run.Argv) == 0 || run.Command == "" || len(run.Files) == 0 || ran.Result == "" {
		t.Error("the cut changed the card or the result it was handed")
	}

	directory := *run
	directory.Pack = &store.AskPack{Name: "dirmail", Kind: "source", Label: "/private/connectors/dirmail at 0123456789ab"}
	directory.Argv = []string{"pack", "setup", "dirmail", "--crew", "yardmaster", "--preset", "read", "--account", "new"}
	bare, _ = withoutRunWords(&directory, nil)
	if bare.Pack == nil || bare.Pack.Label != "" {
		t.Errorf("a directory connector's path was told to a member: %+v", bare.Pack)
	}
}
