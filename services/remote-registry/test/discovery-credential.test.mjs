import { test } from "node:test";
import assert from "node:assert/strict";
import { createDiscoveryEnvelope, openDiscoveryEnvelope, validDiscoveryEnvelope } from "../client/discovery-credential.mjs";
const host = "A".repeat(43), device = "B".repeat(42) + "A";

test("credential is encrypted and inaccessible while pending", async () => {
  const value = await createDiscoveryEnvelope(host, device, "read");
  assert.equal(validDiscoveryEnvelope(value), true);
  assert.equal(value.key.extractable, false);
  await assert.rejects(crypto.subtle.exportKey("raw", value.key));
  await assert.rejects(openDiscoveryEnvelope(value, host, device));
  const approved = structuredClone({...value, state: "LOCAL_APPROVED"});
  const reader = await openDiscoveryEnvelope(approved, host, device);
  assert.equal(reader.length, 43);
  assert.notEqual(reader, value.hash);
  assert.doesNotMatch(JSON.stringify(value), new RegExp(reader));
  assert.equal(await openDiscoveryEnvelope(approved, host, device), reader);
});

test("envelope rejects wrong identity, scope and tampering", async () => {
  const value = {...await createDiscoveryEnvelope(host, device, "read"), state: "LOCAL_APPROVED"};
  await assert.rejects(openDiscoveryEnvelope(value, device, host));
  await assert.rejects(openDiscoveryEnvelope({...value, scope: "full"}, host, device));
  await assert.rejects(openDiscoveryEnvelope({...value, hash: host}, host, device));
  const altered = value.ciphertext.slice(0);
  new Uint8Array(altered)[0] ^= 1;
  await assert.rejects(openDiscoveryEnvelope({...value, ciphertext: altered}, host, device));
});
