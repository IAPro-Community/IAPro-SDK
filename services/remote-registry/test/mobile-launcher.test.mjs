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

function flow({resumes=["ADMITTED"],session={status:"READY",url:f.endpoint.url+"/#session=x",machine:"Office"},approved=[],answers={}}={}) {
  const asked=[],opened=[],saved=new Map(),statuses=[];
  let machines=approved.map(id=>({id,enrollment:"LOCAL_APPROVED"})),closed=0;
  const options={origin,now:()=>now,onOpen:url=>opened.push(url),pause:async()=>{},
    names:{get:id=>saved.get(id)??"",set:(id,name)=>saved.set(id,name),remove:id=>saved.delete(id)},
    store:{listMachines:async()=>machines,resolveHostPin:async()=>f.host_public,close(){},
      forget:async id=>{machines=machines.filter(m=>m.id!==id);}},
    loadRuntime:async()=>({}),makeDiscovery:()=>({}),
    makePeer:()=>({pair:async(_offer,{onCode})=>{onCode("123456");machines=[{id:f.endpoint.host_id,enrollment:"LOCAL_APPROVED"}];return {status:"LOCAL_APPROVED"};},
      resume:async()=>({status:resumes.length>1?resumes.shift():resumes[0]}),
      openSession:async (name,payload)=>{assert.equal(name,"session.open");asked.push(payload);return session;},
      request:async (name,payload)=>{asked.push([name,payload]);return answers[name]??{status:"denied",payload:null};},
      active:()=>false,close(){closed++;}})};
  return {options,asked,opened,saved,statuses,closed:()=>closed,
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

function device({granted=true}={}) {
  const on=new Set(),calls=[];
  return {on,calls,supported:true,permit:async()=>{calls.push("permit");return granted;},enabled:async id=>on.has(id),
    subscribe:async(id,key)=>{calls.push("subscribe "+key);on.add(id);return {endpoint:"https://push.example/1"};},
    remove:async id=>{calls.push("remove");on.delete(id);}};
}
const id=f.endpoint.host_id;
const settled=c=>new Promise(resolve=>{const check=()=>{if(!c.getSnapshot().pending&&c.getSnapshot().status!=="READY")resolve();};c.subscribe(check);});

test("alerts are asked inside the tap and handed only to the machine",async()=>{
  const ok={status:"ok",payload:{public_key:"KEY"}};
  const t=flow({approved:[id],answers:{"push.state":ok,"push.subscribe":ok,"push.unsubscribe":ok}}),notifications=device();
  const c=await createMobileLauncher({...t.options,notifications});
  assert.deepEqual(notifications.calls,[]);
  const work=c.setNotifications(id,true);
  assert.deepEqual(notifications.calls,["permit"],"the permission request must not wait for the network");
  await work;
  assert.equal(c.getSnapshot().status,"NOTIFY_ON");
  assert.equal(c.getSnapshot().machines[0].notified,true);
  assert.deepEqual(t.asked,[["push.state",undefined],["push.subscribe",{endpoint:"https://push.example/1"}]]);
  await c.setNotifications(id,false);
  assert.equal(c.getSnapshot().status,"NOTIFY_OFF");
  assert.equal(c.getSnapshot().machines[0].notified,false);
  assert.deepEqual(t.opened,[]);
  c.dispose();
});

test("alerts never look active when the machine did not accept them",async()=>{
  for(const [expected,answers,granted] of [["NOTIFY_BLOCKED",{},false],["NOTIFY_OUTDATED",{},true],
    ["NOTIFY_FAILED",{"push.state":{status:"ok",payload:{public_key:"KEY"}}},true]]) {
    const t=flow({approved:[id],answers}),notifications=device({granted});
    const c=await createMobileLauncher({...t.options,notifications});
    await c.setNotifications(id,true);
    assert.equal(c.getSnapshot().status,expected);
    assert.equal(c.getSnapshot().machines[0].notified,false);
    c.dispose();
  }
});

test("alerts can be silenced with the machine off, and end when it is forgotten",async()=>{
  const t=flow({resumes:["OFFLINE"],approved:[id]}),notifications=device();
  notifications.on.add(id);
  const c=await createMobileLauncher({...t.options,notifications});
  await c.setNotifications(id,false);
  assert.equal(c.getSnapshot().status,"NOTIFY_OFF");
  notifications.on.add(id);
  await c.forget(id);
  assert.equal(notifications.on.size,0);
  c.dispose();
});

test("a tapped notification opens its machine at the requested route",async()=>{
  const t=flow({approved:[id]});
  const c=await createMobileLauncher({...t.options,fragment:"#open="+id+"&route="+encodeURIComponent("/p/a/terminals/b")});
  await settled(c);
  assert.deepEqual(t.asked,[{route:"/p/a/terminals/b"}]);
  assert.equal(t.opened.length,1);
  c.dispose();
  for(const fragment of ["#open="+"B".repeat(43)+"&route=%2Fagents","#open="+id+"&route=https%3A%2F%2Fevil.example","#open="+id+"&route=%2F%2Fevil.example"]) {
    const other=flow({approved:[id]});
    const refused=await createMobileLauncher({...other.options,fragment});
    await new Promise(resolve=>setTimeout(resolve,5));
    assert.deepEqual(other.asked,[]);assert.deepEqual(other.opened,[]);
    refused.dispose();
  }
});

const host=f.endpoint.url;
const embeddable={status:"READY",url:host+"/#boot=1&embed=1",machine:"Office"};
// A device that already knows the machine, on a launcher able to frame it.
function viewer({session=embeddable,framing={allowed:()=>true,block(){}},clock=()=>now,...rest}={}) {
  const t=flow({session,approved:[f.endpoint.host_id],...rest});
  return {...t,open:async()=>{
    const c=await createMobileLauncher({...t.options,framing,now:clock});
    await c.resume();
    return c;
  }};
}

test("a host that allows framing is shown inside the launcher",async()=>{
  const t=viewer(), c=await t.open();
  const {view,status}=c.getSnapshot();
  assert.equal(status,"VIEWING");
  assert.deepEqual([view.url,view.label,view.ready,view.lost],[embeddable.url,"Office",false,false]);
  assert.deepEqual(t.opened,[]);
  c.viewMessage({type:"remoteconnect:ready"});
  assert.equal(c.getSnapshot().view.ready,true);
  c.leaveView();
  assert.equal(c.getSnapshot().view,null);
  assert.equal(c.getSnapshot().status,"READY");
  c.dispose();
});

test("an older host, or a browser that refused the frame before, opens the full page",async()=>{
  for(const options of [{session:{status:"READY",url:host+"/#boot=1"}},{framing:{allowed:()=>false,block(){}}},{framing:null}]) {
    const t=viewer(options), c=await t.open();
    assert.equal(t.opened.length,1);
    assert.equal(c.getSnapshot().view,null);
    c.dispose();
  }
});

test("a blocked frame is remembered and the computer opens as a full page",async()=>{
  let blocked=0;
  const t=viewer({framing:{allowed:()=>blocked===0,block(){blocked++;}}}), c=await t.open();
  await c.viewMessage({type:"remoteconnect:blocked"});
  assert.equal(blocked,1);
  assert.deepEqual(t.opened,[embeddable.url]);
  assert.equal(c.getSnapshot().view,null);
  c.dispose();
});

test("an ended session reopens the same screen, but never in a loop",async()=>{
  let time=now;
  const t=viewer({clock:()=>time}), c=await t.open();
  await c.viewMessage({type:"remoteconnect:route",route:"/p/app/terminals/r1"});
  await c.viewMessage({type:"remoteconnect:reconnect"});
  assert.deepEqual(t.asked.at(-1),{route:"/p/app/terminals/r1"});
  assert.equal(c.getSnapshot().view.generation,2);
  await c.viewMessage({type:"remoteconnect:reconnect"});
  assert.equal(c.getSnapshot().view.generation,2);
  assert.equal(c.getSnapshot().view.lost,true);
  time+=31;
  await c.viewMessage({type:"remoteconnect:reconnect"});
  assert.equal(c.getSnapshot().view.generation,3);
  // A tap is the person's own decision and is never held back.
  await c.reloadView();
  assert.equal(c.getSnapshot().view.generation,4);
  assert.equal(c.getSnapshot().view.lost,false);
  await c.openFullPage();
  assert.equal(t.opened.length,1);
  c.dispose();
});

test("frame notes are data: odd ones change nothing",async()=>{
  const t=viewer(), c=await t.open();
  const before=t.asked.length;
  for(const note of [null,"reconnect",{},{type:"other"},{type:"remoteconnect:route",route:"//evil.example"},{type:"remoteconnect:route",route:7}]) await c.viewMessage(note);
  await c.reloadView();
  assert.equal(t.asked.at(-1),null);
  assert.equal(t.asked.length,before+1);
  await c.viewMessage({type:"remoteconnect:notifications"});
  assert.equal(c.getSnapshot().view,null);
  assert.equal(c.getSnapshot().status,"NOTIFY_HINT");
  c.dispose();
});

test("sign out inside the frame closes it",async()=>{
  const c=await viewer().open();
  await c.viewMessage({type:"remoteconnect:leave"});
  assert.equal(c.getSnapshot().view,null);
  c.dispose();
});

test("a route the host refuses does not stop the computer from opening",async()=>{
  const t=viewer(), c=await t.open();
  await c.viewMessage({type:"remoteconnect:route",route:"/settings"});
  const makePeer=t.options.makePeer;
  t.options.makePeer=()=>{const peer=makePeer();return {...peer,openSession:async(name,payload)=>payload?{status:"SESSION_UNAVAILABLE"}:peer.openSession(name,payload)};};
  c.dispose();
  const again=await createMobileLauncher({...t.options,framing:{allowed:()=>true,block(){}},fragment:"#open="+f.endpoint.host_id+"&route=%2Fsettings"});
  await new Promise(resolve=>setTimeout(resolve,20));
  assert.equal(again.getSnapshot().status,"VIEWING");
  again.dispose();
});
