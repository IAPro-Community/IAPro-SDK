// SPDX-License-Identifier: MIT

package codex

import (
	"time"

	"github.com/IAPro-Community/IAPro-SDK/providers"
)

// DecodeModelObservation reuses the CLI parser and filters hidden models.
// Source and account evidence come from the host, not the CLI JSON. In
// particular, a bundled catalog never establishes an account entitlement.
func DecodeModelObservation(raw []byte, source CatalogSource, account *providers.Account, observedAt time.Time) (providers.ModelCatalogObservation, error) {
	var obs providers.ModelCatalogObservation
	obs.ProviderID = "codex"
	obs.ObservedAt = observedAt
	switch source {
	case CatalogBundled:
		if account != nil {
			return providers.ModelCatalogObservation{}, providers.ErrModelCatalogEvidence
		}
		obs.Source = providers.ModelCatalogBundled
	case CatalogRemote:
		if account == nil || account.Validate() != nil || account.Scope.ProviderID != obs.ProviderID {
			return providers.ModelCatalogObservation{}, providers.ErrModelCatalogEvidence
		}
		copy := *account
		obs.Account = &copy
		obs.Source = providers.ModelCatalogAccount
	default:
		return providers.ModelCatalogObservation{}, providers.ErrModelCatalogEvidence
	}
	models, err := DecodeCatalog(raw)
	if err != nil {
		return providers.ModelCatalogObservation{}, err
	}
	if len(models) > providers.MaxCatalogModels {
		return providers.ModelCatalogObservation{}, providers.ErrModelCatalogEvidence
	}
	obs.Models = make([]providers.ModelChoice, 0, len(models))
	for _, m := range models {
		if !m.Listed() {
			continue
		}
		obs.Models = append(obs.Models, providers.ModelChoice{ID: m.Slug, Label: m.DisplayName,
			DefaultReasoning: m.DefaultReasoning, ReasoningLevels: m.ReasoningFactors})
	}
	return obs, nil
}
