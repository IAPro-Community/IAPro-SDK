import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { parsePairingFragment, takePairingFragment, createPairingSelector } from "../client/pairing-offer.mjs";
const f = JSON.parse(readFileSync(new URL("../../../remoteconnect/testdata/peer_v1.json", import.meta.url)));
const origin = f.challenge.audience, now = f.endpoint.issued_at;
const wire = [1, "A".repeat(43), "B".repeat(42)+"A", f.host_public, "read", now+300,
  f.endpoint.url, f.endpoint.sequence, now, f.endpoint.expires_at, f.endpoint.signature];
const fragment = value => "#rc1="+Buffer.from(JSON.stringify(value)).toString("base64url");

test("compact offer verifies endpoint; selector never carries secret", async () => {
  const offer = await parsePairingFragment(fragment(wire), origin, now);
  assert.deepEqual(offer.endpoint, f.endpoint);
  const {selector, frame} = await createPairingSelector(offer, f.device_public, f.challenge.client_nonce, 0, now);
  assert.equal(selector.purpose, "pair");
  assert.equal(selector.device_id, f.challenge.device_id);
  assert.equal(selector.offer_id, offer.offerID);
  assert.ok(!new TextDecoder().decode(frame).includes(offer.secret));
  assert.equal(JSON.parse(new TextDecoder().decode(frame)).device_public_key, f.device_public);
});

test("rejects tampering, expiry, invalid origin and malformed payload", async () => {
  for (const [index, value] of [[0, 2], [2, wire[1]], [4, "read\nfull"], [5, now+301], [6, "https://evil.example"], [7, 8], [10, wire[2]]]) {
    const copy = [...wire]; copy[index] = value;
    await assert.rejects(parsePairingFragment(fragment(copy), origin, now));
  }
  await assert.rejects(parsePairingFragment(fragment(wire), origin, now+300));
  await assert.rejects(parsePairingFragment(fragment(wire), "http://connect.example.org", now));
  await assert.rejects(parsePairingFragment("#rc1=bad=", origin, now));
});

test("take fragment clears history before returning even malformed data", () => {
  const calls = [];
  const location = {origin, pathname: "/", search: "", hash: "#malformed"};
  assert.equal(takePairingFragment(origin, location, {replaceState: (...args)=>calls.push(args)}), "#malformed");
  assert.deepEqual(calls, [[null, "", "/"]]);
  assert.throws(()=>takePairingFragment(origin, {...location, search:"?secret=fixture"}, {}));
});
