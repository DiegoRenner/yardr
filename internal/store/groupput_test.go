package store_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/store"
)

// PutGroupSettings follows one group through each rule of the call: what it
// changes and what it refuses before it reads, the weight it asks of a client,
// the group as the device read it, the limit that pauses, the answer that is
// its own undo, and what group_set records of it.
func TestPutGroupSettings(t *testing.T) {
	t.Parallel()
	s, ctx := flowDepot(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.PutGroup(ctx, store.Group{Name: "builders", Runner: "herdr", Limit: 2, Config: map[string]any{"kind": "claude", "model": "opus"}}, "jo"))
	must(s.PutGroup(ctx, store.Group{Name: "gate", Runner: "exec", Limit: 1, Config: map[string]any{"cmd": "make test"}}, "jo"))
	_, err := s.AddUser(ctx, "ada", "jo")
	must(err)
	put := func(set map[string]any, unset []string, limit *int, expect map[string]any, weighed bool) (*store.GroupChange, error) {
		return s.PutGroupSettings(ctx, "builders", set, unset, limit, expect, "jo", weighed)
	}
	stands := func() store.Group {
		t.Helper()
		g, err := s.GetGroup(ctx, "builders")
		must(err)
		return *g
	}
	events := func() []store.Event {
		t.Helper()
		evs, err := s.EventsOfKind(ctx, "group_set", 100)
		must(err)
		return evs
	}
	// changed is what the newest group_set says changed, as JSON: its keys
	// are in order, and a number is the same whichever way it was read.
	changed := func() string {
		t.Helper()
		evs := events()
		raw, err := json.Marshal(evs[len(evs)-1].Data["changed"])
		must(err)
		return string(raw)
	}
	refused := func(what string, err error, says string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%s = %v, want it refused saying %q", what, err, says)
		}
	}
	two, three, five, zero, neg := 2, 3, 5, 0, -1
	weighty := "changing group builders is weighty (code): a client sends \"weighed\": true once its person has passed its gate"

	// A model with weighed and the model as it was read: saved, and the answer
	// is the group as it was and as it is.
	ch, err := put(map[string]any{"model": "sonnet"}, nil, nil, map[string]any{"model": "opus", "limit": 2}, true)
	must(err)
	if ch.Was.Config["model"] != "opus" || ch.Is.Config["model"] != "sonnet" || ch.Was.Limit != 2 || ch.Is.Limit != 2 || !reflect.DeepEqual(stands(), ch.Is) {
		t.Fatalf("the save answered %+v, and the group stands %+v", ch, stands())
	}
	if got := changed(); got != `{"model":{"is":"sonnet","was":"opus"}}` {
		t.Errorf("group_set says %s changed, want the model from opus to sonnet", got)
	}

	// Without weighed nothing is written, whatever else the call changes but
	// an effort alone or a limit alone.
	was, n := stands(), len(events())
	for what, c := range map[string]struct {
		set   map[string]any
		unset []string
		limit *int
	}{
		"a model":               {map[string]any{"model": "haiku"}, nil, nil},
		"a login":               {map[string]any{"login_for": "ada"}, nil, nil},
		"a model unset":         {nil, []string{"model"}, nil},
		"an effort and a limit": {map[string]any{"effort": "high"}, nil, &three},
		"a call that says none": {nil, nil, nil},
		"an effort and a model": {map[string]any{"effort": "high", "model": "haiku"}, nil, nil},
	} {
		_, err := put(c.set, c.unset, c.limit, map[string]any{"model": "sonnet", "limit": 2}, false)
		refused(what+" without weighed", err, weighty)
	}
	if !reflect.DeepEqual(stands(), was) || len(events()) != n {
		t.Errorf("a call refused for its weight wrote: the group stands %+v", stands())
	}
	// An effort alone and a limit alone are routine.
	ch, err = put(map[string]any{"effort": "high"}, nil, nil, map[string]any{}, false)
	must(err)
	if ch.Is.Config["effort"] != "high" || ch.Was.Config["effort"] != nil {
		t.Errorf("an effort alone answered %+v", ch)
	}
	if got := changed(); got != `{"effort":{"is":"high","was":null}}` {
		t.Errorf("group_set says %s changed, want an effort set where there was none", got)
	}
	// The limit as a client that read JSON has it, a float.
	ch, err = put(nil, nil, &three, map[string]any{"limit": float64(2)}, false)
	must(err)
	if ch.Was.Limit != 2 || ch.Is.Limit != 3 || changed() != `{"limit":{"is":3,"was":2}}` {
		t.Errorf("a limit alone answered %+v and group_set says %s", ch, changed())
	}

	// A group that moved since it was read is refused, naming both, and
	// nothing is written; so is a limit the client did not say it read.
	was, n = stands(), len(events())
	for what, c := range map[string]struct {
		set    map[string]any
		limit  *int
		expect map[string]any
		says   string
	}{
		"a model that moved":      {map[string]any{"model": "haiku"}, nil, map[string]any{"model": "opus"}, "group builders: its model is sonnet, not the opus it was read as: it changed since it was read"},
		"an effort read as unset": {map[string]any{"effort": "low"}, nil, nil, "its effort is high, not the (not set) it was read as"},
		"a limit that moved":      {nil, &five, map[string]any{"limit": 1}, "its limit is 3, not the 1 it was read as"},
		"a limit not read":        {nil, &five, nil, "its limit is 3, not the (not set) it was read as"},
	} {
		_, err := put(c.set, nil, c.limit, c.expect, true)
		refused(what, err, c.says)
	}
	if !reflect.DeepEqual(stands(), was) || len(events()) != n {
		t.Errorf("a stale call wrote: the group stands %+v", stands())
	}
	// One that already holds what the call gives passes, as the second of two
	// saves the device could not tell the first of reached the yard: no write.
	ch, err = put(map[string]any{"model": "sonnet"}, nil, nil, map[string]any{"model": "opus"}, true)
	must(err)
	if !reflect.DeepEqual(ch.Was, ch.Is) || len(events()) != n {
		t.Errorf("a save the group already holds answered %+v and wrote %d events", ch, len(events())-n)
	}
	ch, err = put(nil, []string{"login_for"}, nil, map[string]any{"login_for": "ada"}, true)
	must(err)
	if !reflect.DeepEqual(ch.Was, ch.Is) || len(events()) != n {
		t.Errorf("an unset of a key that is not there answered %+v and wrote %d events", ch, len(events())-n)
	}

	// A limit of 0 pauses, and a later limit starts the group again, each
	// without weighed; a limit below 0 is refused.
	ch, err = put(nil, nil, &zero, map[string]any{"limit": 3}, false)
	must(err)
	if ch.Is.Limit != 0 || stands().Limit != 0 {
		t.Errorf("a limit of 0 left the group at %d", stands().Limit)
	}
	_, err = put(nil, nil, &neg, map[string]any{"limit": 0}, false)
	refused("a limit below 0", err, "a limit is 0 or more")
	ch, err = put(nil, nil, &two, map[string]any{"limit": float64(0)}, false)
	must(err)
	if ch.Was.Limit != 0 || ch.Is.Limit != 2 || stands().Limit != 2 {
		t.Errorf("a limit after a pause answered %+v", ch)
	}

	// The answer is the undo: the call made again with the was values as the
	// edit, a key that was not there unset, and the is values as expect.
	undo := func(ch *store.GroupChange) error {
		set, unset, expect := map[string]any{}, []string(nil), map[string]any{"limit": ch.Is.Limit}
		for _, k := range []string{"model", "effort", "login_for"} {
			if v, ok := ch.Was.Config[k]; ok {
				set[k] = v
			} else {
				unset = append(unset, k)
			}
			if v, ok := ch.Is.Config[k]; ok {
				expect[k] = v
			}
		}
		_, err := put(set, unset, &ch.Was.Limit, expect, true)
		return err
	}
	for _, edit := range []struct {
		set   map[string]any
		unset []string
		limit *int
	}{
		{map[string]any{"model": "haiku", "effort": "low", "login_for": "ada"}, nil, &five},
		{map[string]any{"model": "opus"}, []string{"effort", "login_for"}, nil},
	} {
		before := stands()
		ch, err = put(edit.set, edit.unset, edit.limit, map[string]any{"model": before.Config["model"], "effort": before.Config["effort"], "login_for": before.Config["login_for"], "limit": before.Limit}, true)
		must(err)
		if reflect.DeepEqual(ch.Was, ch.Is) {
			t.Fatalf("%+v changed nothing", edit)
		}
		must(undo(ch))
		if !reflect.DeepEqual(stands(), before) {
			t.Errorf("the undo of %+v left the group %+v, want %+v", edit, stands(), before)
		}
	}
	// A login names a user the yard has.
	_, err = put(map[string]any{"login_for": "ghost"}, nil, nil, map[string]any{}, true)
	refused("a login of no user", err, "login_for ghost")

	// Any other key is the terminal's, and refused before the group is read:
	// the prompt is PutPrompt's. A group that is not there is not found.
	for _, key := range []string{"cmd", "prompt", "kind", "args", "members"} {
		for _, c := range []struct {
			set   map[string]any
			unset []string
		}{{map[string]any{key: "x"}, nil}, {nil, []string{key}}} {
			_, err := s.PutGroupSettings(ctx, "no-group", c.set, c.unset, nil, nil, "jo", false)
			refused(key, err, "changing group no-group: "+key+" is not changed from a device: set it on the yard's machine, with yardr group set no-group "+key+"=<value>")
		}
	}
	if _, err := s.PutGroupSettings(ctx, "no-group", map[string]any{"model": "opus"}, nil, nil, nil, "jo", true); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a group that is not there = %v, want it not found", err)
	}
	if g, err := s.GetGroup(ctx, "gate"); err != nil || g.Config["cmd"] != "make test" {
		t.Errorf("the exec group stands %+v, %v", g, err)
	}

	// The store holds a model to the operator, whoever calls.
	_, err = s.AddUser(ctx, "jo", "jo")
	must(err)
	must(s.SetSetting(ctx, store.OperatorSetting, "jo", "jo"))
	_, err = s.PutGroupSettings(ctx, "builders", map[string]any{"model": "opus"}, nil, nil, map[string]any{"model": stands().Config["model"]}, "ada", true)
	refused("a model by another than the operator", err, "only the operator")
	if _, err = s.PutGroupSettings(ctx, "builders", map[string]any{"model": "opus"}, nil, nil, map[string]any{"model": stands().Config["model"]}, "jo", true); err != nil {
		t.Errorf("a model by the operator: %v", err)
	}
}

// group_set names a changed key it does not tell the value of: a cmd or an
// args can hold a token, and no event keeps one.
func TestGroupSetKeepsNoSecretValue(t *testing.T) {
	t.Parallel()
	s, ctx := flowDepot(t)
	g := store.Group{Name: "gate", Runner: "exec", Limit: 1, Config: map[string]any{"cmd": "deploy --token s3cret-one"}}
	if err := s.PutGroup(ctx, g, "jo"); err != nil {
		t.Fatal(err)
	}
	g.Config = map[string]any{"cmd": "deploy --token s3cret-two"}
	if err := s.PutGroup(ctx, g, "jo"); err != nil {
		t.Fatal(err)
	}
	evs, err := s.EventsOfKind(ctx, "group_set", 50)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(evs[len(evs)-1].Data)
	if !strings.Contains(string(raw), `"changed":{"cmd":{}}`) || strings.Contains(string(raw), "s3cret") {
		t.Errorf("group_set = %s, want cmd named as changed and no value of it", raw)
	}
}
