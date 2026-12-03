package providers

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/IAPro-Community/IAPro-SDK/model"
)

func TestProjectModelCatalogScopeAndFreshness(t *testing.T) {
	now := time.Unix(1700000000, 0)
	account := Account{OwnerID: "owner", Scope: model.AccountScope{
		ProviderID: "codex", ProfileID: "profile", AccountID: "physical", IdentityVersion: "generation",
	}}
	obs := ModelCatalogObservation{ProviderID: "codex", Source: ModelCatalogAccount, Account: &account, ObservedAt: now,
		Models: []ModelChoice{{ID: "model-a", DefaultReasoning: "low", ReasoningLevels: []string{"low", "high"}}}}
	view, err := ProjectModelCatalog(account, obs, now, time.Minute)
	if err != nil || len(view.Models) != 1 || view.Models[0].Label != "model-a" {
		t.Fatalf("projection: %+v %v", view, err)
	}
	view.Models[0].ReasoningLevels[0] = "mutated"
	if obs.Models[0].ReasoningLevels[0] != "low" {
		t.Fatal("projection aliases observation")
	}
	raw, err := json.Marshal(view)
	if err != nil || strings.Contains(string(raw), "physical") || strings.Contains(string(raw), "generation") {
		t.Fatal("scope leaked to view")
	}
	for _, tc := range []struct {
		name string
		edit func(*Account, *ModelCatalogObservation)
	}{
		{"other owner", func(a *Account, _ *ModelCatalogObservation) { a.OwnerID = "other" }},
		{"other generation", func(a *Account, _ *ModelCatalogObservation) { a.Scope.IdentityVersion = "old" }},
		{"other credential scope", func(a *Account, _ *ModelCatalogObservation) { a.Scope.CredentialScope = "other" }},
		{"future", func(_ *Account, o *ModelCatalogObservation) { o.ObservedAt = now.Add(time.Second) }},
		{"expired", func(_ *Account, o *ModelCatalogObservation) { o.ObservedAt = now.Add(-time.Minute) }},
		{"no account", func(_ *Account, o *ModelCatalogObservation) { o.Account = nil }},
		{"source mismatch", func(_ *Account, o *ModelCatalogObservation) { o.Source = ModelCatalogBundled }},
		{"other provider", func(_ *Account, o *ModelCatalogObservation) { o.ProviderID = "claude" }},
		{"duplicate", func(_ *Account, o *ModelCatalogObservation) { o.Models = append(o.Models, o.Models[0]) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, o := account, obs
			tc.edit(&a, &o)
			if _, err := ProjectModelCatalog(a, o, now, time.Minute); !errors.Is(err, ErrModelCatalogEvidence) {
				t.Fatalf("accepted invalid evidence: %v", err)
			}
		})
	}
	obs.Account, obs.Source, obs.Models = nil, ModelCatalogBundled, nil
	view, err = ProjectModelCatalog(account, obs, now, time.Minute)
	if err != nil || view.Source != ModelCatalogBundled || view.Models == nil || len(view.Models) != 0 {
		t.Fatalf("empty bundled view: %+v %v", view, err)
	}
}

func TestProjectModelCatalogRejectsMalformedEntries(t *testing.T) {
	now := time.Unix(1700000000, 0)
	account := Account{OwnerID: "owner", Scope: model.AccountScope{
		ProviderID: "codex", ProfileID: "profile", AccountID: "physical", IdentityVersion: "generation",
	}}
	for _, m := range []ModelChoice{
		{ID: ""}, {ID: " x"}, {ID: "x\n"}, {ID: "x", Label: "a\x00b"},
		{ID: "x", ReasoningLevels: []string{"low", "low"}},
		{ID: "x", DefaultReasoning: "high", ReasoningLevels: []string{"low"}},
	} {
		obs := ModelCatalogObservation{ProviderID: "codex", Source: ModelCatalogBundled, ObservedAt: now, Models: []ModelChoice{m}}
		if _, err := ProjectModelCatalog(account, obs, now, time.Minute); !errors.Is(err, ErrModelCatalogEvidence) {
			t.Fatalf("invalid choice accepted: %+v %v", m, err)
		}
	}
}
