package store

import "testing"

// The allowance key changes with every value it is bound to, and values
// cut at another place never encode alike: a session whose model or
// provider changed, another session, another --as, another file, or a
// parameter whose value moved into its name finds no allowance.
func TestAllowanceKeyBindsEveryValue(t *testing.T) {
	t.Parallel()
	type in struct {
		bead, id, provider, model, text, call, as string
		params, files                             map[string]string
	}
	base := in{bead: "b1", id: "session:s1", provider: "Anthropic", model: "opus", text: "name: docs\n", call: "write", as: "",
		params: map[string]string{"docId": "d1", "paragraphs": "a b"}, files: map[string]string{"image": "00"}}
	key := func(v in) string {
		return allowanceKey(v.bead, &hostedAgent{id: v.id, provider: v.provider, model: v.model}, &Source{Name: "docs", Text: v.text}, v.call, v.params, v.as, v.files)
	}
	want := key(base)
	if key(base) != want {
		t.Fatal("the key is not the same for the same values")
	}
	for name, change := range map[string]func(*in){
		"bead":        func(v *in) { v.bead = "b2" },
		"session":     func(v *in) { v.id = "session:s2" },
		"provider":    func(v *in) { v.provider = "OpenAI" },
		"model":       func(v *in) { v.model = "sonnet" },
		"declaration": func(v *in) { v.text = "name: docs\n# changed\n" },
		"call":        func(v *in) { v.call = "replace" },
		"as":          func(v *in) { v.as = "ada" },
		"value":       func(v *in) { v.params = map[string]string{"docId": "d1", "paragraphs": "a c"} },
		"default":     func(v *in) { v.params = map[string]string{"docId": "d1", "paragraphs": "a b", "style": "TITLE"} },
		"file":        func(v *in) { v.files = map[string]string{"image": "01"} },
		"cut":         func(v *in) { v.params = map[string]string{"docId": "d1", "paragraphs": "a", " b": ""} },
		"moved": func(v *in) {
			v.params, v.files = map[string]string{"docId": "d1", "paragraphs": "a b", "image": "00"}, map[string]string{}
		},
	} {
		v := base
		change(&v)
		if key(v) == want {
			t.Errorf("changing the %s left the key as it was", name)
		}
	}
}
