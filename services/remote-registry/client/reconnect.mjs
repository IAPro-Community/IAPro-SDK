// SPDX-License-Identifier: MIT
// A bounded retry lifecycle, not a transport or session authority.
// The adapter must verify the current host, device grant and secure channel
// on EVERY attempt; it must settle/terminate all effects on cancellation.
export const MAX_RECONNECT_ATTEMPTS = 6;
const retryable = new Set(["OFFLINE", "UNAVAILABLE"]);
const terminal = new Set(["REVOKED", "UNAUTHORIZED", "UNSUPPORTED", "IDENTITY_LOST", "SECURITY_ERROR", "NOT_DISCOVERABLE", "RATE_LIMITED"]);

function sleep(ms, signal) {
  return new Promise(resolve => {
    if (signal.aborted) { resolve(); return; }
    const finish = () => {
      clearTimeout(timer);
      signal.removeEventListener("abort", finish);
      resolve();
    };
    const timer = setTimeout(finish, ms);
    signal.addEventListener("abort", finish, { once: true });
  });
}

// Equal jitter: half the capped exponential delay plus uniform jitter.
// This is scheduling randomness, never cryptographic randomness.
export function reconnectDelay(attempt, random = Math.random) {
  if (!Number.isInteger(attempt) || attempt < 1 || attempt >= MAX_RECONNECT_ATTEMPTS) throw new RangeError("invalid reconnect attempt");
  const fraction = random();
  if (!Number.isFinite(fraction) || fraction < 0 || fraction >= 1) throw new RangeError("invalid reconnect jitter");
  const cap = Math.min(30000, 1000 * 2 ** (attempt - 1));
  return Math.floor(cap / 2 + fraction * cap / 2);
}

// One instance per authorized device/host lifecycle. Capture the host pin and
// identity in the trusted adapter; never change target or provision new keys
// here. Creation has no effects. Only an explicit resume() starts the loop.
// CONNECTED means the adapter has verified and admitted the secure session;
// discovery presence or an HTTP success alone must NOT return CONNECTED.
export function createReconnectLoop({ attempt, wait = sleep, random = Math.random, observe = () => {} }) {
  if ([attempt, wait, random, observe].some(fn => typeof fn !== "function")) throw new TypeError("invalid reconnect dependencies");
  let active;
  const notify = state => {
    try { observe(Object.freeze(state)); } catch { /* view error is not a transport outcome */ }
  };
  async function resume(signal) {
    if (active) return "BUSY";
    if (signal?.aborted) return "CANCELED";
    const run = new AbortController();
    active = run;
    const cancel = () => run.abort();
    signal?.addEventListener("abort", cancel, { once: true });
    try {
      for (let number = 1; number <= MAX_RECONNECT_ATTEMPTS; number++) {
        if (run.signal.aborted) return "CANCELED";
        notify({ status: "ATTEMPTING", attempt: number });
        if (run.signal.aborted) return "CANCELED";
        // Unknown exceptions fail closed. A trusted adapter explicitly
        // classifies proven transient failures; ambiguous auth never retries.
        const result = await attempt(run.signal);
        if (run.signal.aborted) return "CANCELED";
        if (result === "CONNECTED" || terminal.has(result)) {
          notify({ status: result, attempt: number });
          return run.signal.aborted ? "CANCELED" : result;
        }
        if (!retryable.has(result)) {
          notify({ status: "FAILED", attempt: number });
          return "FAILED";
        }
        if (number === MAX_RECONNECT_ATTEMPTS) {
          notify({ status: "EXHAUSTED", attempt: number });
          return "EXHAUSTED";
        }
        const delayMs = reconnectDelay(number, random);
        notify({ status: "WAITING", attempt: number, delayMs, reason: result });
        if (run.signal.aborted) return "CANCELED";
        await wait(delayMs, run.signal);
      }
      return "FAILED";
    } catch {
      if (run.signal.aborted) return "CANCELED";
      notify({ status: "FAILED" });
      return "FAILED";
    } finally {
      signal?.removeEventListener("abort", cancel);
      active = undefined;
    }
  }
  // Keep the ownership lock until the adapter actually settles, even after
  // cancel(). Do not race a timeout against an uncanceled transport effect.
  return Object.freeze({ resume, cancel: () => active?.abort() });
}
