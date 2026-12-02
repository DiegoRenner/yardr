package store

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
)

// PutGroupSettings changes the model, effort or login_for of the group group
// and its limit (0 pauses it), as the operator's paired device does, at once
// and with no card; any other key, the prompt among them, is a terminal's or a
// card's. expect is the group as the device read it, a key it left out being
// unset: a group that moved since is refused, naming both, unless it already
// holds what the edit gives, so a save the device cannot tell reached the yard
// may be made again. Only an effort alone or a limit alone goes without
// weighed, as on the card. The answer is the undo: this call again, with the
// was values as the edit and the is values as expect.
func (s *Store) PutGroupSettings(ctx context.Context, group string, set map[string]any, unset []string, limit *int, expect map[string]any, actor string, weighed bool) (*GroupChange, error) {
	to := map[string]any{}
	for _, k := range slices.Concat(slices.Sorted(maps.Keys(set)), unset) {
		if !slices.Contains([]string{"model", "effort", "login_for"}, k) {
			return nil, fmt.Errorf("changing group %s: %s is not changed from a device: set it on the yard's machine, with yardr group set %s %s=<value>", group, k, group, k)
		}
		to[k] = set[k]
	}
	if limit != nil {
		to["limit"] = *limit
	}
	names := slices.Sorted(maps.Keys(to))
	routine := slices.Equal(names, []string{"effort"}) || slices.Equal(names, []string{"limit"})
	if err := weighedWriteRefusal("changing group "+group, weighed); err != nil && !routine {
		return nil, err
	}
	var ch *GroupChange
	err := s.writeVia(ctx, func(w *wtx) error {
		actor, err := paneAuthor(w.Tx, callerOf(ctx), actor)
		if err != nil {
			return err
		}
		var g Group
		if ok, err := get(w.Tx, bGroups, group, &g); err != nil {
			return err
		} else if !ok {
			return fmt.Errorf("group %s: %w", group, ErrNotFound)
		}
		is := map[string]any{"limit": g.Limit}
		maps.Copy(is, g.Config)
		show := func(v any) string { return or(grantSettingText(v, v != nil), "(not set)") }
		for _, k := range names {
			if !sameSetting(is[k], expect[k]) && !sameSetting(is[k], to[k]) {
				return fmt.Errorf("group %s: its %s is %s, not the %s it was read as: it changed since it was read", group, k, show(is[k]), show(expect[k]))
			}
		}
		// A key already unset is no refusal, so that a save made again ends as the first did.
		gone := slices.DeleteFunc(slices.Clone(unset), func(k string) bool { _, has := g.Config[k]; return !has })
		ch, err = w.setGroup(ctx, group, GroupEdit{Set: set, Unset: gone, Limit: limit}, actor, nil)
		return err
	})
	if err != nil {
		return nil, err
	}
	return ch, nil
}

// sameSetting says whether a and b are one value as the store keeps it, by
// JSON: a limit a client read as a float is the int the group holds.
func sameSetting(a, b any) bool {
	return reflect.DeepEqual(asStored(map[string]any{"v": a}), asStored(map[string]any{"v": b}))
}
