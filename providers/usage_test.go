package providers

import "testing"

func TestUsageCounterKeepsTheHighestCount(t *testing.T) {
	var counter UsageCounter
	counter.Input(12)
	counter.Input(12) // duplicated event
	counter.Input(9)  // out-of-order event
	counter.Output(7)
	counter.Output(3) // late, lower cumulative count

	input, output, measured := counter.Snapshot()
	if !measured || input != 12 || output != 7 {
		t.Fatalf("snapshot = (%d, %d, %v), want (12, 7, true)", input, output, measured)
	}
}

func TestUsageCounterDistinguishesZeroFromMissing(t *testing.T) {
	var counter UsageCounter
	counter.Input(0)
	if _, _, measured := counter.Snapshot(); measured {
		t.Fatal("one side alone must not be measured")
	}
	counter.Output(0)
	input, output, measured := counter.Snapshot()
	if !measured || input != 0 || output != 0 {
		t.Fatalf("snapshot = (%d, %d, %v), want (0, 0, true)", input, output, measured)
	}
}

func TestUsageCounterIgnoresNegativeAndMissingSides(t *testing.T) {
	var counter UsageCounter
	counter.Input(-5)
	counter.Output(-1)
	if _, _, measured := counter.Snapshot(); measured {
		t.Fatal("negative counts must not be measured")
	}
	result := RunResult{}
	counter.Fill(&result)
	if result.InputTokens != nil || result.OutputTokens != nil {
		t.Fatalf("fill invented values: %+v", result)
	}
}

func TestUsageCounterFillOnlyReportsObservedSides(t *testing.T) {
	var counter UsageCounter
	counter.Output(4)
	result := RunResult{}
	counter.Fill(&result)
	if result.InputTokens != nil {
		t.Fatalf("input was never observed: %+v", result)
	}
	if result.OutputTokens == nil || *result.OutputTokens != 4 {
		t.Fatalf("output = %v, want 4", result.OutputTokens)
	}
}
