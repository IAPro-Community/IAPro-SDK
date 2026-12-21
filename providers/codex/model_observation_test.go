package codex

import (
	"testing"
	"time"

	"github.com/IAPro-Community/IAPro-SDK/model"
	"github.com/IAPro-Community/IAPro-SDK/providers"
)

func TestDecodeModelObservation(t *testing.T) {
	raw := []byte(`{"models":[{"slug":"hidden","visibility":"hide"},{"slug":"shown","visibility":"list","display_name":"Shown"}]}`)
	now := time.Unix(1700000000, 0)
	a := providers.Account{OwnerID: "owner", Scope: model.AccountScope{
		ProviderID: "codex", ProfileID: "profile", AccountID: "physical", IdentityVersion: "one",
	}}
	obs, err := DecodeModelObservation(raw, CatalogBundled, nil, now)
	if err != nil || len(obs.Models) != 1 || obs.Models[0].ID != "shown" {
		t.Fatalf("listed options: %+v %v", obs, err)
	}
	if _, err := providers.ProjectModelCatalog(a, obs, now, time.Minute); err != nil {
		t.Fatal(err)
	}
	obs, err = DecodeModelObservation(raw, CatalogRemote, &a, now)
	if err != nil || obs.Account == nil || obs.Source != providers.ModelCatalogAccount {
		t.Fatalf("account observation: %+v %v", obs, err)
	}
	a.Scope.IdentityVersion = "two"
	if _, err := providers.ProjectModelCatalog(a, obs, now, time.Minute); err == nil {
		t.Fatal("old generation accepted")
	}
	if _, err := DecodeModelObservation(raw, CatalogRemote, nil, now); err == nil {
		t.Fatal("remote observation without account")
	}
	if _, err := DecodeModelObservation(raw, CatalogBundled, &a, now); err == nil {
		t.Fatal("bundled observation marked as account-owned")
	}
}
