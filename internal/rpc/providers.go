package rpc

// ProvidersBoard lists the harness kinds and where this yard uses them.
type ProvidersBoard struct {
	Kinds []ProviderKind `json:"kinds"`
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

// ProviderUse names a group or crew member and the model it requests.
type ProviderUse struct {
	Name  string `json:"name"`
	Model string `json:"model"`
}
