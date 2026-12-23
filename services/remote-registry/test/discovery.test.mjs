import { test } from "node:test";
import assert from "node:assert/strict";
import { createDiscoveryClient } from "../client/discovery.mjs";

const origin = "https://connect.example.org";
const pin = "A".repeat(43), reader = "B".repeat(42) + "A", host = "C".repeat(42) + "A";
const url = origin + "/v1/presence/" + host;
const fixture = { version: 1, host_id: host, url: "https://fixture.trycloudflare.com", sequence: 7 };
function response(status, body = JSON.stringify(fixture), patch = {}) {
  const r = new Response(status === 204 ? null : body, { status, headers: { "Content-Type": "application/json" } });
  Object.defineProperty(r, "url", { value: url, configurable: true });
  for (const [key, value] of Object.entries(patch)) Object.defineProperty(r, key, { value });
  return r;
}
function make(overrides = {}) {
  const calls = [];
  const client = createDiscoveryClient({
    expectedOrigin: origin, currentOrigin: origin,
    identityStore: {
      load: async key => ({ host_id: host, host_public_key: key }),
      acceptEndpoint: async (key, record, time) => { calls.push({ key, record, time }); return record; },
    },
    request: async (url, options) => { calls.push({ url, options }); return response(200); },
    now: () => 1800000000,
    ...overrides,
  });
  return { client, calls };
}

test("reader credential stays at the stable origin; persist before discovery result", async () => {
  const { client, calls } = make();
  assert.deepEqual(calls, []);
  const result = await client.resolve(pin, reader);
  assert.deepEqual(result, { status: "DISCOVERED", endpoint: fixture });
  assert.equal(calls[0].url, url);
  assert.equal(calls[0].options.headers.Authorization, "Bearer " + reader);
  assert.equal(calls[0].options.redirect, "error");
  assert.equal(calls[0].options.credentials, "omit");
  assert.equal(calls[0].options.cache, "no-store");
  assert.deepEqual(calls[1], { key: pin, record: fixture, time: 1800000000 });
  assert.doesNotMatch(JSON.stringify(result), new RegExp(reader));
});

test("404 remains ambiguous; rate limiting and authentication are not transient", async () => {
  for (const [status, expected] of [[204, "OFFLINE"], [404, "NOT_DISCOVERABLE"], [401, "UNAUTHORIZED"], [429, "RATE_LIMITED"], [503, "UNAVAILABLE"], [403, "SECURITY_ERROR"]]) {
    const { client, calls } = make({ request: async () => response(status, "ignored") });
    assert.deepEqual(await client.resolve(pin, reader), { status: expected });
    assert.equal(calls.length, 0);
  }
});

test("rejects malformed credentials, wrong origin, redirects and oversized bodies", async () => {
  assert.throws(() => make({ currentOrigin: "https://other.example" }));
  assert.throws(() => make({ expectedOrigin: "http://connect.example.org", currentOrigin: "http://connect.example.org" }));
  const { client, calls } = make();
  assert.deepEqual(await client.resolve(pin, "B".repeat(43)), { status: "SECURITY_ERROR" });
  assert.equal(calls.length, 0);
  for (const r of [response(200, "x".repeat(2049)), response(200, "{"), response(200, "{}", { redirected: true }), response(200, "{}", { url: "https://other.example/" })]) {
    const { client, calls } = make({ request: async () => r });
    assert.deepEqual(await client.resolve(pin, reader), { status: "SECURITY_ERROR" });
    assert.equal(calls.length, 0);
  }
});

test("no credential request after lost identity or cancellation; verification failure is terminal", async () => {
  const missing = make({ identityStore: { load: async () => null, acceptEndpoint: async () => assert.fail("no identity") } });
  assert.deepEqual(await missing.client.resolve(pin, reader), { status: "IDENTITY_LOST" });
  assert.equal(missing.calls.length, 0);
  const invalid = make({ identityStore: { load: async () => ({ host_id: host, host_public_key: pin }),
    acceptEndpoint: async () => { throw Error("synthetic private detail"); } } });
  assert.deepEqual(await invalid.client.resolve(pin, reader), { status: "SECURITY_ERROR" });
  const abort = new AbortController(); abort.abort();
  const canceled = make();
  assert.deepEqual(await canceled.client.resolve(pin, reader, abort.signal), { status: "CANCELED" });
  assert.equal(canceled.calls.length, 0);
  const failed = make({ request: async () => { throw Error("synthetic transport error"); } });
  assert.deepEqual(await failed.client.resolve(pin, reader), { status: "FAILED" });
});

test("stored discovery only uses a credential supplied by the approved identity store", async () => {
  let approved = false;
  const { client, calls } = make({ identityStore: {
    load: async key => ({ host_id: host, host_public_key: key }),
    acceptEndpoint: async (_, record) => record,
    withDiscoveryCredential: async (key, use) => {
      assert.equal(key, pin);
      if (!approved) throw new Error("pending");
      return use(reader, "read");
    },
  } });
  assert.deepEqual(await client.resolveStored(pin), { status: "SECURITY_ERROR" });
  assert.equal(calls.length, 0);
  approved = true;
  assert.deepEqual(await client.resolveStored(pin), { status: "DISCOVERED", endpoint: fixture });
  assert.equal(calls[0].options.headers.Authorization, "Bearer " + reader);
  const abort = new AbortController();
  abort.abort();
  assert.deepEqual(await client.resolveStored(pin, abort.signal), { status: "CANCELED" });
  assert.equal(calls.length, 1);
});
