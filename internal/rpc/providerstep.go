package rpc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"sync"
	"time"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/store"
)

// The socket and device listener have separate API adapters over one store.
// One process-wide lock spans both adapters' check-and-add pass.
var providerStepMu sync.Mutex

type providerStepResult struct {
	Bead string `json:"bead"`
	Ask  uint64 `json:"ask"`
}

func providerStep(ctx context.Context, st *store.Store, kind, step, actor string) (*providerStepResult, error) {
	if st == nil {
		return nil, fmt.Errorf("provider step: the yard is unavailable")
	}
	user, err := st.GetUser(ctx, actor)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("provider step: read the calling user: %w", err)
		}
		return nil, fmt.Errorf("provider step: only an operator may file a provider step")
	}
	if !user.IsOperator() {
		return nil, fmt.Errorf("provider step: only an operator may file a provider step")
	}

	journal, err := st.GetBead(ctx, "yard-providers")
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("provider step: read the providers journal: %w", err)
	}
	if err == nil {
		// Any agent may make a bead with this handle and put an ask on it
		// first: only the yard's own journal and the yard's own asks are a
		// standing card, or a planted one would be handed back as the yard's.
		if journal.Type != store.TypeJournal || journal.CreatedBy == nil || *journal.CreatedBy != "yard" {
			return nil, fmt.Errorf("provider step: bead yard-providers is not the yard's providers journal")
		}
		notes, err := st.Notes(ctx, journal.ID)
		if err != nil {
			return nil, fmt.Errorf("provider step: read the providers journal: %w", err)
		}
		for _, resolved := range store.ResolveAsks(notes, time.Now()) {
			if resolved.State != store.AskOpen || resolved.Note.Author != "yard" {
				continue
			}
			for _, line := range resolved.Ask.Context {
				if line == agents.ProviderStepMarker(kind, step) {
					return &providerStepResult{Bead: journal.ID, Ask: resolved.Note.Seq}, nil
				}
			}
		}
	}

	h, ok := agents.Lookup(kind)
	if !ok {
		return nil, fmt.Errorf("unknown harness kind %q", kind)
	}
	if step == "install" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("provider step: find the home directory: %w", err)
		}
		if h.Fetch == nil {
			return nil, fmt.Errorf("%s: yardr pins no file for %s/%s; see https://yardr.dev/docs/doctor", h.Label, runtime.GOOS, runtime.GOARCH)
		}
		d := h.Fetch.For(runtime.GOOS, runtime.GOARCH, home)
		if d == nil {
			return nil, fmt.Errorf("%s: yardr pins no file for %s/%s; see https://yardr.dev/docs/doctor", h.Label, runtime.GOOS, runtime.GOARCH)
		}
		if fi, err := os.Lstat(d.Path); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
			return nil, fmt.Errorf("%s %s is installed already at %s", h.Label, d.Version, d.Path)
		}
		if p, err := exec.LookPath(kind); err == nil {
			return nil, fmt.Errorf("%s %s is installed already at %s", h.Label, d.Version, p)
		}
		if journal, err = providersJournal(ctx, st, journal, kind, step); err != nil {
			return nil, err
		}
		argv := []string{"harness", "install", kind}
		ask := store.Ask{
			Question: fmt.Sprintf("Install %s %s on %s/%s?", h.Label, d.Version, runtime.GOOS, runtime.GOARCH),
			To:       actor,
			Context: []string{
				fmt.Sprintf("Install %s %s at %s. No shell runs.", h.Label, h.Fetch.Version, h.Fetch.Path),
				fmt.Sprintf("requested_by: %s", actor),
				agents.ProviderStepMarker(kind, step),
			},
			Run: &store.AskRun{
				Argv:        argv,
				Description: "Install a pinned harness on the yard's machine",
				Does: []string{
					fmt.Sprintf("Install %s %s on the yard's machine at %s.", h.Label, h.Fetch.Version, h.Fetch.Path),
					"Download only yardr's pinned file, check it, and run no shell.",
				},
			},
		}
		seq, err := st.AddAsk(store.WithYardRunAsk(ctx), journal.ID, ask, "yard")
		if err != nil {
			return nil, fmt.Errorf("provider step: file the provider card: %w", err)
		}
		return &providerStepResult{Bead: journal.ID, Ask: seq}, nil
	}
	if step == "sign_in" {
		return providerSignIn(ctx, st, h, journal, actor)
	}
	if step != "use" {
		return nil, fmt.Errorf("%s cannot take step %q now", h.Label, step)
	}

	settings, err := st.Settings(ctx)
	if err != nil {
		return nil, fmt.Errorf("provider step: read the provider settings: %w", err)
	}
	groups, err := st.Groups(ctx)
	if err != nil {
		return nil, fmt.Errorf("provider step: read the provider groups: %w", err)
	}
	crew, err := st.Crew(ctx)
	if err != nil {
		return nil, fmt.Errorf("provider step: read the provider crew: %w", err)
	}
	def := settings[store.DefaultKindSetting]
	inUse := slices.ContainsFunc(groups, func(g store.Group) bool {
		return g.Runner == "herdr" && g.Kind(def) == kind
	})
	if !inUse {
		inUse = slices.ContainsFunc(crew, func(c store.CrewMember) bool {
			memberKind := c.Kind
			if memberKind == "" {
				memberKind = def
			}
			return c.Runner == "herdr" && memberKind == kind
		})
	}
	if inUse {
		return nil, fmt.Errorf("%s is in use already", h.Label)
	}
	users, err := st.Users(ctx)
	if err != nil {
		return nil, fmt.Errorf("provider step: read the provider users: %w", err)
	}
	groupName := kind + "-workers"
	for n := 2; ; n++ {
		if !slices.ContainsFunc(groups, func(g store.Group) bool { return g.Name == groupName }) &&
			!slices.ContainsFunc(crew, func(c store.CrewMember) bool { return c.Name == groupName }) &&
			!slices.ContainsFunc(users, func(u store.User) bool { return u.Name == groupName }) {
			break
		}
		groupName = fmt.Sprintf("%s-workers-%d", kind, n)
	}

	if journal, err = providersJournal(ctx, st, journal, kind, step); err != nil {
		return nil, err
	}

	argv := []string{"group", "add", groupName, "--runner", "herdr", "--set", "kind=" + kind, "--limit", "1"}
	ask := store.Ask{
		Question: fmt.Sprintf("Add group %s on %s?", groupName, h.Label),
		To:       actor,
		Context: []string{
			fmt.Sprintf("The yard's %s provider step asks to use %s.", h.Label, h.Label),
			fmt.Sprintf("requested_by: %s", actor),
			agents.ProviderStepMarker(kind, step),
		},
		Run: &store.AskRun{
			Argv:        argv,
			Description: "Add a provider worker group",
			Does: []string{
				fmt.Sprintf("Add the %s harness group %s with a limit of 1.", h.Label, groupName),
			},
		},
	}
	seq, err := st.AddAsk(store.WithYardRunAsk(ctx), journal.ID, ask, "yard")
	if err != nil {
		return nil, fmt.Errorf("provider step: file the provider card: %w", err)
	}
	return &providerStepResult{Bead: journal.ID, Ask: seq}, nil
}

// providersJournal is the providers journal, made by the yard where journal,
// as read, is none yet.
func providersJournal(ctx context.Context, st *store.Store, journal *store.Bead, kind, step string) (*store.Bead, error) {
	if journal != nil {
		return journal, nil
	}
	journal, err := st.CreateBead(ctx, store.NewBead{ID: "yard-providers", Title: "Provider steps", Type: store.TypeJournal, Stage: "journal",
		Metadata: map[string]any{"provider_step": map[string]any{"kind": kind, "step": step}}}, "yard")
	if err != nil {
		return nil, fmt.Errorf("provider step: make the providers journal: %w", err)
	}
	return journal, nil
}

// A ProviderStep ask is authored by the yard, so its device audit follows that
// author instead of the operator who requested it.
func userCallVia(ctx context.Context, method, user, via string) context.Context {
	if method == "ProviderStep" {
		user = "yard"
	}
	return store.WithVia(ctx, user, via)
}
