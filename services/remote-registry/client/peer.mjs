// Stable-origin client primitives. This module never fetches or follows a URL,
// creates a bearer session, or stores a discovery credential.
const encoder = new TextEncoder();
const quickURL = /^https:\/\/[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.trycloudflare\.com$/;
const audienceURL = /^https:\/\/[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*\.[a-z](?:[a-z0-9-]{0,61}[a-z0-9])?$/;
const contextKeys = ["audience", "host_id", "device_id", "url", "sequence", "purpose", "client_nonce"];
const endpointKeys = ["version", "host_id", "url", "sequence", "issued_at", "expires_at", "signature"];
const challengeKeys = ["version", ...contextKeys, "host_nonce", "issued_at", "expires_at", "signature"];

function encode(bytes) {
  return btoa(String.fromCharCode(...new Uint8Array(bytes))).replaceAll("+", "-").replaceAll("/", "_").replace(/=+$/, "");
}

function decode(value, size) {
  if (typeof value !== "string" || value.length !== Math.ceil(size * 8 / 6) || !/^[A-Za-z0-9_-]+$/.test(value)) throw new Error("invalid peer encoding");
  const bytes = Uint8Array.from(atob(value.replaceAll("-", "+").replaceAll("_", "/")), c => c.charCodeAt(0));
  if (bytes.length !== size || encode(bytes) !== value) throw new Error("invalid peer encoding");
  return bytes;
}

function exact(value, keys) {
  return value !== null && typeof value === "object" && !Array.isArray(value) &&
    Object.keys(value).length === keys.length && keys.every(k => Object.hasOwn(value, k));
}

function checkLifetime(record, now, ttl) {
  return Number.isSafeInteger(now) && Number.isSafeInteger(record.issued_at) &&
    Number.isSafeInteger(record.expires_at) && record.issued_at > 0 &&
    record.issued_at <= now + 30 && record.issued_at >= now - ttl &&
    record.expires_at > now && record.expires_at > record.issued_at &&
    record.expires_at - record.issued_at <= ttl;
}

function canonicalOrigin(value, expression) {
  return typeof value === "string" && value.length <= 261 && expression.test(value) && new URL(value).origin === value;
}

async function digest(bytes) {
  return encode(await crypto.subtle.digest("SHA-256", bytes));
}

async function verify(key, signature, bytes) {
  const imported = await crypto.subtle.importKey("raw", decode(key, 32), "Ed25519", false, ["verify"]);
  return crypto.subtle.verify("Ed25519", imported, decode(signature, 64), bytes);
}

export function newPeerNonce() {
  return encode(crypto.getRandomValues(new Uint8Array(32)));
}

// Private key is not exportable; store its CryptoKey via structured cloning
// in origin-scoped IndexedDB. Never serialize seed/JWK or fall back to plaintext.
export async function generateDeviceKey() {
  const keyPair = await crypto.subtle.generateKey("Ed25519", false, ["sign", "verify"]);
  if (keyPair.privateKey.extractable) throw new Error("unsafe device key");
  return {privateKey: keyPair.privateKey, publicKey: encode(await crypto.subtle.exportKey("raw", keyPair.publicKey))};
}

export async function deviceID(hostID, devicePublicKey) {
  decode(hostID, 32);
  const key = decode(devicePublicKey, 32);
  const prefix = encoder.encode("iapro.remoteconnect.device-id.v1\n" + hostID + "\n");
  const input = new Uint8Array(prefix.length + key.length);
  input.set(prefix);
  input.set(key, prefix.length);
  return digest(input);
}

export async function verifyEndpoint(input, pinnedHostKey, minSequence, now) {
  const record = Object.freeze({...input});
  if (!exact(record, endpointKeys) || record.version !== 1 ||
    record.host_id !== await digest(decode(pinnedHostKey, 32)) ||
    !canonicalOrigin(record.url, quickURL) || !Number.isSafeInteger(record.sequence) ||
    record.sequence <= 0 || !Number.isSafeInteger(minSequence) || minSequence < 0 ||
    record.sequence < minSequence || !checkLifetime(record, now, 1200)) throw new Error("invalid endpoint");
  const message = encoder.encode(["iapro.remoteconnect.endpoint.v1", record.host_id, record.url,
    record.sequence, record.issued_at, record.expires_at, ""].join("\n"));
  if (!await verify(pinnedHostKey, record.signature, message)) throw new Error("invalid endpoint signature");
}

// Copy and freeze the independently verified context before any network call.
// The caller persists the accepted sequence high-water mark separately.
export async function createPeerContext(record, pinnedHostKey, devicePublicKey, audience, purpose, nonce, minSequence, now) {
  const endpoint = Object.freeze({...record});
  await verifyEndpoint(endpoint, pinnedHostKey, minSequence, now);
  if (pinnedHostKey === devicePublicKey || !canonicalOrigin(audience, audienceURL) ||
    !["pair", "resume"].includes(purpose)) throw new Error("invalid peer context");
  decode(nonce, 32);
  return Object.freeze({audience, host_id: endpoint.host_id,
    device_id: await deviceID(endpoint.host_id, devicePublicKey), url: endpoint.url,
    sequence: endpoint.sequence, purpose, client_nonce: nonce});
}

function transcript(c, domain) {
  return ["iapro.remoteconnect." + domain + ".v1", c.audience, c.host_id,
    c.device_id, c.url, c.sequence, c.purpose, c.client_nonce, c.host_nonce,
    c.issued_at, c.expires_at, ""].join("\n");
}

// The expected context MUST come from createPeerContext, not from a peer.
// This proves possession over the transcript, not channel binding against a relay.
export async function signDeviceProof(challenge, expected, pinnedHostKey, devicePublicKey, privateKey, now) {
  const c = Object.freeze({...challenge});
  const ctx = Object.freeze({...expected});
  if (!exact(c, challengeKeys) || !exact(ctx, contextKeys) ||
    !contextKeys.every(k => c[k] === ctx[k]) || c.version !== 1 ||
    c.host_id !== await digest(decode(pinnedHostKey, 32)) ||
    c.device_id !== await deviceID(c.host_id, devicePublicKey) ||
    pinnedHostKey === devicePublicKey || !canonicalOrigin(c.audience, audienceURL) ||
    !canonicalOrigin(c.url, quickURL) || !Number.isSafeInteger(c.sequence) || c.sequence <= 0 ||
    !["pair", "resume"].includes(c.purpose) || !checkLifetime(c, now, 60)) throw new Error("invalid host challenge");
  decode(c.client_nonce, 32);
  decode(c.host_nonce, 32);
  if (!await verify(pinnedHostKey, c.signature, encoder.encode(transcript(c, "host-challenge")))) throw new Error("invalid host signature");
  if (privateKey?.type !== "private" || privateKey.extractable || privateKey.algorithm?.name !== "Ed25519") throw new Error("invalid device key");
  const message = encoder.encode(transcript(c, "device-proof") + c.signature + "\n");
  const signature = encode(await crypto.subtle.sign("Ed25519", privateKey, message));
  if (!await verify(devicePublicKey, signature, message)) throw new Error("device key mismatch");
  return Object.freeze({host_nonce: c.host_nonce, signature});
}

// Derive the persistent host identifier from an independently trusted public key.
export async function hostIDFromPublicKey(publicKey) {
  return digest(decode(publicKey, 32));
}

// Verify a stored non-extractable private CryptoKey against its public key.
// Domain separation prevents a storage check from becoming a protocol proof.
export async function verifyStoredDeviceKey(privateKey, publicKey) {
  if (privateKey?.type !== "private" || privateKey.extractable || privateKey.algorithm?.name !== "Ed25519") throw new Error("invalid stored key");
  const message = encoder.encode("iapro.remoteconnect.storage-check.v1\n" + newPeerNonce() + "\n");
  const signature = encode(await crypto.subtle.sign("Ed25519", privateKey, message));
  if (!await verify(publicKey, signature, message)) throw new Error("stored key mismatch");
}
