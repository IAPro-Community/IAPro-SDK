import {test} from "node:test";
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {runInNewContext} from "node:vm";
import {createNotifications} from "../client/notifications.mjs";
const id="A".repeat(43),other="B".repeat(42)+"A";
const key=n=>Buffer.from([4,...new Array(64).fill(n)]).toString("base64url");

function browser() {
  const registrations=[];
  const workers={getRegistrations:async()=>registrations,register:async(path,{scope})=>{
    let found=registrations.find(r=>r.scope.endsWith(scope));
    if(found)return found;
    let subscription=null;
    found={path,scope:"https://connect.example"+scope,active:{},unregister:async()=>{registrations.splice(registrations.indexOf(found),1);},
      pushManager:{getSubscription:async()=>subscription,subscribe:async options=>subscription={endpoint:"https://push.example"+scope,options,
        toJSON:()=>({keys:{p256dh:"p",auth:"a"}}),unsubscribe:async()=>{subscription=null;}}}};
    registrations.push(found);
    return found;
  }};
  return {registrations,navigator:{serviceWorker:workers},PushManager:class{},Notification:{requestPermission:async()=>"granted"}};
}

test("each machine has its own subscription and server key",async()=>{
  const scope=browser(),n=createNotifications({language:"es",scope});
  const first=await n.subscribe(id,key(1));
  assert.deepEqual(first,{endpoint:"https://push.example/m/"+id+"/",p256dh:"p",auth:"a",language:"es",include_question:false});
  await n.subscribe(other,key(2));
  assert.equal(scope.registrations.length,2);
  await n.subscribe(id,key(3));
  const current=await scope.registrations[0].pushManager.getSubscription();
  assert.equal(current.options.applicationServerKey[1],3,"a new server key replaces the subscription");
  await n.remove(id);
  assert.equal(await n.enabled(id),false);
  assert.equal(await n.enabled(other),true);
  await assert.rejects(n.subscribe("../x",key(1)));
  await assert.rejects(n.subscribe(id,"AAAA"));
  assert.equal(createNotifications({scope:{}}).supported,false);
});

test("the worker opens the launcher for its own machine",async()=>{
  const handlers={},shown=[],opened=[];
  runInNewContext(readFileSync(new URL("../launcher/notifications.js",import.meta.url),"utf8"),{URL,encodeURIComponent,self:{
    addEventListener:(type,fn)=>{handlers[type]=fn;},skipWaiting(){},
    registration:{scope:"https://connect.example/m/"+id+"/",showNotification:async(title,options)=>shown.push({title,...options}),getNotifications:async()=>[]},
    clients:{openWindow:async url=>opened.push(url)}}});
  assert.deepEqual(Object.keys(handlers).sort(),["install","notificationclick","push"]);
  let work;
  const waitUntil=promise=>{work=promise;};
  handlers.push({data:{json:()=>({title:"Agent",body:"Project",url:"/p/a/terminals/b",tag:"t",group:"g"})},waitUntil});await work;
  assert.equal(shown[0].title,"Agent");
  handlers.notificationclick({notification:{close(){},data:shown[0].data},waitUntil});await work;
  assert.deepEqual(opened,["/#open="+id+"&route=%2Fp%2Fa%2Fterminals%2Fb"]);
  handlers.push({data:{json(){throw Error("bad");}},waitUntil});await work;
  assert.equal(shown.length,2,"browsers require a visible notification for every push");
});
