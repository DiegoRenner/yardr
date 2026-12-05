package cli

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/store"
)

// partYard is what a home that init never marked set up (no default_kind)
// holds of a yard all the same: what an init cut short left there. Init
// writes the yardmaster's role, then the operator, yardmaster, web_as and hearer
// settings, then the yardmaster crew member, and default_kind last, so a run
// that failed in between leaves the ones before it. The next run finishes
// from them and says so.
type partYard struct {
	// roles are the role prompts in the home, by their path under it: the
	// yardmaster's under packs/<pack>/roles, and under roles what an init
	// before the default pack wrote there.
	roles                       []string
	operator, yardmaster, webAs string // the settings
	style, note                 string // operator_style and operator_note, for the form to start at
	crew                        []string
}

// partYard reads what the home holds of a yard; nil when it holds nothing,
// when default_kind is set (the yard is set up) and when the store has depots,
// groups or beads of work (a yard from before the onboarding, in use).
func (a *app) partYard(ctx context.Context, cfg *config.Config) (*partYard, error) {
	p := &partYard{}
	for _, dir := range []string{cfg.PackRoles("*"), cfg.Roles()} {
		files, _ := filepath.Glob(filepath.Join(dir, "*.md"))
		for _, f := range files {
			if rel, err := filepath.Rel(cfg.Home, f); err == nil {
				p.roles = append(p.roles, rel)
			}
		}
	}
	st, err := a.storeIfAny(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if st != nil {
		all, err := st.Settings(ctx)
		if err != nil {
			return nil, err
		}
		if all["default_kind"] != "" {
			return nil, nil
		}
		depots, err := st.Depots(ctx)
		if err != nil {
			return nil, err
		}
		groups, err := st.Groups(ctx)
		if err != nil {
			return nil, err
		}
		beads, err := st.ListBeads(ctx, store.BeadFilter{All: true})
		if err != nil {
			return nil, err
		}
		if len(depots)+len(groups) > 0 || slices.ContainsFunc(beads, work) {
			return nil, nil
		}
		crew, err := st.Crew(ctx)
		if err != nil {
			return nil, err
		}
		for _, r := range crew {
			p.crew = append(p.crew, r.Name)
		}
		p.operator, p.yardmaster, p.webAs = all["operator"], all["yardmaster"], all[store.WebAsSetting]
		p.style, p.note = all[styleSetting], all[noteSetting]
	}
	if len(p.found(cfg.Home)) == 0 {
		return nil, nil
	}
	return p, nil
}

// found is what the home holds, in words; nil for a nil partYard.
func (p *partYard) found(home string) []string {
	if p == nil {
		return nil
	}
	var out []string
	switch len(p.roles) {
	case 0:
	case 1:
		out = append(out, fmt.Sprintf("the role prompt %s in %s", p.roles[0], home))
	default:
		out = append(out, fmt.Sprintf("the role prompts %s in %s", list(p.roles), home))
	}
	var set []string
	for _, kv := range [][2]string{{"operator", p.operator}, {"yardmaster", p.yardmaster}, {store.WebAsSetting, p.webAs}} {
		if kv[1] != "" {
			set = append(set, kv[0]+" "+kv[1])
		}
	}
	switch len(set) {
	case 0:
	case 1:
		out = append(out, "the setting "+set[0])
	default:
		out = append(out, "the settings "+list(set))
	}
	if len(p.crew) > 0 {
		out = append(out, "the crew member "+list(p.crew))
	}
	return out
}
