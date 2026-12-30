const MAX_BODY = 2048;
const MAX_TTL = 1200;
const MAX_SKEW = 30;
const encoder = new TextEncoder();
const fields = ["version", "host_id", "url", "sequence", "issued_at", "expires_at", "signature"];
const grantFields = ["version", "host_id", "reader_hash", "action", "issued_at", "expires_at", "signature"];
const MAX_GRANT_RECORDS = 256;
const withdrawalFields = fields.filter(field => field !== "url");
const quickURL = /^https:\/\/[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.trycloudflare\.com$/;
const base64url = /^[A-Za-z0-9_-]+$/;

function encode(bytes) {
  return btoa(String.fromCharCode(...new Uint8Array(bytes))).replaceAll("+", "-").replaceAll("/", "_").replace(/=+$/, "");
}

function decode(value, size) {
  if (typeof value !== "string" || value.length !== Math.ceil(size * 8 / 6) || !base64url.test(value)) return null;
  try {
    const bytes = Uint8Array.from(atob(value.replaceAll("-", "+").replaceAll("_", "/")), c => c.charCodeAt(0));
    return bytes.length === size && encode(bytes) === value ? bytes : null;
  } catch {
    return null;
  }
}

async function digest(bytes) {
  return encode(await crypto.subtle.digest("SHA-256", bytes));
}

export function canonical(record) {
  return encoder.encode(["iapro.remoteconnect.endpoint.v1", record.host_id, record.url, record.sequence,
    record.issued_at, record.expires_at, ""].join("\n"));
}

export function canonicalWithdrawal(record) {
  return encoder.encode(["iapro.remoteconnect.withdrawal.v1", record.host_id, record.sequence,
    record.issued_at, record.expires_at, ""].join("\n"));
}

export async function verifyRecord(record, publicKey, now, withdrawal = false) {
  const expected = withdrawal ? withdrawalFields : fields;
  if (!record || typeof record !== "object" || Array.isArray(record) ||
      Object.keys(record).length !== expected.length || !expected.every(k => Object.hasOwn(record, k))) return false;
  if (record.version !== 1 || !decode(record.host_id, 32) || (!withdrawal && (typeof record.url !== "string" ||
      !quickURL.test(record.url) || new URL(record.url).origin !== record.url)) ||
      !Number.isSafeInteger(record.sequence) || record.sequence <= 0 ||
      !Number.isSafeInteger(record.issued_at) || record.issued_at <= 0 ||
      !Number.isSafeInteger(record.expires_at) || record.issued_at > now + MAX_SKEW ||
      record.issued_at < now - MAX_TTL || record.expires_at <= now ||
      record.expires_at <= record.issued_at || record.expires_at - record.issued_at > MAX_TTL) return false;
  const key = decode(publicKey, 32);
  const signature = decode(record.signature, 64);
  if (!key || !signature || await digest(key) !== record.host_id) return false;
  try {
    const imported = await crypto.subtle.importKey("raw", key, {name: "Ed25519"}, false, ["verify"]);
    return await crypto.subtle.verify("Ed25519", imported, signature, withdrawal ? canonicalWithdrawal(record) : canonical(record));
  } catch {
    return false;
  }
}

export function canonicalGrant(record) {
  return encoder.encode(["iapro.remoteconnect.grant.v1", record.host_id, record.reader_hash,
    record.action, record.issued_at, record.expires_at, ""].join("\n"));
}

export async function verifyGrant(record, publicKey, now) {
  if (!record || typeof record !== "object" || Array.isArray(record) ||
      Object.keys(record).length !== grantFields.length || !grantFields.every(k => Object.hasOwn(record, k)) ||
      record.version !== 1 || !decode(record.host_id, 32) || !decode(record.reader_hash, 32) ||
      !["allow", "revoke"].includes(record.action) ||
      !Number.isSafeInteger(record.issued_at) || record.issued_at <= 0 ||
      !Number.isSafeInteger(record.expires_at) || record.issued_at > now + MAX_SKEW ||
      record.expires_at <= now || record.expires_at <= record.issued_at ||
      record.expires_at - record.issued_at > 300) return false;
  const key = decode(publicKey, 32);
  const signature = decode(record.signature, 64);
  if (!key || !signature || await digest(key) !== record.host_id) return false;
  try {
    const imported = await crypto.subtle.importKey("raw", key, {name: "Ed25519"}, false, ["verify"]);
    return await crypto.subtle.verify("Ed25519", imported, signature, canonicalGrant(record));
  } catch {
    return false;
  }
}

async function changeGrant(request, env, hash, now) {
  const host = await env.DB.prepare("SELECT host_id, public_key FROM hosts WHERE publisher_hash = ? AND enabled = 1").bind(hash).first();
  if (!host) return reply(401, {error: "unauthorized"});
  const record = await boundedJSON(request);
  if (record?.host_id !== host.host_id || record.reader_hash === hash ||
      !await verifyGrant(record, host.public_key, now)) return reply(400, {error: "invalid_grant"});
  const enabled = record.action === "allow" ? 1 : 0;
  // Tombstones prevent delayed or replayed allow operations from restoring a grant.
  // Cap includes tombstones; existing grants can always be revoked, even at cap.
  // The host identity and publisher credential are rechecked inside the write.
  await env.DB.prepare(
    "INSERT INTO device_grants(host_id, reader_hash, enabled) SELECT h.host_id, ?, ? FROM hosts h WHERE h.host_id = ? AND h.publisher_hash = ? AND h.public_key = ? AND h.enabled = 1 AND (EXISTS (SELECT 1 FROM device_grants WHERE host_id = h.host_id AND reader_hash = ?) OR (SELECT COUNT(*) FROM device_grants WHERE host_id = h.host_id) < ?) ON CONFLICT(host_id, reader_hash) DO UPDATE SET enabled = 0 WHERE excluded.enabled = 0"
  ).bind(record.reader_hash, enabled, host.host_id, hash, host.public_key, record.reader_hash, MAX_GRANT_RECORDS).run();
  const row = await env.DB.prepare(
    "SELECT g.enabled FROM device_grants g JOIN hosts h ON g.host_id = h.host_id WHERE g.host_id = ? AND g.reader_hash = ? AND h.publisher_hash = ? AND h.public_key = ? AND h.enabled = 1"
  ).bind(host.host_id, record.reader_hash, hash, host.public_key).first();
  return row?.enabled === enabled ? reply(204, null) : reply(409, {error: "grant_conflict"});
}

async function tokenHash(request) {
  const header = request.headers.get("Authorization") ?? "";
  const raw = header.startsWith("Bearer ") ? decode(header.slice(7), 32) : null;
  return raw ? digest(raw) : null;
}

async function boundedJSON(request) {
  if (!request.body || request.headers.get("Content-Type")?.split(";")[0].trim().toLowerCase() !== "application/json") return null;
  const length = request.headers.get("Content-Length");
  if (length !== null && (!/^\d+$/.test(length) || Number(length) > MAX_BODY)) return null;
  const reader = request.body.getReader();
  const bytes = new Uint8Array(MAX_BODY);
  let size = 0;
  try {
    while (true) {
      const {value, done} = await reader.read();
      if (done) break;
      if (size + value.byteLength > MAX_BODY) {
        await reader.cancel();
        return null;
      }
      bytes.set(value, size);
      size += value.byteLength;
    }
    return JSON.parse(new TextDecoder("utf-8", {fatal: true}).decode(bytes.subarray(0, size)));
  } catch {
    return null;
  } finally {
    reader.releaseLock();
  }
}

function reply(status, body) {
  return new Response(body === null ? null : JSON.stringify(body), {
    status,
    headers: {"Content-Type": "application/json; charset=utf-8", "Cache-Control": "no-store",
      "X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer"},
  });
}

// The launcher is static, public and credential-free. Its security headers are
// enforced here instead of trusting the asset host configuration.
const launcherPath = /^\/(?:manifest\.webmanifest|notifications\.js|assets\/[a-z0-9_-]+(?:\.[a-z0-9_-]+)*\.(?:js|mjs|css|svg|png|wasm))?$/;
export const launcherHeaders = Object.freeze({
  "Content-Security-Policy": "default-src 'none'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; img-src 'self'; connect-src 'self' wss://*.trycloudflare.com; frame-src https://*.trycloudflare.com; manifest-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'; object-src 'none'; worker-src 'self'",
  // The microphone is only handed on to the framed computer, for voice input.
  "Permissions-Policy": "camera=(self), microphone=(self \"https://*.trycloudflare.com\"), geolocation=()",
  "Referrer-Policy": "no-referrer",
  "Strict-Transport-Security": "max-age=31536000",
  "X-Content-Type-Options": "nosniff",
  "X-Frame-Options": "DENY",
  // Revalidate on every visit: a stale launcher must never outlive a fix.
  "Cache-Control": "no-cache",
});

async function launcherAsset(request, env, url) {
  const asset = await env.ASSETS.fetch(new Request(url.origin + url.pathname, {
    method: request.method, headers: request.headers,
  }));
  if (asset.status !== 200 && asset.status !== 304) return reply(404, {error: "not_found"});
  const headers = new Headers(asset.headers);
  for (const [name, value] of Object.entries(launcherHeaders)) headers.set(name, value);
  if (url.pathname.endsWith(".wasm")) headers.set("Content-Type", "application/wasm");
  if (url.pathname.endsWith(".webmanifest")) headers.set("Content-Type", "application/manifest+json");
  return new Response(asset.body, {status: asset.status, headers});
}

async function handle(request, env) {
  const url = new URL(request.url);
  // Links opened from other apps may gain tracking parameters. The launcher
  // never reads the query, so drop it instead of refusing the page.
  if ((request.method === "GET" || request.method === "HEAD") && env.ASSETS && launcherPath.test(url.pathname)) {
    return url.search ? Response.redirect(url.origin + url.pathname, 302) : launcherAsset(request, env, url);
  }
  if (url.search || url.hash) return reply(400, {error: "invalid_request"});
  const origin = request.headers.get("Origin");
  if (origin && origin !== env.APP_ORIGIN) return reply(403, {error: "forbidden"});
  const publish = request.method === "PUT" && url.pathname === "/v1/endpoint";
  const withdraw = request.method === "POST" && url.pathname === "/v1/withdraw";
  const grant = request.method === "POST" && url.pathname === "/v1/grants";
  const enrollment = request.method === "GET" && /^\/v1\/enrollment\/([A-Za-z0-9_-]{43})$/.exec(url.pathname);
  const match = request.method === "GET" && /^\/v1\/(endpoint|presence)\/([A-Za-z0-9_-]{43})$/.exec(url.pathname);
  if (!publish && !withdraw && !grant && !match && !enrollment) return reply(404, {error: "not_found"});

  // Required binding, fail closed. Cloudflare's rate limiting is approximate;
  // additional account-level abuse controls are required before public rollout.
  const ip = request.headers.get("CF-Connecting-IP");
  if (!ip || !env.LIMITER || !(await env.LIMITER.limit({key: "ip:" + ip})).success) return reply(429, {error: "rate_limited"});
  const hash = await tokenHash(request);
  if (!hash) return reply(401, {error: "unauthorized"});
  if (!(await env.LIMITER.limit({key: "credential:" + hash})).success) return reply(429, {error: "rate_limited"});
  const now = Math.floor(Date.now() / 1000);

  if (enrollment) {
    if (!decode(enrollment[1], 32)) return reply(401, {error: "unauthorized"});
    const host = await env.DB.prepare("SELECT host_id, public_key FROM hosts WHERE host_id = ? AND publisher_hash = ? AND enabled = 1")
      .bind(enrollment[1], hash).first();
    const key = host && decode(host.public_key, 32);
    return key && await digest(key) === host.host_id
      ? reply(204, null) : reply(401, {error: "unauthorized"});
  }

  if (grant) return changeGrant(request, env, hash, now);

  if (publish || withdraw) {
    const host = await env.DB.prepare("SELECT host_id, public_key FROM hosts WHERE publisher_hash = ? AND enabled = 1").bind(hash).first();
    if (!host) return reply(401, {error: "unauthorized"});
    const record = await boundedJSON(request);
    if (record?.host_id !== host.host_id || !await verifyRecord(record, host.public_key, now, withdraw)) return reply(400, {error: "invalid_record"});
    // Atomic high-water mark update. Recheck enrollment/enablement to prevent
    // a concurrent revocation or key rotation from accepting an old grant.
    const result = await env.DB.prepare(
      "UPDATE hosts SET sequence = ?, expires_at = ?, endpoint_json = ? WHERE host_id = ? AND publisher_hash = ? AND public_key = ? AND enabled = 1 AND sequence < ?"
    ).bind(record.sequence, withdraw ? 0 : record.expires_at, withdraw ? null : JSON.stringify(record), host.host_id, hash, host.public_key, record.sequence).run();
    return result.meta.changes === 1 ? reply(204, null) : reply(409, {error: "stale_or_revoked"});
  }

  const presence = match[1] === "presence";
  const hostID = match[2];
  const notFound = () => reply(404, {error: "not_found"});
  if (!decode(hostID, 32)) return notFound();
  // Keep the legacy endpoint contract. Only an authenticated reader with an
  // enabled grant can distinguish no current presence from unknown/revoked.
  // The join is the authorization boundary for both responses.
  const row = await env.DB.prepare(
    "SELECT h.endpoint_json, h.public_key, h.sequence, h.expires_at FROM hosts h JOIN device_grants g ON g.host_id = h.host_id WHERE h.host_id = ? AND g.reader_hash = ? AND h.enabled = 1 AND g.enabled = 1"
  ).bind(hostID, hash).first();
  if (!row) return notFound();
  const offline = () => presence ? reply(204, null) : notFound();
  const invalid = () => presence ? reply(503, {error: "unavailable"}) : notFound();
  const key = decode(row.public_key, 32);
  if (!key || await digest(key) !== hostID || !Number.isSafeInteger(row.sequence) ||
      row.sequence < 0 || !Number.isSafeInteger(row.expires_at) || row.expires_at < 0) return invalid();
  if (row.endpoint_json === null) return row.expires_at === 0 ? offline() : invalid();
  if (typeof row.endpoint_json !== "string" || row.sequence === 0 || row.expires_at === 0) return invalid();
  if (row.expires_at <= now) return offline();
  const record = JSON.parse(row.endpoint_json);
  if (record?.host_id !== hostID || record.sequence !== row.sequence ||
      record.expires_at !== row.expires_at || !await verifyRecord(record, row.public_key, now)) return invalid();
  return reply(200, record);
}

export default {
  async fetch(request, env) {
    try {
      return await handle(request, env);
    } catch {
      // Never return credentials, endpoints, SQL diagnostics or stack traces.
      return reply(503, {error: "unavailable"});
    }
  },
};
