package store

import "slices"

// TravelOrder lists every stage of the flow once, in the order a bead
// travels them: the main line from Stages[0] to a terminal, each side stage
// directly after the last stage before it that leads to it, and the
// terminals last, in Stages order. The boards serve a flow's stages in this
// order; Stages keeps the order they were written in, and its first stage
// is still the first here.
//
// The main line is signalbox-rs's main_line: from each stage it takes the
// done outcome's stage; where a stage has none (people's and scripts'
// stages, and flows without outcomes) it takes the first of its next stages
// that comes later in Stages, is no terminal and still reaches one without
// passing the line, else its first terminal, else the first that reaches a
// terminal. A stage already on the line is never taken again, so a stage
// that only sends beads back is placed as a side stage.
func (f *Flow) TravelOrder() []string {
	if len(f.Stages) == 0 {
		return nil
	}
	index := func(s string) int { return slices.Index(f.Stages, s) }
	// reaches reports whether a terminal is reached from stage without
	// passing a stage on line.
	reaches := func(stage string, line []string) bool {
		seen := map[string]bool{}
		for todo := []string{stage}; len(todo) > 0; {
			k := todo[len(todo)-1]
			todo = todo[:len(todo)-1]
			if seen[k] || slices.Contains(line, k) {
				continue
			}
			seen[k] = true
			if f.IsTerminal(k) {
				return true
			}
			todo = append(todo, f.Transitions[k]...)
		}
		return false
	}
	var line []string
	for at := f.Stages[0]; at != ""; {
		line = append(line, at)
		if f.IsTerminal(at) {
			break
		}
		from := index(at)
		var nexts []string
		for _, n := range f.Transitions[at] {
			if !slices.Contains(line, n) {
				nexts = append(nexts, n)
			}
		}
		done := ""
		outs := f.OutcomesFrom(at)
		if i := slices.IndexFunc(outs, func(o Outcome) bool { return o.Name == DefaultOutcome }); i >= 0 {
			done = outs[i].To
		}
		at = ""
		if done != "" && !slices.Contains(line, done) {
			at = done
		}
		for _, pick := range []func(string) bool{
			func(n string) bool { return index(n) > from && !f.IsTerminal(n) && reaches(n, line) },
			f.IsTerminal,
			func(n string) bool { return reaches(n, line) },
		} {
			if i := slices.IndexFunc(nexts, pick); at == "" && i >= 0 {
				at = nexts[i]
			}
		}
	}
	order := slices.DeleteFunc(line, f.IsTerminal)
	for _, s := range f.Stages {
		if f.IsTerminal(s) || slices.Contains(order, s) {
			continue
		}
		// After the last placed stage that leads to s, else at the end.
		at := len(order)
		for i := len(order) - 1; i >= 0; i-- {
			if slices.Contains(f.Transitions[order[i]], s) {
				at = i + 1
				break
			}
		}
		order = slices.Insert(order, at, s)
	}
	for _, s := range f.Stages {
		if f.IsTerminal(s) {
			order = append(order, s)
		}
	}
	return order
}
