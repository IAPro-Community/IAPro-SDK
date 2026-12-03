import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {test} from "node:test";
import {createPeerContext, signDeviceProof, generateDeviceKey, newPeerNonce, hostIDFromPublicKey, verifyStoredDeviceKey} from "../client/peer.mjs";

// Public deterministic test-only keys. Never use this fixture for enrollment.
const f = JSON.parse(readFileSync(new URL("../../../remoteconnect/testdata/peer_v1.json", import.meta.url), "utf8"));
const now = f.challenge.issued_at;

async function fixtureKey() {
  const pkcs8 = Buffer.concat([Buffer.from("302e020100300506032b657004220420", "hex"), Buffer.from(f.device_seed, "base64url")]);
  return crypto.subtle.importKey("pkcs8", pkcs8, "Ed25519", false, ["sign"]);
}

test("Go-compatible endpoint and peer challenge fixture", async () => {
  const ctx = await createPeerContext(f.endpoint, f.host_public, f.device_public, f.challenge.audience,
    "resume", f.challenge.client_nonce, 7, now);
  const key = await fixtureKey();
  assert.equal(key.extractable, false);
  assert.deepEqual(await signDeviceProof(f.challenge, ctx, f.host_public, f.device_public, key, now), f.proof);
  await assert.rejects(createPeerContext(f.endpoint, f.host_public, f.device_public, f.challenge.audience,
    "resume", f.challenge.client_nonce, 8, now));
  for (const patch of [{sequence: 8}, {purpose: "pair"}, {host_nonce: newPeerNonce()}, {signature: f.proof.signature},
    {audience: "https://other.example.org"}, {url: "https://other.trycloudflare.com"}, {extra: true}]) {
    await assert.rejects(signDeviceProof({...f.challenge, ...patch}, ctx, f.host_public, f.device_public, key, now));
  }
  await assert.rejects(signDeviceProof(f.challenge, ctx, f.host_public, f.device_public, key, now + 60));
  const other = await generateDeviceKey();
  await assert.rejects(signDeviceProof(f.challenge, ctx, f.host_public, f.device_public, other.privateKey, now));
});

test("device keys are non-exportable and structured-cloneable", async () => {
  const device = await generateDeviceKey();
  assert.equal(device.privateKey.extractable, false);
  assert.equal(device.publicKey.length, 43);
  await assert.rejects(crypto.subtle.exportKey("pkcs8", device.privateKey));
  const copy = structuredClone(device.privateKey);
  assert.equal(copy.extractable, false);
  assert.notEqual(newPeerNonce(), newPeerNonce());
});


test("stored identity key consistency and unsupported storage fail closed", async () => {
  const {openRemoteIdentityStore} = await import("../client/identity-store.mjs");
  assert.equal(await hostIDFromPublicKey(f.host_public), f.endpoint.host_id);
  const first = await generateDeviceKey();
  const second = await generateDeviceKey();
  await verifyStoredDeviceKey(first.privateKey, first.publicKey);
  await assert.rejects(verifyStoredDeviceKey(first.privateKey, second.publicKey));
  await assert.rejects(openRemoteIdentityStore("https://connect.example.org"));
});
