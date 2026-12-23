import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {DatabaseSync} from "node:sqlite";
import {test} from "node:test";
import worker, {canonical, canonicalWithdrawal, canonicalGrant, verifyRecord} from "../src/index.mjs";

const encode = bytes => Buffer.from(bytes).toString("base64url");
const digest = async bytes => encode(await crypto.subtle.digest("SHA-256", bytes));

test("wire-format golden vector", async () => {
  const record = {
    version: 1,
    host_id: "Vkdap1RjR0wChd9dvyvKtz2mUTWIOem3dIGy6rEHcIw",
    url: "https://golden.trycloudflare.com",
    sequence: 7,
    issued_at: 1780000000,
    expires_at: 1780000900,
    signature: "le3Z5rTrg3H24svnMiH8P7XohFBcrAm_WNjKEPZp-RumVYkZSQqsmK517BqtyN5bzZFebEbOUjMWN0seIsryAQ",
  };
  const pub = "A6EHv_POEL4dcN0Y50vAmWfk1jCbpQ1fHdyGZBJVMbg";
  assert.equal(await verifyRecord(record, pub, 1780000000), true);
  assert.equal(await verifyRecord({...record, url: "https://other.trycloudflare.com"}, pub, 1780000000), false);
  assert.equal(await verifyRecord(record, pub, 1780000900), false);
});

