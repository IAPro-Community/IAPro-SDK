// SPDX-License-Identifier: MIT

package providers

import (
	"github.com/IAPro-Community/IAPro-SDK/model"
	"github.com/IAPro-Community/IAPro-SDK/providers/spec"
)

// CatalogEntry is read-only provider metadata. Advertised capabilities are
// intersected with implemented adapter ports, never inferred from a spec or
// installation alone. Host policy can further restrict the returned entries.
type CatalogEntry struct {
	ID              string                `json:"id"`
	DisplayName     string                `json:"display_name"`
	ShortBadge      string                `json:"short_badge,omitempty"`
	InstallGuideURL string                `json:"install_guide_url,omitempty"`
	AuthKind        spec.AuthKind         `json:"auth_kind"`
	QuotaSource     spec.QuotaSource      `json:"quota_source"`
	ModelGroups     []spec.ModelGroupSpec `json:"model_groups,omitempty"`
	Capabilities    model.Capabilities    `json:"capabilities"`
	Execution       bool                  `json:"execution"`
}

// Catalog exposes only explicitly registered adapters. allowed is mandatory:
// registration is not permission to expose a provider to a particular owner.
// It performs no detection, quota probing, installation or authentication.
func (r *Registry) Catalog(allowed func(string) bool) []CatalogEntry {
	out := make([]CatalogEntry, 0)
	if allowed == nil {
		return out
	}
	for _, entry := range r.List() {
		if !allowed(entry.Spec.ID) {
			continue
		}
		caps := entry.Adapter.Capabilities()
		_, auth := entry.Adapter.(AccountLifecycle)
		_, usage := entry.Adapter.(UsageProvider)
		_, execution := entry.Adapter.(ExecutionProvider)
		_, session := entry.Adapter.(SessionProvider)
		caps.Login = caps.Login && auth
		caps.Logout = caps.Logout && auth
		caps.Usage = caps.Usage && usage
		caps.Resume = caps.Resume && session && execution
		// This SDK slice never authorizes cross-account resume or hot switching.
		caps.CrossAccountResume = false
		caps.HotAccountSwitch = false
		out = append(out, CatalogEntry{
			ID: entry.Spec.ID, DisplayName: entry.Spec.DisplayName,
			ShortBadge: entry.Spec.ShortBadge, InstallGuideURL: entry.Spec.InstallGuideURL,
			AuthKind: entry.Spec.AuthKind, QuotaSource: entry.Spec.Quota,
			ModelGroups: entry.Spec.ModelGroups, Capabilities: caps, Execution: execution,
		})
	}
	return out
}
