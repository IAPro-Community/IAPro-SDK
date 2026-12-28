// SPDX-License-Identifier: MIT

package model

import "testing"

func TestAccountScopeKeyAndVerifiable(t *testing.T) {
	scope := AccountScope{
		ProviderID:      string(ProviderCodex),
		ProfileID:       "work",
		AccountID:       "acct-123",
		IdentityVersion: "v1",
	}
	if !scope.Verifiable() {
		t.Fatal("expected populated scope to be verifiable")
	}
	if got := scope.Key(); got != "codex/acct-123/v1" {
		t.Fatalf("unexpected scope key: %q", got)
	}

	incomplete := []AccountScope{
		{},
		{ProviderID: "codex", AccountID: "acct-123", IdentityVersion: "v1"},
		{ProviderID: "codex", ProfileID: "work", IdentityVersion: "v1"},
		{ProviderID: "codex", ProfileID: "work", AccountID: "acct-123"},
		{ProfileID: "work", AccountID: "acct-123", IdentityVersion: "v1"},
	}
	for i, sc := range incomplete {
		if sc.Verifiable() {
			t.Fatalf("incomplete scope %d unexpectedly verifiable: %+v", i, sc)
		}
	}
}
