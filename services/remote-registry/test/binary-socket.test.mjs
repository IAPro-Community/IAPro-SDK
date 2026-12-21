import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { openBinaryWebSocket, MAX_BINARY_FRAME } from "../client/binary-socket.mjs";

const f = JSON.parse(readFileSync(new URL("../../../remoteconnect/testdata/peer_v1.json", import.meta.url)));
const origin = "https://connect.example.org";
class FixtureSocket extends EventTarget {
  readyState = 0;
  protocol = "";
  extensions = "";
  bufferedAmount = 0;
  closed = false;
  sent = [];
  send(data) { this.sent.push(data.slice()); }
  close() { this.closed = true; this.readyState = 3; }
  open(protocol) { this.protocol = protocol; this.readyState = 1; this.dispatchEvent(new Event("open")); }
  message(data) { this.dispatchEvent(new MessageEvent("message", { data })); }
}
const bytes = n => new Uint8Array(n).buffer;
async function fixture(overrides = {}) {
  const ws = new FixtureSocket();
  let target;
  const socket = await openBinaryWebSocket({
    endpoint: f.endpoint, pinnedHostKey: f.host_public, minSequence: f.endpoint.sequence,
    expectedOrigin: origin, currentOrigin: origin, now: () => f.endpoint.issued_at,
    socketFactory(url, protocol) {
      target = url;
      queueMicrotask(() => ws.open(protocol));
      return ws;
    },
    ...overrides,
  });
  return { socket, ws, target };
}

test("opens fixed verified binary endpoint and preserves message order", async () => {
  const { socket, ws, target } = await fixture();
  try {
    assert.equal(target, "wss://fixture.trycloudflare.com/remote-connect/v1/stream");
    assert.equal(ws.binaryType, "arraybuffer");
    ws.message(Uint8Array.of(1, 2).buffer);
    ws.message(Uint8Array.of(3).buffer);
    assert.deepEqual(await socket.readFrame(16), Uint8Array.of(1, 2));
    assert.deepEqual(await socket.readFrame(16), Uint8Array.of(3));
    const pending = socket.readFrame(16);
    ws.message(Uint8Array.of(4).buffer);
    assert.deepEqual(await pending, Uint8Array.of(4));
    await socket.writeFrame(Uint8Array.of(5, 6));
    assert.deepEqual(ws.sent, [Uint8Array.of(5, 6)]);
  } finally { socket.close(); }
  assert.equal(ws.closed, true);
});

test("rejects stale or tampered discovery before any socket creation", async () => {
  for (const patch of [
    { currentOrigin: "https://wrong.example.org" },
    { minSequence: f.endpoint.sequence + 1 },
    { endpoint: { ...f.endpoint, url: "https://wrong.trycloudflare.com" } },
  ]) {
    await assert.rejects(fixture({ ...patch, socketFactory: () => assert.fail("unexpected socket") }));
  }
});

test("closes on text, oversized messages, queue overflow or smaller read bound", async () => {
  for (const invalid of ["text", bytes(MAX_BINARY_FRAME + 1), bytes(0)]) {
    const { socket, ws } = await fixture();
    const pending = socket.readFrame(MAX_BINARY_FRAME);
    ws.message(invalid);
    await assert.rejects(pending);
    assert.equal(ws.closed, true);
  }
  const { socket, ws } = await fixture();
  for (let i = 0; i < 9; i++) ws.message(bytes(1));
  assert.equal(ws.closed, true);
  await assert.rejects(socket.readFrame(1));
  const bounded = await fixture();
  bounded.ws.message(bytes(2));
  await assert.rejects(bounded.socket.readFrame(1));
  assert.equal(bounded.ws.closed, true);
});

test("abort rejects pending reads, no implicit reconnect", async () => {
  const controller = new AbortController();
  const { socket, ws } = await fixture({ signal: controller.signal });
  const pending = socket.readFrame(1);
  controller.abort();
  await assert.rejects(pending);
  await assert.rejects(socket.writeFrame(Uint8Array.of(1)));
  assert.equal(ws.closed, true);
});
