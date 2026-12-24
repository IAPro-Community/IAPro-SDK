// SDK-only orchestration for a single trusted launcher runtime. ADMITTED
// is transport admission, not a complete product session. Operations must
// be explicitly registered and authorized by the product host.
import { newPeerNonce, verifyEndpoint } from "./peer.mjs";
const token = value => typeof value === "string" && /^[A-Za-z0-9_-]{43}$/.test(value) && "AEIMQUYcgkosw048".includes(value[42]);
import { createPairingSelector } from "./pairing-offer.mjs";
import { createResumeSelector } from "./resume-selector.mjs";
import { openBinaryWebSocket } from "./binary-socket.mjs";

export function createBrowserPeerClient({ origin, store, discovery, runtime, loadRuntime,
  openSocket = openBinaryWebSocket, now = () => Math.floor(Date.now() / 1000) }) {
  if (typeof origin !== "string" || !origin.startsWith("https://") ||
      new URL(origin).origin !== origin || !store || !discovery ||
      (typeof loadRuntime !== "function" && !validRuntime(runtime))) throw Error("invalid launcher configuration");
  function validRuntime(value) { return ["start","close","active"].every(name => typeof value?.[name] === "function"); }
  let runtimePromise;
  let current;
  const result = status => Object.freeze({status});

  function begin(signal) {
    if (current || signal?.aborted) return null;
    const abort = new AbortController();
    const op = {id: newPeerNonce(), abort, signal, socket: undefined, admitted: false};
    op.cancel = () => {
      abort.abort();
      try { runtime?.close(op.id); } catch { /* sanitized */ }
      op.socket?.close();
    };
    current = op;
    signal?.addEventListener("abort", op.cancel, {once: true});
    if (signal?.aborted) op.cancel();
    return op;
  }
  function finish(op) {
    op.cancel();
    op.signal?.removeEventListener("abort", op.cancel);
    if (current === op) current = undefined;
  }
  async function start(op, endpoint, row, selector, extra = {}) {
    if (op.abort.signal.aborted) throw Error("canceled");
    // Load only after a verified endpoint exists, and BEFORE opening the
    // socket so a slow download cannot exhaust the server selector timeout.
    if (!validRuntime(runtime)) runtime = await (runtimePromise ??= Promise.resolve().then(loadRuntime));
    if (!validRuntime(runtime) || op.abort.signal.aborted) throw Error("runtime unavailable");
    op.socket = await openSocket({endpoint, pinnedHostKey: row.host_public_key,
      minSequence: row.sequence, expectedOrigin: origin, signal: op.abort.signal, now});
    if (op.abort.signal.aborted) throw Error("canceled");
    // The WASM runtime sends the canonical public selector itself, then TLS.
    return runtime.start({id: op.id, socket: op.socket, privateKey: row.private_key,
      hostPublicKey: row.host_public_key, devicePublicKey: row.device_public_key,
      endpointJSON: JSON.stringify(endpoint), selectorJSON: JSON.stringify(selector),
      minSequence: String(row.sequence), ...extra});
  }

  // Caller must render the trusted local QR scope/identity and require an
  // explicit user gesture. Never retry pairing or overwrite a pending key.
  async function pair(offer, { confirmed = false, signal, onCode } = {}) {
    if (confirmed !== true || typeof onCode !== "function" ||
        offer?.audience !== origin || !Number.isSafeInteger(offer.expiresAt) ||
        offer.expiresAt <= now() || offer.expiresAt - now() > 300 ||
        offer.expiresAt > offer.endpoint?.expires_at || !token(offer.offerID) ||
        !token(offer.secret) || offer.offerID === offer.secret ||
        typeof offer.scope !== "string" || !/^[a-z][a-z0-9_.:-]{0,63}$/.test(offer.scope)) return result("PAIRING_REJECTED");
    const op = begin(signal);
    if (!op) return result(signal?.aborted ? "CANCELED" : "BUSY");
    try {
      // Refuse malformed or expired metadata before creating a durable key.
      try { await verifyEndpoint(offer.endpoint, offer.hostPublicKey, 0, now()); }
      catch { return result("PAIRING_REJECTED"); }
      if (await store.load(offer.hostPublicKey)) return result("RECONCILIATION_REQUIRED");
      if (op.abort.signal.aborted) return result("CANCELED");
      const row = await store.create(offer.hostPublicKey);
      const endpoint = await store.acceptEndpoint(offer.hostPublicKey, offer.endpoint, now());
      const accepted = await store.load(offer.hostPublicKey);
      if (!accepted || accepted.device_public_key !== row.device_public_key ||
          accepted.sequence !== endpoint.sequence || op.abort.signal.aborted) throw Error("identity changed");
      const prepared = await store.prepareDiscovery(offer.hostPublicKey, offer.scope);
      const {selector} = await createPairingSelector(offer, row.device_public_key, newPeerNonce(), accepted.sequence, now());
      const status = await start(op, endpoint, accepted, selector, {
        offerID: offer.offerID, secret: offer.secret, readerHash: prepared.readerHash,
        onCode: code => {
          if (op.abort.signal.aborted || typeof code !== "string" || !/^[0-9]{6}$/.test(code)) throw Error("invalid comparison");
          onCode(code);
        },
      });
      if (status !== "LOCAL_APPROVED" || op.abort.signal.aborted) throw Error("ambiguous pairing");
      await store.confirmDiscoveryApproval(offer.hostPublicKey, prepared.readerHash, prepared.scope);
      return result("LOCAL_APPROVED");
    } catch {
      // Local persistence may already have happened. Never retry with a new
      // identity, revoke implicitly or describe a failed ack as rejection.
      return result("RECONCILIATION_REQUIRED");
    } finally { finish(op); }
  }

  async function resume(pinnedHostKey, {signal} = {}) {
    if (current?.admitted && !runtime.active(current.id)) finish(current);
    const op = begin(signal);
    if (!op) return result(signal?.aborted ? "CANCELED" : "BUSY");
    try {
      const row = await store.load(pinnedHostKey);
      if (!row) return result("IDENTITY_LOST");
      const discovered = await store.withDiscoveryCredential(pinnedHostKey, async (reader, scope) => ({
        response: await discovery.resolve(pinnedHostKey, reader, op.abort.signal), scope,
      }));
      if (discovered.response.status !== "DISCOVERED") return result(discovered.response.status);
      const endpoint = discovered.response.endpoint;
      const accepted = await store.load(pinnedHostKey);
      if (!accepted || accepted.device_public_key !== row.device_public_key ||
          accepted.sequence !== endpoint.sequence || op.abort.signal.aborted) throw Error("identity changed");
      const {selector} = await createResumeSelector({endpoint, pinnedHostKey,
        devicePublicKey: row.device_public_key, audience: origin, clientNonce: newPeerNonce(),
        scope: discovered.scope, minSequence: accepted.sequence, now: now()});
      const status = await start(op, endpoint, accepted, selector);
      if (status !== "ADMITTED" || op.abort.signal.aborted || !runtime.active(op.id)) throw Error("admission unavailable");
      op.admitted = true;
      op.address = endpoint.url;
      return result("ADMITTED");
    } catch {
      return result(op.abort.signal.aborted ? "CANCELED" : "SECURITY_ERROR");
    } finally { if (!op.admitted) finish(op); }
  }
  async function request(name, payload = null) {
    const op = current;
    if (!op?.admitted || op.abort.signal.aborted || !runtime.active(op.id) ||
        typeof runtime.request !== "function" ||
        typeof name !== "string" || !/^[a-z][a-z0-9_.:-]{0,63}$/.test(name)) throw Error("remote operation unavailable");
    let encoded;
    try { encoded = JSON.stringify(payload); } catch { throw Error("invalid remote operation payload"); }
    if (typeof encoded !== "string" || new TextEncoder().encode(encoded).byteLength > 65536)
      throw Error("invalid remote operation payload");
    // A rejected or lost response may mean a committed host effect. Never
    // retry or route this operation to another machine automatically.
    const raw = await runtime.request(op.id, name, encoded);
    if (typeof raw !== "string" || new TextEncoder().encode(raw).byteLength > 65536)
      throw Error("remote operation outcome uncertain");
    let response;
    try { response = JSON.parse(raw); } catch { throw Error("remote operation outcome uncertain"); }
    if (!response || response.version !== 1 || !Number.isInteger(response.id) || response.id <= 0 ||
        !["ok","denied","failed"].includes(response.status) || !Object.hasOwn(response,"payload") ||
        (response.status !== "ok" && response.payload !== null)) throw Error("remote operation outcome uncertain");
    return Object.freeze({status:response.status,payload:response.payload});
  }
  // Ask the admitted host for a single-use address of its own interface. The
  // answer may only point at the signed endpoint of this same channel, so a
  // host can never send the browser somewhere else.
  async function openSession(name, payload = null) {
    const address = current?.address;
    let response;
    try { response = await request(name, payload); } catch { return result("SESSION_UNAVAILABLE"); }
    const answer = response.status === "ok" ? response.payload : null;
    let url;
    try { url = new URL(answer.url); } catch { return result("SESSION_UNAVAILABLE"); }
    if (url.origin !== address || url.pathname !== "/" || url.search || url.username || url.password ||
        url.hash.length < 2 || url.href.length > 1024) return result("SECURITY_ERROR");
    const machine = typeof answer.machine === "string" ? answer.machine.trim().slice(0, 64) : "";
    return Object.freeze({status: "READY", url: url.href, machine});
  }
  return Object.freeze({pair, resume, request, openSession, close() {
    if (current) {
      const op = current;
      if (op.admitted) finish(op);
      else op.cancel(); // keep the lock until the pending operation settles
    }
  }, active() { return current?.admitted === true && !current.abort.signal.aborted && runtime.active(current.id); }});
}
