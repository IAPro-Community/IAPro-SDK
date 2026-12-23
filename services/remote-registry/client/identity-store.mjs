// Persistent browser identity for the stable launcher origin.
// Never stores bearer session tokens, private key bytes or arbitrary URLs.
// Discovery-only credentials are sealed independently under nonextractable keys.
import { generateDeviceKey, hostIDFromPublicKey, verifyStoredDeviceKey, verifyEndpoint } from "./peer.mjs";

import { createDiscoveryEnvelope, openDiscoveryEnvelope, validDiscoveryEnvelope } from "./discovery-credential.mjs";

const DB_NAME = "iapro-remote-connect-v1";
const STORE = "identities";

function fail() {
  return new Error("remote identity storage unavailable or inconsistent");
}

function requestResult(request) {
  return new Promise((resolve, reject) => {
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(fail());
  });
}

function completion(tx) {
  return new Promise((resolve, reject) => {
    tx.oncomplete = () => resolve();
    tx.onabort = tx.onerror = () => reject(fail());
  });
}

function readWrite(db) {
  const tx = db.transaction(STORE, "readwrite", { durability: "strict" });
  // Do not silently downgrade the durable replay floor on older platforms.
  if (tx.durability !== "strict") {
    tx.abort();
    throw fail();
  }
  return tx;
}

function assertRecord(row, hostID, hostPublicKey) {
  if (!row || row.version !== 1 || row.host_id !== hostID || row.host_public_key !== hostPublicKey ||
      typeof row.device_public_key !== "string" ||
      !Number.isSafeInteger(row.sequence) || row.sequence < 0 ||
      (row.sequence === 0 ? row.endpoint_signature !== null :
        typeof row.endpoint_signature !== "string" || !/^[A-Za-z0-9_-]{86}$/.test(row.endpoint_signature)) ||
      (row.discovery !== undefined && !validDiscoveryEnvelope(row.discovery)) ||
      row.private_key?.extractable !== false || row.private_key.type !== "private" ||
      row.private_key.algorithm?.name !== "Ed25519") throw fail();
}

export class RemoteIdentityStore {
  #db;
  #closed = false;
  constructor(db) {
    this.#db = db;
    db.onversionchange = () => this.close();
  }
  close() {
    this.#closed = true;
    this.#db.close();
  }
  #transaction(write) {
    if (this.#closed) throw fail();
    return write ? readWrite(this.#db) : this.#db.transaction(STORE, "readonly");
  }
  async #read(hostID) {
    const tx = this.#transaction(false);
    const done = completion(tx);
    try {
      const row = await requestResult(tx.objectStore(STORE).get(hostID));
      await done;
      return row;
    } catch {
      await done.catch(() => {});
      throw fail();
    }
  }

  // Only the explicit owner-confirmed enrollment controller may call this.
  // The key is a candidate identity, not a device grant. Existing identities
  // are never overwritten, including after an ambiguous create failure.
  async create(pinnedHostPublicKey) {
    const hostID = await hostIDFromPublicKey(pinnedHostPublicKey);
    const device = await generateDeviceKey();
    const row = {
      version: 1, host_id: hostID, host_public_key: pinnedHostPublicKey,
      device_public_key: device.publicKey, private_key: device.privateKey,
      sequence: 0, endpoint_signature: null,
    };
    const tx = this.#transaction(true);
    const done = completion(tx);
    try {
      const store = tx.objectStore(STORE);
      if (await requestResult(store.count()) >= 256) throw fail();
      await requestResult(store.add(row));
      await done;
    } catch {
      try { tx.abort(); } catch { /* already finished */ }
      await done.catch(() => {});
      throw fail();
    }
    return this.load(pinnedHostPublicKey);
  }

  // Absence is distinct from failure; never create a replacement on load.
  async load(pinnedHostPublicKey) {
    const hostID = await hostIDFromPublicKey(pinnedHostPublicKey);
    const row = await this.#read(hostID);
    if (row === undefined) return null;
    assertRecord(row, hostID, pinnedHostPublicKey);
    await verifyStoredDeviceKey(row.private_key, row.device_public_key);
    // Do not expose the discovery credential envelope in general identity DTOs.
    const { discovery: _discovery, ...identity } = row;
    return Object.freeze(identity);
  }

  // Local-only machine index. Never enumerate the registry or expose a key,
  // reader token, ciphertext or endpoint URL in presentation DTOs.
  async listMachines() {
    const tx = this.#transaction(false);
    const done = completion(tx);
    let rows;
    try {
      rows = await requestResult(tx.objectStore(STORE).getAll(undefined, 257));
      await done;
    } catch {
      await done.catch(() => {});
      throw fail();
    }
    if (rows.length > 256) throw fail();
    const machines = [];
    for (const row of rows) {
      const hostID = await hostIDFromPublicKey(row.host_public_key);
      assertRecord(row, hostID, row.host_public_key);
      // The public host pin is not returned to UI. Resolve it separately
      // through the trusted store when a user selects an opaque host ID.
      machines.push(Object.freeze({
        id: hostID,
        enrollment: row.discovery?.state === "LOCAL_APPROVED" ? "LOCAL_APPROVED" : "PENDING",
      }));
    }
    return Object.freeze(machines);
  }

  async resolveHostPin(hostID) {
    if (typeof hostID !== "string" || !/^[A-Za-z0-9_-]{43}$/.test(hostID)) throw fail();
    const row = await this.#read(hostID);
    if (!row) return null;
    if (await hostIDFromPublicKey(row.host_public_key) !== hostID) throw fail();
    assertRecord(row, hostID, row.host_public_key);
    if (row.discovery?.state !== "LOCAL_APPROVED") return null;
    return row.host_public_key;
  }

