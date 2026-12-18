import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createResumeSelector } from "../client/resume-selector.mjs";

const f = JSON.parse(readFileSync(new URL("../../../remoteconnect/testdata/peer_v1.json", import.meta.url)));
const input = {
  endpoint: f.endpoint, pinnedHostKey: f.host_public, devicePublicKey: f.device_public,
  audience: f.challenge.audience, clientNonce: f.challenge.client_nonce,
  scope: "read", minSequence: f.endpoint.sequence, now: f.endpoint.issued_at,
};

test("resume selector has exact wire fields and no credentials", async () => {
  const { selector, frame } = await createResumeSelector({ ...input, token: "synthetic-secret" });
  assert.deepEqual(JSON.parse(new TextDecoder().decode(frame)), selector);
  assert.deepEqual(Object.keys(selector).sort(), ["audience", "host_id", "device_id", "url", "sequence", "purpose", "client_nonce", "scope"].sort());
  assert.equal(selector.device_id, f.challenge.device_id);
  assert.equal(selector.purpose, "resume");
  assert.equal(selector.scope, "read");
  assert.doesNotMatch(new TextDecoder().decode(frame), /synthetic-secret/);
  assert.ok(frame.byteLength <= 2048);
});

test("rejects invalid scope and stale or modified signed endpoints", async () => {
  await assert.rejects(createResumeSelector({ ...input, scope: "read\nfull" }));
  await assert.rejects(createResumeSelector({ ...input, minSequence: f.endpoint.sequence + 1 }));
  await assert.rejects(createResumeSelector({ ...input, endpoint: { ...f.endpoint, sequence: 8 } }));
});
