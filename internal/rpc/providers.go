package rpc

import (
	"time"

	"yardr.dev/yardr/internal/limits"
)

// ProvidersBoard lists the harness kinds and where this yard uses them, and
// the maker of each provider word a source maps a kind to.
type ProvidersBoard struct {
	Kinds     []ProviderKind `json:"kinds"`
	Providers []ProviderName `json:"providers"`
}

// ProviderName is a provider word a source's limits table maps a kind to, and
// the maker a client shows for it, the word being its fallback.
type ProviderName struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

// ProviderKind describes one harness kind and every place it is used.
type ProviderKind struct {
	Kind          string        `json:"kind"`
	Label         string        `json:"label"`
	Provider      string        `json:"provider"`
	InUse         bool          `json:"in_use"`
	Groups        []ProviderUse `json:"groups"`
	Crew          []ProviderUse `json:"crew"`
	Models        []string      `json:"models"`
	ModelsUnknown string        `json:"models_unknown"`
}

// ProviderUse names a group or crew member, the model it requests and the
// provider it burns, which is empty where nothing says.
type ProviderUse struct {
	Name     string `json:"name"`
	Model    string `json:"model"`
	Provider string `json:"provider"`
	Routed   bool   `json:"routed"`
}

// ProviderStatusBoard is what the store holds of the yard's providers: the
// usage windows the daemon last told of each, which source answers for each
// harness kind, the groups that are paused and the kinds whose sign-in was
// lost. Every list is an array, empty where there is nothing to say.
type ProviderStatusBoard struct {
	Limits    []ProviderLimits     `json:"limits"`
	Kinds     []ProviderKindSource `json:"kinds"`
	Paused    []PausedGroup        `json:"paused"`
	SignedOut []SignedOutKind      `json:"signed_out"`
}

// ProviderLimits is the latest answer the daemon told of one provider read
// under one login: its plan and windows, or why it gave none.
type ProviderLimits struct {
	Source   string          `json:"source"`
	Provider string          `json:"provider"`
	Login    string          `json:"login"`
	At       time.Time       `json:"at"`
	Plan     string          `json:"plan"`
	Windows  []limits.Window `json:"windows"`
	Unknown  string          `json:"unknown"`
}

// ProviderKindSource is the source and provider that say the limits of a
// harness kind, or, with neither, why none does.
type ProviderKindSource struct {
	Kind     string `json:"kind"`
	Source   string `json:"source"`
	Provider string `json:"provider"`
	Unknown  string `json:"unknown"`
}

// PausedGroup is a group that starts agents and may start none (its limit
// is 0), with the harness kind its agents are.
type PausedGroup struct {
	Group string `json:"group"`
	Kind  string `json:"kind"`
}

// SignedOutKind is a harness kind whose sign-in was lost: when its harness
// last stopped at its login screen, and which crew member or group's
// session it was.
type SignedOutKind struct {
	Kind  string    `json:"kind"`
	At    time.Time `json:"at"`
	Crew  string    `json:"crew"`
	Group string    `json:"group"`
}