  // Explicit user action only: a rejected, expired or revoked pairing leaves
  // an identity that can never be admitted again. Removing it here does not
  // revoke anything on the host.
  async forget(hostID) {
    if (typeof hostID !== "string" || !/^[A-Za-z0-9_-]{43}$/.test(hostID)) throw fail();
    const tx = this.#transaction(true);
    const done = completion(tx);
    try {
      await requestResult(tx.objectStore(STORE).delete(hostID));
      await done;
    } catch {
      try { tx.abort(); } catch { /* already finished */ }
      await done.catch(() => {});
      throw fail();
    }
  }

  // Explicit pairing only. Persist the candidate reader token BEFORE sending
  // its hash to the host. Concurrent tabs cannot replace an existing token.
  // A lost pairing acknowledgement requires explicit reconciliation.
  async prepareDiscovery(pinnedHostPublicKey, scope) {
    const known = await this.load(pinnedHostPublicKey);
    if (!known) throw fail();
    const envelope = await createDiscoveryEnvelope(known.host_id, known.device_public_key, scope);
    const tx = this.#transaction(true);
    const done = completion(tx);
    try {
      const store = tx.objectStore(STORE);
      const current = await requestResult(store.get(known.host_id));
      assertRecord(current, known.host_id, pinnedHostPublicKey);
      if (current.device_public_key !== known.device_public_key || current.discovery !== undefined) throw fail();
      await requestResult(store.put({ ...current, discovery: envelope }));
      await done;
      return Object.freeze({ readerHash: envelope.hash, scope: envelope.scope });
    } catch {
      try { tx.abort(); } catch { /* already finished */ }
      await done.catch(() => {});
      throw fail();
    }
  }

  // Trusted pairing controller only, after authenticated local approval ack.
  // The ack is not proof of registry synchronization or session admission.
  async confirmDiscoveryApproval(pinnedHostPublicKey, readerHash, scope) {
    const known = await this.load(pinnedHostPublicKey);
    if (!known) throw fail();
    const tx = this.#transaction(true);
    const done = completion(tx);
    try {
      const store = tx.objectStore(STORE);
      const current = await requestResult(store.get(known.host_id));
      assertRecord(current, known.host_id, pinnedHostPublicKey);
      if (current.device_public_key !== known.device_public_key ||
          !current.discovery || current.discovery.hash !== readerHash || current.discovery.scope !== scope) throw fail();
      if (current.discovery.state !== "LOCAL_APPROVED") {
        await requestResult(store.put({ ...current, discovery: { ...current.discovery, state: "LOCAL_APPROVED" } }));
      }
      await done;
    } catch {
      try { tx.abort(); } catch { /* already finished */ }
      await done.catch(() => {});
      throw fail();
    }
  }

  // No raw token in the public result or React state. The callback must be
  // the trusted same-origin discovery client, not a generic fetch adapter.
  // A copied JS string cannot be reliably zeroized; never log or retain it.
  async withDiscoveryCredential(pinnedHostPublicKey, use) {
    if (typeof use !== "function") throw fail();
    const known = await this.load(pinnedHostPublicKey);
    if (!known) throw fail();
    const current = await this.#read(known.host_id);
    assertRecord(current, known.host_id, pinnedHostPublicKey);
    if (current.device_public_key !== known.device_public_key) throw fail();
    const reader = await openDiscoveryEnvelope(current.discovery, known.host_id, known.device_public_key);
    return use(reader, current.discovery.scope);
  }

  // Verify outside the write transaction; then compare the current record in
  // a serialized read/write transaction across tabs. Same sequence may only
  // repeat the same signed record. Commit before returning accepted metadata.
  async acceptEndpoint(pinnedHostPublicKey, endpoint, now) {
    const record = Object.freeze({ ...endpoint });
    const known = await this.load(pinnedHostPublicKey);
    if (!known) throw fail();
    await verifyEndpoint(record, pinnedHostPublicKey, known.sequence, now);
    const tx = this.#transaction(true);
    const done = completion(tx);
    try {
      const store = tx.objectStore(STORE);
      const current = await requestResult(store.get(known.host_id));
      assertRecord(current, known.host_id, pinnedHostPublicKey);
      if (current.device_public_key !== known.device_public_key ||
          record.sequence < current.sequence ||
          (record.sequence === current.sequence && record.signature !== current.endpoint_signature)) throw fail();
      if (record.sequence > current.sequence) {
        await requestResult(store.put({ ...current, sequence: record.sequence, endpoint_signature: record.signature }));
      }
      await done;
      return record;
    } catch {
      try { tx.abort(); } catch { /* already finished */ }
      await done.catch(() => {});
      throw fail();
    }
  }
}

// Restrict access to the configured stable origin and secure browser context.
// There is no memory or plaintext fallback, and no automatic database reset.
export async function openRemoteIdentityStore(expectedOrigin) {
  if (!globalThis.isSecureContext || !globalThis.indexedDB ||
      typeof expectedOrigin !== "string" || !expectedOrigin.startsWith("https://") ||
      globalThis.location?.origin !== expectedOrigin) throw fail();
  return new Promise((resolve, reject) => {
    const request = indexedDB.open(DB_NAME, 1);
    let failed = false;
    request.onupgradeneeded = event => {
      if (event.oldVersion !== 0) {
        request.transaction.abort();
        return;
      }
      request.result.createObjectStore(STORE, { keyPath: "host_id" });
    };
    request.onblocked = request.onerror = () => {
      failed = true;
      reject(fail());
    };
    request.onsuccess = () => {
      if (failed) request.result.close();
      else resolve(new RemoteIdentityStore(request.result));
    };
  });
}