test("registry publish, resolve, rotate, reject replay and revoke", async () => {
  const db = new DatabaseSync(":memory:");
  try {
    db.exec(readFileSync(new URL("../migrations/0001_registry.sql", import.meta.url), "utf8"));
    const env = {
      APP_ORIGIN: "https://connect.nexus.iapro.club",
      LIMITER: {limit: async () => ({success: true})},
      DB: {
        prepare(sql) {
          return {bind(...params) {
            return {
              first: async () => db.prepare(sql).get(...params),
              run: async () => ({meta: {changes: Number(db.prepare(sql).run(...params).changes)}}),
            };
          }};
        },
      },
    };
    const keys = await crypto.subtle.generateKey("Ed25519", true, ["sign", "verify"]);
    const pub = new Uint8Array(await crypto.subtle.exportKey("raw", keys.publicKey));
    const host = await digest(pub);
    const publisher = crypto.getRandomValues(new Uint8Array(32));
    const reader = crypto.getRandomValues(new Uint8Array(32));
    const unauthorized = crypto.getRandomValues(new Uint8Array(32));
    db.prepare("INSERT INTO hosts(host_id, public_key, publisher_hash) VALUES(?,?,?)")
      .run(host, encode(pub), await digest(publisher));
    db.prepare("INSERT INTO device_grants(host_id, reader_hash) VALUES(?,?)")
      .run(host, await digest(reader));

    async function record(sequence, subdomain) {
      const now = Math.floor(Date.now() / 1000);
      const r = {version: 1, host_id: host, url: "https://" + subdomain + ".trycloudflare.com",
        sequence, issued_at: now, expires_at: now + 900};
      r.signature = encode(await crypto.subtle.sign("Ed25519", keys.privateKey, canonical(r)));
      return r;
    }

    function call(method, path, token, body, extra = {}) {
      const headers = {"CF-Connecting-IP": "192.0.2.1", "Authorization": "Bearer " + encode(token), ...extra};
      if (body !== undefined) headers["Content-Type"] = "application/json";
      return worker.fetch(new Request(env.APP_ORIGIN + path, {method, headers,
        body: body === undefined ? undefined : JSON.stringify(body)}), env);
    }

    const one = await record(1, "first");
    const two = await record(2, "second");
    const path = "/v1/endpoint/" + host;
    const enrollment = "/v1/enrollment/" + host;
    const presence = "/v1/presence/" + host;
    assert.equal((await call("GET", presence, reader)).status, 204);
    assert.equal((await call("GET", presence, unauthorized)).status, 404);
    assert.equal((await call("GET", path, reader)).status, 404);
    assert.equal((await call("GET", enrollment, publisher)).status, 204);
    assert.equal((await call("GET", enrollment, reader)).status, 401);
    assert.equal((await call("GET", enrollment, unauthorized)).status, 401);
    assert.equal((await call("GET", "/v1/enrollment/" + await digest(unauthorized), publisher)).status, 401);
    assert.equal(db.prepare("SELECT sequence FROM hosts WHERE host_id = ?").get(host).sequence, 0);

    assert.equal((await call("PUT", "/v1/endpoint", reader, one)).status, 401);
    assert.equal((await call("PUT", "/v1/endpoint", publisher, one)).status, 204);
    assert.equal((await call("GET", path, unauthorized)).status, 404);
    assert.equal((await call("GET", path, publisher)).status, 404);
    assert.deepEqual(await (await call("GET", path, reader)).json(), one);
    assert.deepEqual(await (await call("GET", presence, reader)).json(), one);
    assert.equal((await call("GET", presence, publisher)).status, 404);
    assert.equal((await call("PUT", "/v1/endpoint", publisher, two)).status, 204);
    assert.deepEqual(await (await call("GET", path, reader)).json(), two);
    assert.equal((await call("PUT", "/v1/endpoint", publisher, one)).status, 409);
    assert.equal((await call("PUT", "/v1/endpoint", publisher, {...two, sequence: 3})).status, 400);
    assert.equal((await call("GET", path, reader, undefined, {Origin: "https://evil.example"})).status, 403);
    assert.equal((await call("PUT", "/v1/endpoint", publisher, "x".repeat(3000))).status, 400);

    db.prepare("UPDATE device_grants SET enabled = 0 WHERE host_id = ?").run(host);
    assert.equal((await call("GET", path, reader)).status, 404);
    assert.equal((await call("GET", presence, reader)).status, 404);
    db.prepare("UPDATE device_grants SET enabled = 1 WHERE host_id = ?").run(host);
    const delayed = await record(3, "delayed");
    const {url: ignored, signature: endpointSignature, ...offline} = await record(4, "second");
    offline.signature = encode(await crypto.subtle.sign("Ed25519", keys.privateKey, canonicalWithdrawal(offline)));
    assert.equal((await call("POST", "/v1/withdraw", reader, offline)).status, 401);
    assert.equal((await call("POST", "/v1/withdraw", publisher, {...offline, signature: endpointSignature})).status, 400);
    assert.equal((await call("POST", "/v1/withdraw", publisher, offline)).status, 204);
    const absent = await call("GET", presence, reader);
    assert.equal(absent.status, 204);
    assert.equal(await absent.text(), "");
    assert.equal(absent.headers.get("Cache-Control"), "no-store");
    assert.equal((await call("GET", presence, unauthorized)).status, 404);
    assert.equal((await call("GET", path, reader)).status, 404);
    assert.equal((await call("PUT", "/v1/endpoint", publisher, delayed)).status, 409);
    const next = await record(5, "third");
    assert.equal((await call("PUT", "/v1/endpoint", publisher, next)).status, 204);
    assert.equal((await call("POST", "/v1/withdraw", publisher, offline)).status, 409);
    assert.deepEqual(await (await call("GET", path, reader)).json(), next);

    // Expired presence must not reveal the old URL to an authorized reader.
    db.prepare("UPDATE hosts SET expires_at = ? WHERE host_id = ?").run(Math.floor(Date.now() / 1000) - 1, host);
    assert.equal((await call("GET", presence, reader)).status, 204);
    assert.equal((await call("GET", presence, unauthorized)).status, 404);
    assert.equal((await call("GET", path, reader)).status, 404);
    db.prepare("UPDATE hosts SET expires_at = ? WHERE host_id = ?").run(next.expires_at, host);
    // A live record inconsistent with the database is not valid presence.
    db.prepare("UPDATE hosts SET sequence = ? WHERE host_id = ?").run(6, host);
    assert.equal((await call("GET", presence, reader)).status, 503);
    db.prepare("UPDATE hosts SET sequence = ? WHERE host_id = ?").run(5, host);
    const newReader = crypto.getRandomValues(new Uint8Array(32));
    const newHash = await digest(newReader);
    async function grant(action, readerHash = newHash) {
      const now = Math.floor(Date.now() / 1000);
      const g = {version: 1, host_id: host, reader_hash: readerHash, action,
        issued_at: now, expires_at: now + 300};
      g.signature = encode(await crypto.subtle.sign("Ed25519", keys.privateKey, canonicalGrant(g)));
      return g;
    }
    const allow = await grant("allow");
    const revoke = await grant("revoke");
    assert.equal((await call("POST", "/v1/grants", reader, allow)).status, 401);
    assert.equal((await call("POST", "/v1/grants", publisher, {...allow, action: "revoke"})).status, 400);
    assert.equal((await call("GET", path, newReader)).status, 404);
    assert.equal((await call("POST", "/v1/grants", publisher, allow)).status, 204);
    assert.equal((await call("POST", "/v1/grants", publisher, allow)).status, 204);
    assert.equal((await call("GET", path, newReader)).status, 200);
    assert.equal((await call("POST", "/v1/grants", publisher, revoke)).status, 204);
    assert.equal((await call("POST", "/v1/grants", publisher, allow)).status, 409);
    assert.equal((await call("GET", path, newReader)).status, 404);
    assert.equal((await call("GET", presence, newReader)).status, 404);
    const delayedReader = crypto.getRandomValues(new Uint8Array(32));
    const delayedHash = await digest(delayedReader);
    const delayedAllow = await grant("allow", delayedHash);
    assert.equal((await call("POST", "/v1/grants", publisher, await grant("revoke", delayedHash))).status, 204);
    assert.equal((await call("POST", "/v1/grants", publisher, delayedAllow)).status, 409);
    assert.equal((await call("POST", "/v1/grants", publisher, await grant("allow", await digest(publisher)))).status, 400);

    db.prepare("UPDATE hosts SET enabled = 0 WHERE host_id = ?").run(host);
    assert.equal((await call("GET", enrollment, publisher)).status, 401);
    assert.equal((await call("GET", presence, reader)).status, 404);
    assert.equal((await call("PUT", "/v1/endpoint", publisher, await record(6, "fourth"))).status, 401);
    env.LIMITER = {limit: async () => ({success: false})};
    assert.equal((await call("GET", path, reader)).status, 429);
  } finally {
    db.close();
  }
});

