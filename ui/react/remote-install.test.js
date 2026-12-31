import {test} from "node:test";
import assert from "node:assert/strict";
import {createElement as h} from "react";
import {renderToStaticMarkup} from "react-dom/server";
import {createInstallOffer} from "./remote-install.js";
import {RemoteMobileLauncher} from "./remote-mobile.js";

const controller={getSnapshot:()=>({status:"READY",machines:[],pending:false}),subscribe:()=>()=>{}};
const browser=()=>{const target=new EventTarget();return {target,offer:createInstallOffer(target)};};
const promptEvent=calls=>Object.assign(new Event("beforeinstallprompt",{cancelable:true}),{prompt:async()=>{calls.push("prompt");}});

test("the browser's offer to install is kept for a button and used once",async()=>{
  const {target,offer}=browser(),calls=[];
  let changes=0;
  offer.subscribe(()=>changes++);
  assert.equal(offer.available(),false);
  const event=promptEvent(calls);
  target.dispatchEvent(event);
  assert.equal(event.defaultPrevented,true);
  assert.equal(offer.available(),true);
  await offer.prompt();
  await offer.prompt();
  assert.deepEqual(calls,["prompt"]);
  assert.equal(offer.available(),false);
  assert.equal(changes,2);
});

test("an installed app no longer offers itself",()=>{
  const {target,offer}=browser();
  target.dispatchEvent(promptEvent([]));
  target.dispatchEvent(new Event("appinstalled"));
  assert.equal(offer.available(),false);
});

test("the button replaces the instructions when the browser can install",()=>{
  const {target,offer}=browser();
  const render=()=>renderToStaticMarkup(h(RemoteMobileLauncher,{controller,productName:"Fixture",install:offer}));
  assert.doesNotMatch(render(),/Install app/);
  target.dispatchEvent(promptEvent([]));
  assert.match(render(),/<button type="button"[^>]*>Install app<\/button>/);
  assert.doesNotMatch(renderToStaticMarkup(h(RemoteMobileLauncher,{controller,productName:"Fixture",install:offer,standalone:true})),/Install app/);
});
