// The gate before a connector setup is carried: the account it takes or
// keeps tried with the connector's check call, from a scratch home holding
// the carried programs where the check runs one, before the setup is filed,
// approved or run in a terminal (connectorSetupGate).
package store

import (
	"context"
	"fmt"
	"os"

	"yardr.dev/yardr/internal/source"
)

// setupCheck is the try of a setup's account before it is carried: the
// source's declaration with the setup's base in place of its own, the read
// credential the account's file holds, and the carried source's command
// files, from which a check call that names run is tried in a scratch home.
type setupCheck struct {
	d     *source.Declaration
	cred  string
	files []AskFile
}

// setupCheckScratchPrefix names the scratch homes a setup's run check is
// tried from, for the test that holds the try to removing its own.
const setupCheckScratchPrefix = "yardr-setup-check-"

// runSetupCheck makes the check call of a setup with its account's
// credential, the one call the declaration names for it, as yardr source
// check makes it after setup: with the credential as a call carries it
// and the timeout a call uses, and nothing written anywhere. A check that
// names run is tried from a scratch home holding the carried source's
// command files, first setup and setup again alike: the carry installs
// the pack after the approval, so on a first setup the program stands
// nowhere else, and on a setup again the standing copy may be older than
// the carried one. The scratch home is removed on every path. A check the
// service refuses, or that is never answered, refuses the setup with the
// check's words, and nothing is stored. Nil checks nothing.
func runSetupCheck(ctx context.Context, job *setupCheck) error {
	if job == nil {
		return nil
	}
	home := ""
	call, _ := job.d.Call(job.d.Check)
	if len(call.Run) > 0 {
		scratch, err := checkScratch(job.d.Name, job.files)
		if err != nil {
			return fmt.Errorf("the check call %s (%s) was not tried: %v. Nothing was stored", job.d.Check, call.Line(), err)
		}
		defer os.RemoveAll(scratch)
		home = scratch
	}
	res, err := source.DoCheck(ctx, job.d, job.cred, home, ReadSecretFile)
	if err != nil {
		return fmt.Errorf("the check call %s (%s) failed with the account: %v. Nothing was stored", job.d.Check, call.Line(), err)
	}
	if !res.OK() {
		return fmt.Errorf("the check call %s (%s) was answered %d%s with the account. Nothing was stored", job.d.Check, call.Line(), res.Status, source.StatusHint(res.Status, job.d))
	}
	return nil
}

// checkScratch is the scratch home a run check is tried from: the carried
// source's command files written under it as the carry writes them, each
// held to its carried SHA-256, so the try runs what the approval would
// install. The caller removes it. A failure removes it already and refuses
// the setup, since storing untried is what the try is for.
func checkScratch(name string, files []AskFile) (string, error) {
	scratch, err := os.MkdirTemp("", setupCheckScratchPrefix)
	if err != nil {
		return "", err
	}
	copies := make([]source.FileCopy, len(files))
	want := make(map[string]string, len(files))
	for i, f := range files {
		copies[i] = source.FileCopy{Program: f.Program, Data: []byte(f.Text)}
		want[f.Program] = f.SHA256
	}
	if err := source.WriteCopies(scratch, name, copies); err != nil {
		os.RemoveAll(scratch)
		return "", err
	}
	if err := source.VerifyCopies(scratch, name, want); err != nil {
		os.RemoveAll(scratch)
		return "", err
	}
	return scratch, nil
}
