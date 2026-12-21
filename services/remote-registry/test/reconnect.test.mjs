import { test } from "node:test";
import assert from "node:assert/strict";
import { createReconnectLoop, reconnectDelay, MAX_RECONNECT_ATTEMPTS } from "../client/reconnect.mjs";

test("explicit resume only; transient backoff and successful admission", async () => {
  const results = ["OFFLINE", "UNAVAILABLE", "CONNECTED"], delays = [], observed = [];
  let calls = 0;
  const loop = createReconnectLoop({
    attempt: async () => results[calls++],
    wait: async ms => { delays.push(ms); },
    random: () => 0.5,
    observe: state => observed.push(state.status),
  });
  assert.equal(calls, 0);
  assert.equal(await loop.resume(), "CONNECTED");
  assert.equal(calls, 3);
  assert.deepEqual(delays, [750, 1500]);
  assert.deepEqual(observed, ["ATTEMPTING", "WAITING", "ATTEMPTING", "WAITING", "ATTEMPTING", "CONNECTED"]);
});

test("retry budget is bounded and never retries a terminal security outcome", async () => {
  let attempts = 0;
  const delays = [];
  const loop = createReconnectLoop({ attempt: async () => { attempts++; return "OFFLINE"; },
    wait: async ms => { delays.push(ms); }, random: () => 0 });
  assert.equal(await loop.resume(), "EXHAUSTED");
  assert.equal(attempts, MAX_RECONNECT_ATTEMPTS);
  assert.deepEqual(delays, [500, 1000, 2000, 4000, 8000]);
  for (const result of ["REVOKED", "UNAUTHORIZED", "UNSUPPORTED", "IDENTITY_LOST", "SECURITY_ERROR", "NOT_DISCOVERABLE", "RATE_LIMITED", "UNKNOWN"]) {
    let calls = 0;
    const next = createReconnectLoop({ attempt: async () => { calls++; return result; }, wait: async () => assert.fail("terminal retry") });
    assert.equal(await next.resume(), result === "UNKNOWN" ? "FAILED" : result);
    assert.equal(calls, 1);
  }
});

test("cancellation keeps ownership until a late adapter settles", async () => {
  let finish, signal;
  const loop = createReconnectLoop({ attempt: s => { signal = s; return new Promise(r => { finish = r; }); } });
  const run = loop.resume();
  loop.cancel();
  assert.equal(signal.aborted, true);
  assert.equal(await loop.resume(), "BUSY");
  finish("CONNECTED");
  assert.equal(await run, "CANCELED");
});

test("observer cancellation prevents I/O; pre-aborted caller stays idle", async () => {
  let calls = 0;
  const loop = createReconnectLoop({ attempt: async () => { calls++; return "CONNECTED"; },
    observe: state => { if (state.status === "ATTEMPTING") loop.cancel(); } });
  assert.equal(await loop.resume(), "CANCELED");
  const abort = new AbortController();
  abort.abort();
  assert.equal(await loop.resume(abort.signal), "CANCELED");
  assert.equal(calls, 0);
});

test("cancel while waiting prevents next attempt", async () => {
  let calls = 0, signal, finish;
  const abort = new AbortController();
  const loop = createReconnectLoop({ attempt: async () => { calls++; return "OFFLINE"; },
    wait: (_, s) => { signal = s; return new Promise(resolve => { finish = resolve; }); } });
  const run = loop.resume(abort.signal);
  await Promise.resolve();
  abort.abort();
  assert.equal(signal.aborted, true);
  finish();
  assert.equal(await run, "CANCELED");
  assert.equal(calls, 1);
});

test("unknown errors are sanitized and fail closed; jitter is bounded", async () => {
  const observed = [];
  const loop = createReconnectLoop({ attempt: async () => { throw Error("synthetic private detail"); }, observe: s => observed.push(s) });
  assert.equal(await loop.resume(), "FAILED");
  assert.doesNotMatch(JSON.stringify(observed), /private detail/);
  assert.equal(reconnectDelay(1, () => 0), 500);
  assert.equal(reconnectDelay(5, () => 0.999), 15992);
  assert.throws(() => reconnectDelay(0));
  assert.throws(() => reconnectDelay(1, () => 1));
});
