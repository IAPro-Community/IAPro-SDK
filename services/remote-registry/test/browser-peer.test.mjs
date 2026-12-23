import {test} from "node:test";
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {createBrowserPeerClient} from "../client/browser-peer.mjs";
const f = JSON.parse(readFileSync(new URL("../../../remoteconnect/testdata/peer_v1.json", import.meta.url)));
const origin = f.challenge.audience;
function fixture({answer={value:"fixture"}}={}) {
  const calls = [];
  let identity = null, live = false, approved = false;
  const row = {host_public_key:f.host_public, device_public_key:f.device_public, private_key:{fixture:true}, sequence:f.endpoint.sequence};
  const client = createBrowserPeerClient({origin, now:()=>f.endpoint.issued_at,
    store:{
      load: async()=>identity,
      create: async()=>{calls.push("create"); identity=row; return row;},
      acceptEndpoint: async(_,endpoint)=>endpoint,
      prepareDiscovery: async()=>{calls.push("prepare");return {readerHash:"A".repeat(43),scope:"read"};},
      confirmDiscoveryApproval: async()=>{calls.push("confirm");approved=true;},
      withDiscoveryCredential: async(_,use)=>{if(!approved)throw Error("pending");return use("fixture-reader","read");},
    },
    discovery:{resolve:async()=>({status:"DISCOVERED",endpoint:f.endpoint})},
    openSocket:async()=>({close(){calls.push("socket-close");}}),
    runtime:{start:async input=>{
      const selector=JSON.parse(input.selectorJSON);
      calls.push(selector.purpose);
      assert.ok(!input.selectorJSON.includes("C".repeat(42)+"A"));
      if(selector.purpose==="pair"){input.onCode("123456");return "LOCAL_APPROVED";}
      live=true;return "ADMITTED";
    },close(){live=false;},active(){return live;},
      request:async(_id,name,payload)=>{
        calls.push("operation:"+name);
        assert.equal(live,true);
        assert.equal(payload,"null");
        return JSON.stringify({version:1,id:1,status:"ok",payload:answer});
      }},
  });
  const offer={audience:origin, hostPublicKey:f.host_public, scope:"read", expiresAt:f.endpoint.issued_at+300,
    endpoint:f.endpoint, offerID:"B".repeat(42)+"A", secret:"C".repeat(42)+"A"};
  return {client,calls,offer};
}
test("requires explicit pairing; only local ack confirms the credential",async()=>{
  const {client,calls,offer}=fixture();
  assert.deepEqual(await client.pair(offer),{status:"PAIRING_REJECTED"});
  assert.equal(calls.length,0);
  assert.deepEqual(await client.pair(offer,{confirmed:true,onCode:code=>assert.equal(code,"123456")}),{status:"LOCAL_APPROVED"});
  assert.deepEqual(calls.slice(0,4),["create","prepare","pair","confirm"]);
  assert.deepEqual(await client.pair(offer,{confirmed:true,onCode:()=>{}}),{status:"RECONCILIATION_REQUIRED"});
  assert.deepEqual(await client.resume(f.host_public),{status:"ADMITTED"});
  assert.equal(client.active(),true);
  assert.deepEqual(await client.resume(f.host_public),{status:"BUSY"});
  client.close();assert.equal(client.active(),false);
});
test("missing identity never opens transport",async()=>{
  const {client,calls}=fixture();
  assert.deepEqual(await client.resume(f.host_public),{status:"IDENTITY_LOST"});
  assert.deepEqual(calls,[]);
});

test("invalid or tampered offers never create a durable identity",async()=>{
  const {client,calls,offer}=fixture();
  for(const candidate of [{...offer,secret:"invalid"},{...offer,scope:"read\nfull"},
    {...offer,endpoint:{...offer.endpoint,sequence:8}}]){
    assert.deepEqual(await client.pair(candidate,{confirmed:true,onCode:()=>{}}),{status:"PAIRING_REJECTED"});
  }
  // A rejected verification can close an operation, but cannot create a key or open a socket.
  assert.ok(!calls.includes("create") && !calls.includes("prepare") && !calls.includes("pair"));
});

test("offline discovery avoids both WASM download and socket allocation",async()=>{
  let loads=0,sockets=0;
  const client=createBrowserPeerClient({origin,store:{
    load:async()=>({host_public_key:f.host_public,device_public_key:f.device_public}),
    withDiscoveryCredential:async(_,use)=>use("fixture-reader","read"),
  },discovery:{resolve:async()=>({status:"OFFLINE"})},
  loadRuntime:async()=>{loads++;throw Error("unexpected WASM");},
  openSocket:async()=>{sockets++;throw Error("unexpected socket");}});
  assert.deepEqual(await client.resume(f.host_public),{status:"OFFLINE"});
  assert.equal(loads,0);
  assert.equal(sockets,0);
});

test("operation calls require an admitted channel and a canonical operation name",async()=>{
  const {client,calls,offer}=fixture();
  await assert.rejects(client.request("fixture.read"), /unavailable/);
  await client.pair(offer,{confirmed:true,onCode:()=>{}});
  await assert.rejects(client.request("fixture.read"), /unavailable/);
  assert.deepEqual(await client.resume(f.host_public),{status:"ADMITTED"});
  await assert.rejects(client.request("/api/admin"), /unavailable/);
  assert.deepEqual(await client.request("fixture.read"),{status:"ok",payload:{value:"fixture"}});
  assert.equal(calls.filter(v=>v.startsWith("operation:")).length,1);
  client.close();
  await assert.rejects(client.request("fixture.read"), /unavailable/);
});

test("a session may only open on the verified address of the admitted host",async()=>{
  const base=f.endpoint.url;
  const open=async payload=>{
    const {client,offer}=fixture({answer:payload});
    await client.pair(offer,{confirmed:true,onCode:()=>{}});
    assert.deepEqual(await client.openSession("session.open"),{status:"SESSION_UNAVAILABLE"});
    await client.resume(f.host_public);
    const r=await client.openSession("session.open");
    client.close();
    return r;
  };
  assert.deepEqual(await open({url:base+"/#t=1",machine:" Office "}),{status:"READY",url:base+"/#t=1",machine:"Office"});
  for(const url of ["https://other.trycloudflare.com/#t=1",base.replace("https","http")+"/#t=1",base+"/path#t=1",
    base+"/?q=1#t=1",base+"/",base.replace("https://","https://user@")+"/#t=1",base+"/#"+"a".repeat(1100)])
    assert.deepEqual(await open({url}),{status:"SECURITY_ERROR"},url);
  for(const payload of [null,{},{url:"javascript:"},{url:7}])
    assert.notEqual((await open(payload)).status,"READY");
});