test("launcher assets are served with enforced headers and never shadow the registry",async()=>{
  const asked=[];
  const env={APP_ORIGIN:"https://connect.nexus.iapro.club",LIMITER:{limit:async()=>({success:true})},
    ASSETS:{fetch:async request=>{
      const {pathname}=new URL(request.url);
      asked.push(pathname);
      return pathname==="/assets/missing.js"?new Response("<html>",{status:404})
        :new Response("body",{headers:{ETag:"x","Content-Security-Policy":"weak"}});
    }}};
  const get=(path,init)=>worker.fetch(new Request(env.APP_ORIGIN+path,init),env);
  const page=await get("/");
  assert.equal(page.status,200);
  assert.match(page.headers.get("Content-Security-Policy"),/default-src 'none'/);
  assert.equal(page.headers.get("X-Frame-Options"),"DENY");
  assert.match(page.headers.get("Permissions-Policy"),/camera=\(self\)/);
  assert.equal((await get("/assets/remote-connect.wasm")).headers.get("Content-Type"),"application/wasm");
  assert.equal((await get("/assets/missing.js")).status,404);
  const tracked=await get("/?utm_source=mail");
  assert.equal(tracked.status,302);
  assert.equal(tracked.headers.get("Location"),env.APP_ORIGIN+"/");
  const before=asked.length;
  for(const path of ["/build-inventory.json","/_headers","/assets/","/assets/../src","/assets/a/b.js","/health"])
    assert.equal((await get(path)).status,404,path);
  assert.equal((await get("/v1/presence/"+"A".repeat(43))).status,429);
  assert.equal((await get("/",{method:"POST"})).status,404);
  assert.equal(asked.length,before);
  // A registry-only deployment keeps working without the launcher.
  assert.equal((await worker.fetch(new Request(env.APP_ORIGIN+"/"),{...env,ASSETS:undefined})).status,404);
});
