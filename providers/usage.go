package providers

// UsageCounter accumulates the cumulative token counts a streaming adapter
// reports. Providers send counters as a running total, and a duplicated, late
// or out-of-order event must never lower the measurement. The zero value is
// ready to use; the counter is not safe for concurrent use, which matches a
// single stream reader.
type UsageCounter struct {
	input, output       int64
	sawInput, sawOutput bool
}

// Input records a cumulative input-token count. Negative values are ignored.
// Zero is a measured value and is kept as such.
func (u *UsageCounter) Input(tokens int64) {
	if tokens < 0 {
		return
	}
	if !u.sawInput || tokens > u.input {
		u.input = tokens
	}
	u.sawInput = true
}

// Output records a cumulative output-token count. Negative values are ignored.
// Zero is a measured value and is kept as such.
func (u *UsageCounter) Output(tokens int64) {
	if tokens < 0 {
		return
	}
	if !u.sawOutput || tokens > u.output {
		u.output = tokens
	}
	u.sawOutput = true
}

// Snapshot returns the highest counts observed and whether both sides were
// reported. When measured is false the host must estimate instead of treating
// the missing side as zero.
func (u *UsageCounter) Snapshot() (input, output int64, measured bool) {
	return u.input, u.output, u.sawInput && u.sawOutput
}

// Fill copies the measured counts into result, leaving a side nil when it was
// never reported. It never invents a value.
func (u *UsageCounter) Fill(result *RunResult) {
	if result == nil {
		return
	}
	if u.sawInput {
		value := u.input
		result.InputTokens = &value
	}
	if u.sawOutput {
		value := u.output
		result.OutputTokens = &value
	}
}
