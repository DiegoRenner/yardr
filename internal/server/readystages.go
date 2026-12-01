package server

import (
	"io/fs"
	"os"
	"slices"
	"strings"

	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/packs"
)

func readyStages(typ string, recs []store.PackImport, groups []store.Group, defaultKind string) ([]map[string]any, error) {
	byGroup := map[string]store.Group{}
	for _, group := range groups {
		byGroup[group.Name] = group
	}
	latest := map[string]store.PackImport{}
	for _, rec := range recs {
		if rec.Depot == "" {
			continue
		}
		if old, ok := latest[rec.Pack]; !ok || rec.At.After(old.At) {
			latest[rec.Pack] = rec
		}
	}
	names := make([]string, 0, len(latest))
	for name := range latest {
		names = append(names, name)
	}
	slices.Sort(names)
	out := []map[string]any{}
	for _, name := range names {
		rec := latest[name]
		p, err := loadReadyRecord(name, rec)
		source := rec.Source
		if rec.Commit != "" {
			source += " at " + rec.Commit[:min(12, len(rec.Commit))]
			if rec.Dirty {
				source += " with uncommitted changes"
			}
		}
		if err != nil {
			out = append(out, map[string]any{"line": name, "source": source, "error": err.Error()})
			continue
		}
		out = appendReadyMaps(out, p, name, source, &rec, byGroup, typ, defaultKind)
	}
	entries, err := fs.ReadDir(packs.FS, ".")
	if err == nil {
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			if _, ok := latest[entry.Name()]; ok {
				continue
			}
			sub, err := fs.Sub(packs.FS, entry.Name())
			if err != nil {
				continue
			}
			p, err := pack.Load(sub, "embedded in yardr")
			if err == nil && p.Kind != pack.KindSource {
				out = appendReadyMaps(out, p, p.Name, "embedded in yardr", nil, byGroup, typ, defaultKind)
			}
		}
	}
	return out, nil
}

func loadReadyRecord(name string, rec store.PackImport) (*pack.Pack, error) {
	if strings.HasPrefix(rec.Source, "embedded in yardr") {
		sub, err := fs.Sub(packs.FS, name)
		if err != nil {
			return nil, err
		}
		return pack.Load(sub, rec.Source)
	}
	return pack.LoadDir(rec.Source)
}

func appendReadyMaps(out []map[string]any, p *pack.Pack, line, source string, rec *store.PackImport, byGroup map[string]store.Group, typ, defaultKind string) []map[string]any {
	flowNames := make([]string, 0, len(p.Flows))
	for _, flow := range p.Flows {
		flowNames = append(flowNames, flow.Name)
	}
	slices.Sort(flowNames)
	for _, flowName := range flowNames {
		var flow pack.Flow
		for _, candidate := range p.Flows {
			if candidate.Name == flowName {
				flow = candidate
				break
			}
		}
		for _, stage := range flow.Stages {
			if stage.End {
				continue
			}
			mapped, group := readyMapGroup(p, stage, rec, byGroup, defaultKind)
			if typ != "" && typ != mapped {
				continue
			}
			stageText := ""
			if stage.File != "" {
				if data, err := p.ReadFile(stage.File); err == nil {
					stageText = string(data)
				}
			}
			outcomes := make([]string, 0, len(stage.Outcomes))
			for _, outcome := range stage.Outcomes {
				outcomes = append(outcomes, outcome.Name)
			}
			slices.Sort(outcomes)
			row := map[string]any{"line": line, "source": source, "flow": flow.Name,
				"flow_type": flow.Type, "stage": stage.Name, "type": mapped,
				"outcomes": outcomes, "stage_file": stageText}
			if group != nil {
				row["group"] = group
			}
			out = append(out, row)
		}
	}
	return out
}

func readyMapGroup(p *pack.Pack, stage pack.Stage, rec *store.PackImport, byGroup map[string]store.Group, defaultKind string) (string, map[string]any) {
	if stage.Group == "" {
		return "human", nil
	}
	name, packName := stage.Group, stage.Group
	if rec != nil {
		if mapped, ok := rec.Groups[name]; ok {
			name = mapped
		}
	}
	runner, kind, prompt, promptError, cmd := "", "", "", "", ""
	if group, ok := byGroup[name]; ok {
		runner = group.Runner
		kind = group.Kind(defaultKind)
		if value, ok := group.Config["cmd"].(string); ok {
			cmd = value
		}
		if path, ok := group.Config["prompt"].(string); ok && path != "" {
			if data, err := os.ReadFile(path); err == nil {
				prompt = string(data)
			} else {
				promptError = err.Error()
			}
		}
	} else {
		for _, group := range p.Groups {
			if group.Name != packName {
				continue
			}
			switch {
			case group.Agent != "":
				runner = "herdr"
				kind = defaultKind
				if data, err := p.ReadFile(group.Agent); err == nil {
					prompt = string(data)
				} else {
					promptError = err.Error()
				}
			case group.Run != "":
				runner = "exec"
				cmd = group.Run
			case group.People:
				runner = "manual"
			}
			break
		}
	}
	mapped := "human"
	switch runner {
	case "herdr":
		mapped = "ai"
	case "exec":
		mapped = "script"
	case "peer":
		mapped = "peer"
	}
	words := strings.Fields(cmd)
	card := runner == "herdr" || (runner == "exec" && len(words) == 1 && words[0] == cmd)
	if runner == "manual" || runner == "peer" {
		card = false
	}
	row := map[string]any{"name": name, "runner": runner, "kind": kind,
		"prompt": prompt, "cmd": cmd, "card": card}
	if promptError != "" {
		row["prompt_error"] = promptError
	}
	return mapped, row
}
