// SPDX-License-Identifier: MIT
import { createPeerContext } from "./peer.mjs";

// A resume selector contains public routing metadata only. It never carries
// a discovery credential, session token, pairing secret or private key.
// The caller must send it as the first binary WebSocket message, before
// starting the inner TLS stream, using the SAME verified endpoint and context.
export async function createResumeSelector({
  endpoint, pinnedHostKey, devicePublicKey, audience, clientNonce,
  scope, minSequence, now,
}) {
  if (typeof scope !== "string" || !/^[a-z][a-z0-9_.:-]{0,63}$/.test(scope)) {
    throw new Error("invalid remote scope");
  }
  const context = await createPeerContext(
    endpoint, pinnedHostKey, devicePublicKey, audience, "resume", clientNonce, minSequence, now,
  );
  const selector = Object.freeze({ ...context, scope });
  const frame = new TextEncoder().encode(JSON.stringify(selector));
  if (frame.byteLength > 2048) throw new Error("invalid resume selector");
  return Object.freeze({ selector, frame });
}
