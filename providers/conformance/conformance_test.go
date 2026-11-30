package conformance

import "testing"

// TestFallbackAllowedCoversTheContract pins the mapping from evidence to the
// routing boundary. The decision itself belongs to routing; this test proves
// the vocabulary reaches it as the hosts expect.
func TestFallbackAllowedCoversTheContract(t *testing.T) {
	cases := []struct {
		name string
		ev   Evidence
		want bool
	}{
		{"success never advances", Evidence{Outcome: OutcomeSucceeded}, false},
		{"transient failure before output advances", Evidence{Outcome: OutcomeUnavailable}, true},
		{"proven pre-dispatch failure advances", Evidence{Outcome: OutcomeFailedBeforeOutput}, true},
		{"failure after output never advances", Evidence{Outcome: OutcomeFailedAfterOutput, Chunks: 1}, false},
		{"an emitted chunk blocks the chain", Evidence{Outcome: OutcomeUnavailable, Chunks: 1}, false},
		{"authentication failure never advances", Evidence{Outcome: OutcomeAuthFailed}, false},
		{"cancellation never advances", Evidence{Outcome: OutcomeUnavailable, Canceled: true}, false},
		{"possible effects never advance", Evidence{Outcome: OutcomeUnavailable, EffectsPossible: true}, false},
		{"pre-dispatch failure with effects advances", Evidence{Outcome: OutcomeFailedBeforeOutput, BeforeDispatch: true, EffectsPossible: true}, true},
		{"reconciled effects alone do not authorize replay", Evidence{Outcome: OutcomeUnavailable, EffectsPossible: true, EffectsReconciled: true}, false},
		{"proven absence of effects authorizes replay", Evidence{Outcome: OutcomeUnavailable, EffectsPossible: true, EffectsReconciled: true, NoSideEffects: true}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.ev.FallbackAllowed(); got != tc.want {
				t.Fatalf("FallbackAllowed() = %v, want %v (evidence %+v)", got, tc.want, tc.ev)
			}
		})
	}
}

func TestCheckReportsMismatches(t *testing.T) {
	ev := Evidence{Outcome: OutcomeUnavailable, Chunks: 0}
	if err := ev.Check(Expectation{Outcome: OutcomeUnavailable, Fallback: true}); err != nil {
		t.Fatalf("matching evidence: %v", err)
	}
	if err := ev.Check(Expectation{Outcome: OutcomeAuthFailed, Fallback: false}); err == nil {
		t.Fatal("wrong outcome passed")
	}
	if err := ev.Check(Expectation{Outcome: OutcomeUnavailable, Fallback: false}); err == nil {
		t.Fatal("wrong fallback passed")
	}
}

func TestValidateRejectsMalformedEvidence(t *testing.T) {
	if err := (Evidence{Outcome: "nope"}).Validate(); err == nil {
		t.Fatal("unknown outcome passed validation")
	}
	if err := (Evidence{Outcome: OutcomeSucceeded, Chunks: -1}).Validate(); err == nil {
		t.Fatal("negative chunk count passed validation")
	}
	if err := (Evidence{Outcome: OutcomeSucceeded}).Validate(); err != nil {
		t.Fatalf("valid evidence rejected: %v", err)
	}
}
