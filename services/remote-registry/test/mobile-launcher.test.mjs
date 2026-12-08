import {test} from "node:test";
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {createMobileLauncher} from "../client/mobile-launcher.mjs";
const f=JSON.parse(readFileSync(new URL("../../../remoteconnect/testdata/peer_v1.json",import.meta.url)));
const origin=f.challenge.audience, now=f.endpoint.issued_at;
const secret="B".repeat(42)+"A";
const wire=[1,"A".repeat(43),secret,f.host_public,"read",now+300,f.endpoint.url,f.endpoint.sequence,now,f.endpoint.expires_at,f.endpoint.signature];
const fragment="#rc1="+Buffer.from(JSON.stringify(wire)).toString("base64url");

test("mobile initialization never loads WASM or pairs; approval and admission are distinct",async()=>{
  let approved=false,live=false,loads=0,pairs=0;
  const store={listMachines:async()=>approved?[{id:f.endpoint.host_id,enrollment:"LOCAL_APPROVED"}]:[],
    resolveHostPin:async()=>f.host_public,close(){}};
  const c=await createMobileLauncher({origin,fragment,store,now:()=>now,
    loadRuntime:async()=>{loads++;return {};},makeDiscovery:()=>({}),
    makePeer:({loadRuntime})=>({pair:async(offer,{confirmed,onCode})=>{
      await loadRuntime();
      assert.equal(confirmed,true);assert.equal(offer.secret,secret);
      pairs++;onCode("123456");approved=true;return {status:"LOCAL_APPROVED"};
    },resume:async()=>{live=true;return {status:"ADMITTED"};},active:()=>live,close(){live=false;}})});
  assert.equal(c.getSnapshot().status,"PAIR_OFFER");
  assert.equal(loads,0);assert.equal(pairs,0);
  assert.ok(!JSON.stringify(c.getSnapshot()).includes(secret));
  const observed=[];
  c.subscribe(()=>observed.push(c.getSnapshot().status));
  await c.pair();
  assert.ok(observed.includes("AWAITING_APPROVAL"));
  assert.equal(c.getSnapshot().status,"LOCAL_APPROVED");
  assert.equal(c.getSnapshot().code,null);
  assert.equal(c.getSnapshot().selected,f.endpoint.host_id);
  await c.resume();
  assert.equal(c.getSnapshot().status,"ADMITTED");
  assert.equal(loads,1);
  live=false;await c.refresh();
  assert.equal(c.getSnapshot().status,"OFFLINE");
  c.dispose();
});

test("pending identities cannot be selected and malformed offers never start runtime",async()=>{
  const c=await createMobileLauncher({origin,fragment:"#rc1=bad",now:()=>now,
    store:{listMachines:async()=>[{id:f.endpoint.host_id,enrollment:"PENDING"}],close(){}},
    loadRuntime:async()=>assert.fail("unexpected runtime"),makeDiscovery:()=>({})});
  assert.equal(c.getSnapshot().status,"ERROR");
  c.select(f.endpoint.host_id);assert.equal(c.getSnapshot().selected,null);
  await c.pair();await c.resume();
  c.dispose();
});
