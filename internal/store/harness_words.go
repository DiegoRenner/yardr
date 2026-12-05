package store

// HarnessWords are what a harness file says of the kind's own program that
// the yard once wrote as Go for each kind: how it lists its models, the
// first-start state it keeps in its home, the switch for its own memory and
// the flags that let it read a brief. internal/agents holds them to their
// form when it loads the file; a kind whose file names none of them has no
// model list, no seeding, no memory switch and no brief flags.
type HarnessWords struct {
	// Models is how the installed program's models are listed; nil lists
	// none.
	Models *ModelList `yaml:"models" json:"models,omitempty"`
	// Seed is the JSON file in a session's home that keeps the harness's
	// first-start state, and the keys the yard sets true in it; nil seeds
	// nothing.
	Seed *HomeSeed `yaml:"seed" json:"seed,omitempty"`
	// MemoryOff switches the harness's own memory off in a session the yard
	// starts, so the yard's memory is the only one it has; nil switches
	// nothing.
	MemoryOff *MemoryOff `yaml:"memory_off" json:"memory_off,omitempty"`
	// MemoryDir is where the harness keeps its own memory of a project,
	// under the home, with {project} in it; "" when no such place is known.
	MemoryDir string `yaml:"memory_dir" json:"memory_dir,omitempty"`
	// BriefArgs are the arguments that let a session read its brief from a
	// directory outside its tree, with {dir} in them; nil for none.
	BriefArgs []string `yaml:"brief_args" json:"brief_args,omitempty"`
}

// ModelList lists a kind's models from exactly one of the output of Run, the
// text of File (a clean path or glob under the home, written ~/...) or the
// fixed List. From and To bound the lines read, and every match of Pick is a
// model, its capture groups joined with "/".
type ModelList struct {
	Run  []string `yaml:"run" json:"run,omitempty"`
	File string   `yaml:"file" json:"file,omitempty"`
	List []string `yaml:"list" json:"list,omitempty"`
	From string   `yaml:"from" json:"from,omitempty"`
	To   string   `yaml:"to" json:"to,omitempty"`
	Pick string   `yaml:"pick" json:"pick,omitempty"`
}

// HomeSeed is a JSON file under a session's home and the key paths the yard
// sets true in it: Trusted, with {dir} for the folder a session starts in,
// before a start in the home, and Onboarded once a login the yard led is
// made.
type HomeSeed struct {
	File      string   `yaml:"file" json:"file"`
	Trusted   []string `yaml:"trusted" json:"trusted,omitempty"`
	Onboarded []string `yaml:"onboarded" json:"onboarded,omitempty"`
}

// MemoryOff is what a session starts with to switch the harness's memory
// off: environment entries, and arguments left out when the group's own
// arguments hold Unless (or its two words joined with "=").
type MemoryOff struct {
	Env    []string `yaml:"env" json:"env,omitempty"`
	Args   []string `yaml:"args" json:"args,omitempty"`
	Unless []string `yaml:"unless" json:"unless,omitempty"`
}
