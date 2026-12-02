// Discovery-only credential envelope. Encryption protects against accidental
// plaintext serialization, not malicious scripts or compromise of the origin.
// The nonextractable AES key is persisted by IndexedDB structured cloning.
const encoder = new TextEncoder();
const encode = bytes => btoa(String.fromCharCode(...new Uint8Array(bytes))).replaceAll("+", "-").replaceAll("/", "_").replace(/=+$/, "");
const token = value => typeof value === "string" && /^[A-Za-z0-9_-]{43}$/.test(value) && "AEIMQUYcgkosw048".includes(value[42]);
const fail = () => new Error("invalid discovery credential");
function context(hostID, deviceKey, scope) {
  if (!token(hostID) || !token(deviceKey) || typeof scope !== "string" || !/^[a-z][a-z0-9_.:-]{0,63}$/.test(scope)) throw fail();
  return encoder.encode(["iapro.remoteconnect.discovery-storage.v1", hostID, deviceKey, scope, ""].join("\n"));
}
export function validDiscoveryEnvelope(value) {
  return value?.version === 1 && ["PENDING", "LOCAL_APPROVED"].includes(value.state) &&
    token(value.hash) && typeof value.scope === "string" && /^[a-z][a-z0-9_.:-]{0,63}$/.test(value.scope) &&
    value.key?.type === "secret" && value.key.extractable === false && value.key.algorithm?.name === "AES-GCM" &&
    value.key.algorithm?.length === 256 && value.iv instanceof Uint8Array && value.iv.length === 12 &&
    value.ciphertext instanceof ArrayBuffer && value.ciphertext.byteLength === 48;
}
export async function createDiscoveryEnvelope(hostID, deviceKey, scope) {
  const aad = context(hostID, deviceKey, scope);
  const raw = crypto.getRandomValues(new Uint8Array(32));
  try {
    const key = await crypto.subtle.generateKey({name: "AES-GCM", length: 256}, false, ["encrypt", "decrypt"]);
    const iv = crypto.getRandomValues(new Uint8Array(12));
    const ciphertext = await crypto.subtle.encrypt({name: "AES-GCM", iv, additionalData: aad}, key, raw);
    const hash = encode(await crypto.subtle.digest("SHA-256", raw));
    return {version: 1, state: "PENDING", scope, hash, key, iv, ciphertext};
  } finally { raw.fill(0); }
}
export async function openDiscoveryEnvelope(value, hostID, deviceKey) {
  if (!validDiscoveryEnvelope(value) || value.state !== "LOCAL_APPROVED") throw fail();
  const aad = context(hostID, deviceKey, value.scope);
  const raw = new Uint8Array(await crypto.subtle.decrypt({name: "AES-GCM", iv: value.iv, additionalData: aad}, value.key, value.ciphertext));
  try {
    if (raw.length !== 32 || encode(await crypto.subtle.digest("SHA-256", raw)) !== value.hash) throw fail();
    return encode(raw);
  } finally { raw.fill(0); }
}
