// SPDX-License-Identifier: MIT
// Same-origin discovery only. Never fetch the discovered Quick Tunnel here.
const MAX_BODY = 2048;
const outcome = status => Object.freeze({ status });
function canonicalToken(value) {
  if (typeof value !== "string" || !/^[A-Za-z0-9_-]{43}$/.test(value)) return false;
  // 32 bytes have two unused low bits in the final base64url character.
  return "AEIMQUYcgkosw048".includes(value[42]);
}

async function boundedJSON(response) {
  const media = response.headers.get("Content-Type")?.split(";")[0].trim().toLowerCase();
  if (media !== "application/json" || !response.body) throw Error("invalid discovery response");
  const reader = response.body.getReader();
  const bytes = new Uint8Array(MAX_BODY);
  let size = 0;
  try {
    while (true) {
      const { value, done } = await reader.read();
      if (done) break;
      if (size + value.byteLength > MAX_BODY) throw Error("oversized discovery response");
      bytes.set(value, size);
      size += value.byteLength;
    }
    return JSON.parse(new TextDecoder("utf-8", { fatal: true }).decode(bytes.subarray(0, size)));
  } finally {
    try { await reader.cancel(); } catch { /* no raw response diagnostics */ }
    reader.releaseLock();
  }
}

// expectedOrigin must come from trusted deployment configuration; currentOrigin
// is injectable for conformance tests. The identity store is a trusted port,
// normally RemoteIdentityStore. Its acceptance verifies the pinned signature
// and persists the sequence floor atomically before returning a record.
export function createDiscoveryClient({ expectedOrigin, identityStore, request = globalThis.fetch, currentOrigin = globalThis.location?.origin, now = () => Math.floor(Date.now() / 1000) }) {
  const origin = new URL(expectedOrigin);
  if (origin.protocol !== "https:" || origin.origin !== expectedOrigin || currentOrigin !== expectedOrigin ||
      typeof request !== "function" || typeof now !== "function" ||
      typeof identityStore?.load !== "function" || typeof identityStore?.acceptEndpoint !== "function") throw Error("invalid discovery configuration");

  async function resolve(pinnedHostPublicKey, readerToken, signal) {
    if (signal?.aborted) return outcome("CANCELED");
    if (!canonicalToken(pinnedHostPublicKey) || !canonicalToken(readerToken)) return outcome("SECURITY_ERROR");
    let row;
    try {
      row = await identityStore.load(pinnedHostPublicKey);
      if (signal?.aborted) return outcome("CANCELED");
      if (!row) return outcome("IDENTITY_LOST");
      if (!canonicalToken(row.host_id) || row.host_public_key !== pinnedHostPublicKey) return outcome("SECURITY_ERROR");
    } catch {
      return outcome(signal?.aborted ? "CANCELED" : "SECURITY_ERROR");
    }
    let response;
    try {
      response = await request(expectedOrigin + "/v1/presence/" + row.host_id, {
        method: "GET",
        headers: { Authorization: "Bearer " + readerToken, Accept: "application/json" },
        mode: "same-origin", credentials: "omit", redirect: "error",
        cache: "no-store", referrerPolicy: "no-referrer", signal,
      });
    } catch {
      // Fetch can reject for redirect, TLS, policy or network errors. Do not
      // classify such ambiguity as an authenticated transient response.
      return outcome(signal?.aborted ? "CANCELED" : "FAILED");
    }
    try {
      if (signal?.aborted) return outcome("CANCELED");
      if (response.redirected || response.type === "opaque" || response.type === "opaqueredirect" ||
          response.url !== expectedOrigin + "/v1/presence/" + row.host_id) return outcome("SECURITY_ERROR");
      // Only the new authenticated presence lookup distinguishes offline.
      // Unknown or revoked grants stay indistinguishable.
      if (response.status === 204) return outcome("OFFLINE");
      if (response.status === 404) return outcome("NOT_DISCOVERABLE");
      if (response.status === 401) return outcome("UNAUTHORIZED");
      if (response.status === 429) return outcome("RATE_LIMITED");
      if (response.status === 503) return outcome("UNAVAILABLE");
      if (response.status !== 200) return outcome("SECURITY_ERROR");
      const record = await boundedJSON(response);
      if (signal?.aborted) return outcome("CANCELED");
      const endpoint = await identityStore.acceptEndpoint(pinnedHostPublicKey, record, now());
      if (signal?.aborted) return outcome("CANCELED");
      return Object.freeze({ status: "DISCOVERED", endpoint });
    } catch {
      return outcome(signal?.aborted ? "CANCELED" : "SECURITY_ERROR");
    } finally {
      try { await response?.body?.cancel(); } catch { /* discard response only */ }
    }
  }
  // Normal launcher path: keep the raw reader credential inside the store
  // callback and same-origin client. No automatic activation or recovery.
  async function resolveStored(pinnedHostPublicKey, signal) {
    if (signal?.aborted) return outcome("CANCELED");
    if (typeof identityStore.withDiscoveryCredential !== "function") return outcome("SECURITY_ERROR");
    try {
      return await identityStore.withDiscoveryCredential(pinnedHostPublicKey,
        (reader) => resolve(pinnedHostPublicKey, reader, signal));
    } catch {
      return outcome(signal?.aborted ? "CANCELED" : "SECURITY_ERROR");
    }
  }
  return Object.freeze({ resolve, resolveStored });
}
