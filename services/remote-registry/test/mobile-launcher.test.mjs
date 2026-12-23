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
  assert.equal(c.getSnapshot().status,"LINK_INVALID");
  c.select(f.endpoint.host_id);assert.equal(c.getSnapshot().selected,null);
  await c.pair();await c.resume();
  c.dispose();
});

function flow({resumes=["ADMITTED"],session={status:"READY",url:f.endpoint.url+"/#session=x",machine:"Office"},approved=[]}={}) {
  const opened=[],saved=new Map(),statuses=[];
  let machines=approved.map(id=>({id,enrollment:"LOCAL_APPROVED"})),closed=0;
  const options={origin,now:()=>now,onOpen:url=>opened.push(url),pause:async()=>{},
    names:{get:id=>saved.get(id)??"",set:(id,name)=>saved.set(id,name),remove:id=>saved.delete(id)},
    store:{listMachines:async()=>machines,resolveHostPin:async()=>f.host_public,close(){},
      forget:async id=>{machines=machines.filter(m=>m.id!==id);}},
    loadRuntime:async()=>({}),makeDiscovery:()=>({}),
    makePeer:()=>({pair:async(_offer,{onCode})=>{onCode("123456");machines=[{id:f.endpoint.host_id,enrollment:"LOCAL_APPROVED"}];return {status:"LOCAL_APPROVED"};},
      resume:async()=>({status:resumes.length>1?resumes.shift():resumes[0]}),
      openSession:async name=>{assert.equal(name,"session.open");return session;},
      active:()=>false,close(){closed++;}})};
  return {options,opened,saved,statuses,closed:()=>closed,
    watch(c){c.subscribe(()=>{const s=c.getSnapshot().status;if(statuses.at(-1)!==s)statuses.push(s);});return c;}};
}

test("an approved device waits for discovery and opens the host interface",async()=>{
  const t=flow({resumes:["NOT_DISCOVERABLE","NOT_DISCOVERABLE","ADMITTED"]});
  const c=t.watch(await createMobileLauncher({...t.options,fragment}));
  await c.pair();
  assert.deepEqual(t.opened,[f.endpoint.url+"/#session=x"]);
  assert.ok(t.statuses.includes("SYNCING"));
  assert.equal(t.closed(),1);
  assert.equal(c.getSnapshot().machines[0].label,"Office");
  c.dispose();
});

test("a revoked device is told so without retrying, and can be forgotten",async()=>{
  const t=flow({resumes:["NOT_DISCOVERABLE"],approved:[f.endpoint.host_id]});
  const c=t.watch(await createMobileLauncher(t.options));
  assert.equal(c.getSnapshot().selected,f.endpoint.host_id);
  await c.resume();
  assert.equal(c.getSnapshot().status,"NOT_DISCOVERABLE");
  assert.ok(!t.statuses.includes("SYNCING"));
  assert.deepEqual(t.opened,[]);
  await c.forget(f.endpoint.host_id);
  assert.deepEqual(c.getSnapshot().machines,[]);
  c.dispose();
});

test("a host that cannot open a session never navigates",async()=>{
  for(const status of ["SESSION_UNAVAILABLE","SECURITY_ERROR"]) {
    const t=flow({session:{status},approved:[f.endpoint.host_id]});
    const c=await createMobileLauncher(t.options);
    await c.resume();
    assert.equal(c.getSnapshot().status,status);
    assert.deepEqual(t.opened,[]);
    c.dispose();
  }
});

test("only links of this launcher are read, and a paired machine keeps its key",async()=>{
  const t=flow({approved:[f.endpoint.host_id]});
  const c=await createMobileLauncher(t.options);
  for(const text of ["","hello","https://evil.example/"+fragment,origin+"/?x=1"+fragment,origin+"/#rc1=bad",null]) {
    assert.equal(await c.readLink(text),false);
    assert.equal(c.getSnapshot().status,"LINK_INVALID");
  }
  assert.equal(await c.readLink("  "+origin+"/"+fragment+"\n"),true);
  assert.equal(c.getSnapshot().status,"PAIR_OFFER");
  assert.ok(!JSON.stringify(c.getSnapshot()).includes(secret));
  await c.pair();
  assert.equal(c.getSnapshot().status,"ALREADY_PAIRED");
  assert.deepEqual(t.opened,[]);
  c.dispose();
});
