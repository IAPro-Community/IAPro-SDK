// The independently trusted local QR display establishes the initial host pin.
// Never auto-pair from an arbitrary deep link. Show host/scope and require
// explicit user confirmation before creating identity or opening transport.
import { hostIDFromPublicKey, verifyEndpoint, createPeerContext } from "./peer.mjs";

const token = v => typeof v === "string" && /^[A-Za-z0-9_-]{43}$/.test(v) && "AEIMQUYcgkosw048".includes(v[42]);
const scope = v => typeof v === "string" && /^[a-z][a-z0-9_.:-]{0,63}$/.test(v);
const fail = () => new Error("invalid or expired pairing offer");

export async function parsePairingFragment(fragment, expectedOrigin, now) {
  if (typeof expectedOrigin !== "string" || expectedOrigin.length > 261 ||
      !/^https:\/\/[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*\.[a-z](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(expectedOrigin) ||
      new URL(expectedOrigin).origin !== expectedOrigin ||
      typeof fragment !== "string" || expectedOrigin.length + 1 + fragment.length > 1400 ||
      !/^#rc1=[A-Za-z0-9_-]+$/.test(fragment) || !Number.isSafeInteger(now)) throw fail();
  let wire;
  try {
    const encoded = fragment.slice(5);
    const bytes = Uint8Array.from(atob(encoded.replaceAll("-", "+").replaceAll("_", "/")), c => c.charCodeAt(0));
    const canonical = btoa(String.fromCharCode(...bytes)).replaceAll("+", "-").replaceAll("/", "_").replace(/=+$/, "");
    if (encoded !== canonical) throw fail();
    wire = JSON.parse(new TextDecoder("utf-8", {fatal: true}).decode(bytes));
  } catch { throw fail(); }
  if (!Array.isArray(wire) || wire.length !== 11) throw fail();
  const [version, offerID, secret, hostPublicKey, requestedScope, expiresAt, url, sequence, issuedAt, endpointExpiry, signature] = wire;
  if (version !== 1 || !token(offerID) || !token(secret) || offerID === secret || !token(hostPublicKey) ||
      !scope(requestedScope) || !Number.isSafeInteger(expiresAt) || expiresAt <= now ||
      expiresAt - now > 300 || expiresAt > endpointExpiry) throw fail();
  const endpoint = Object.freeze({version: 1, host_id: await hostIDFromPublicKey(hostPublicKey), url,
    sequence, issued_at: issuedAt, expires_at: endpointExpiry, signature});
  await verifyEndpoint(endpoint, hostPublicKey, 0, now);
  return Object.freeze({offerID, secret, hostPublicKey, audience: expectedOrigin, scope: requestedScope, expiresAt, endpoint});
}

// Invoke synchronously at the start of the launcher, before analytics,
// routing, rendering or awaits. Strip even malformed fragments. No fallback
// to query strings, and no persistence of the offer or secret.
export function takePairingFragment(expectedOrigin, location = globalThis.location, history = globalThis.history) {
  if (!location || location.origin !== expectedOrigin || location.pathname !== "/" || location.search) throw fail();
  const fragment = location.hash;
  if (!fragment) return null;
  history.replaceState(null, "", "/");
  return fragment;
}

// A link scanned or pasted inside the launcher. Only the official launcher
// address is accepted; the offer still needs explicit confirmation.
export function pairingFragmentFromLink(text, expectedOrigin) {
  const value = typeof text === "string" ? text.trim() : "";
  const prefix = expectedOrigin + "/#rc1=";
  return value.length <= 1400 && value.startsWith(prefix) ? value.slice(expectedOrigin.length + 1) : null;
}

// Public pre-TLS selector; secret stays in memory until the inner TLS channel.
export async function createPairingSelector(offer, devicePublicKey, clientNonce, minSequence, now) {
  if (!offer || !token(offer.offerID) || !scope(offer.scope) || !Number.isSafeInteger(now) ||
      !Number.isSafeInteger(offer.expiresAt) || offer.expiresAt <= now || offer.expiresAt > offer.endpoint.expires_at) throw fail();
  const context = await createPeerContext(offer.endpoint, offer.hostPublicKey, devicePublicKey,
    offer.audience, "pair", clientNonce, minSequence, now);
  const selector = Object.freeze({...context, scope: offer.scope, offer_id: offer.offerID, device_public_key: devicePublicKey});
  const frame = new TextEncoder().encode(JSON.stringify(selector));
  if (frame.byteLength > 2048) throw fail();
  return Object.freeze({selector, frame});
}
