package store

import "yardr.dev/yardr/internal/source"

// SetupSignIn is a setup card's sign-in choices from source.SignInOffer,
// keeping the store's recorded pick separate from provider wording.
type SetupSignIn struct {
	SignIn []string `json:"sign_in,omitempty"`
}

// setupSignIn builds the card's sign-in sentence from the connected edge,
// and offers no choice without one.
func (w *wtx) setupSignIn(pack string, carried []AskSource, decls map[string]*source.Declaration) (SetupSignIn, []string) {
	edge, _, _ := EdgeOf(map[string]string{EdgeSetting: w.settingValue(EdgeSetting)})
	ds := make([]*source.Declaration, len(carried))
	for i, c := range carried {
		ds[i] = decls[c.Name]
	}
	choices, says := source.SignInOffer(pack, edge.URL, ds)
	return SetupSignIn{choices}, says
}
