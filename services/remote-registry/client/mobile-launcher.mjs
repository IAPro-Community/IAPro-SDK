// Product-neutral mobile launcher state. No credentials or CryptoKeys in
// snapshots. A local approval is not a verified discovery or admitted channel.
import {parsePairingFragment,pairingFragmentFromLink} from "./pairing-offer.mjs";
import {createDiscoveryClient} from "./discovery.mjs";
import {createBrowserPeerClient} from "./browser-peer.mjs";
import {parseLaunchIntent,isRoute} from "./launch-intent.mjs";

// Product operation that returns a single-use address of the host interface.
const SESSION_OPERATION = "session.open";
const PUSH_STATE = "push.state", PUSH_SUBSCRIBE = "push.subscribe", PUSH_UNSUBSCRIBE = "push.unsubscribe";
// A device approved seconds ago may not be in the registry yet. Ask again a
// few times, well below the registry rate limit.
const SYNC_ATTEMPTS = 12, SYNC_DELAY = 2500;
const noNames = Object.freeze({get:()=>"",set(){},remove(){}});
const noNotifications = Object.freeze({supported:false,permit:async()=>false,enabled:async()=>false,remove:async()=>{}});
// A framed interface asks for a new session when its own ran out. Asking again
// right away means something is wrong, so the person decides.
const RECONNECT_EVERY = 30;
// Hosts that can be framed say so in the fragment of the address they return.
const embeds = url => new URLSearchParams(url.slice(url.indexOf("#") + 1)).get("embed") === "1";
const wait = (ms,signal) => new Promise((resolve,reject)=>{
  const timer = setTimeout(resolve,ms);
  signal.addEventListener("abort",()=>{clearTimeout(timer);reject(Error("canceled"));},{once:true});
});

// onOpen receives the verified address of the host interface. Without it the
// launcher stops at the admitted channel. framing, when given, lets the
// launcher show that address in a frame of its own instead: allowed() says
// whether this browser can, and block() remembers that it could not.
export async function createMobileLauncher({origin, fragment, store, loadRuntime, onOpen, framing = null,
  names = noNames, notifications = noNotifications, pause = wait, now = () => Math.floor(Date.now()/1000), makePeer = createBrowserPeerClient, makeDiscovery = createDiscoveryClient}) {
  const listeners = new Set();
  let snapshot = Object.freeze({status:"READY", machines:Object.freeze([]), offer:null, code:null, selected:null, view:null, pending:false, notifications:notifications.supported});
  let offer, peer, operation, disposed = false, reconnectedAt = -Infinity;
  function publish(patch) {
    if (disposed) return;
    snapshot = Object.freeze({...snapshot,...patch});
    for (const fn of [...listeners]) {try {fn();} catch {/* view failure */}}
  }
  async function reloadMachines() {
    const rows = await store.listMachines();
    const notified = await Promise.all(rows.map(row => notifications.enabled(row.id)));
    const machines = Object.freeze(rows.map((row,index) => Object.freeze({
      id:row.id, label:names.get(row.id) || row.id.slice(0,12),
      enrollment:row.enrollment, presence:"UNKNOWN", notified:notified[index],
    })));
    const approved = machines.filter(m=>m.enrollment==="LOCAL_APPROVED");
    // With a single authorized machine there is nothing to choose.
    const selected = approved.find(m=>m.id===snapshot.selected) ?? (approved.length===1 ? approved[0] : null);
    publish({machines,selected:selected?.id ?? null});
  }
  async function getPeer() {
    if (!peer) peer = makePeer({origin,store,discovery:makeDiscovery({expectedOrigin:origin,identityStore:store}),loadRuntime,now});
    return peer;
  }
  async function run(work) {
    if (operation || disposed) return;
    const op = new AbortController();
    operation = op;
    publish({pending:true,code:null});
    try {await work(op);}
    catch {if(!disposed) publish({status:op.signal.aborted?"READY":"ERROR",offer:null,code:null});}
    finally {
      operation = undefined;
      publish({pending:false,code:null});
    }
  }
  // Returns an admitted client, or publishes why there is none.
  async function admit(op,id,attempts) {
    publish({status:"CONNECTING"});
    const pin=await store.resolveHostPin(id);
    if(!pin){publish({status:"RECONCILIATION_REQUIRED"});return null;}
    const client=await getPeer();
    let r;
    for(let left=attempts;;left--){
      if(op.signal.aborted){publish({status:"READY"});return null;}
      r=await client.resume(pin,{signal:op.signal});
      if(r.status!=="NOT_DISCOVERABLE" || left<=1)break;
      publish({status:"SYNCING"});
      await pause(SYNC_DELAY,op.signal);
    }
    if (op.signal.aborted) { client.close(); publish({status:"READY"}); return null; }
    if (r.status!=="ADMITTED") {publish({status:r.status});return null;}
    return client;
  }
  async function connect(op,id,attempts,route,full = false) {
    const client=await admit(op,id,attempts);
    if (!client) return;
    if (!onOpen) {publish({status:"ADMITTED"});return;}
    publish({status:"OPENING"});
    let session=await client.openSession(SESSION_OPERATION, route ? {route} : null);
    // A host accepts only some screens; reaching the computer matters more.
    if (route && session.status==="SESSION_UNAVAILABLE") {
      route=null;
      session=await client.openSession(SESSION_OPERATION, null);
    }
    // The channel only had to deliver the address.
    client.close();
    if (op.signal.aborted) {publish({status:"READY"});return;}
    if (session.status!=="READY") {publish({status:session.status});return;}
    if (session.machine) {names.set(id,session.machine);await reloadMachines();}
    if (!full && framing?.allowed() && embeds(session.url)) {
      const label=snapshot.machines.find(m=>m.id===id)?.label ?? "";
      publish({status:"VIEWING",view:Object.freeze({id,label,url:session.url,route:route||null,
        generation:(snapshot.view?.generation ?? 0)+1,ready:false,lost:false})});
      return;
    }
    publish({view:null});
    onOpen(session.url);
  }
  function patchView(patch) {
    if (snapshot.view) publish({view:Object.freeze({...snapshot.view,...patch})});
  }
  // A new single-use address for the computer on screen, at the same place.
  function reopen(full) {
    const view=snapshot.view;
    if (!view) return Promise.resolve();
    patchView({lost:false});
    return run(op=>connect(op,view.id,1,view.route,full));
  }
  function leaveView() {
    if (!snapshot.view) return;
    operation?.abort();
    peer?.close();
    publish({view:null,status:"READY"});
  }
  async function changeNotifications(op,id,on) {
    if (on) {
      // Inside the tap: browsers ignore a permission request made later.
      if (!await notifications.permit()) {publish({status:"NOTIFY_BLOCKED"});return;}
    } else {
      // Local first: the person asked for silence even if the machine is off.
      await notifications.remove(id);
      await reloadMachines();
    }
    const client=await admit(op,id,1);
    if (!client) {if(!on) publish({status:"NOTIFY_OFF"});return;}
    try {
      if (!on) {await client.request(PUSH_UNSUBSCRIBE);publish({status:"NOTIFY_OFF"});return;}
      const state=await client.request(PUSH_STATE);
      if (state.status!=="ok" || typeof state.payload?.public_key!=="string") {publish({status:"NOTIFY_OUTDATED"});return;}
      const saved=await client.request(PUSH_SUBSCRIBE,await notifications.subscribe(id,state.payload.public_key));
      if (saved.status!=="ok") throw Error("subscription refused");
      publish({status:"NOTIFY_ON"});
    } catch {
      // A subscription the machine does not know would look active and stay silent.
      if (on) await notifications.remove(id).catch(()=>{});
      publish({status:on?"NOTIFY_FAILED":"NOTIFY_OFF"});
    } finally {client.close();await reloadMachines();}
  }
  async function loadOffer(value) {
    offer=await parsePairingFragment(value,origin,now());
    publish({status:"PAIR_OFFER",code:null,offer:Object.freeze({hostID:offer.endpoint.host_id,scope:offer.scope,expiresAt:offer.expiresAt})});
  }
  try {
    await reloadMachines();
    const intent = parseLaunchIntent(fragment);
    if (intent?.notifications) publish({status:"NOTIFY_HINT"});
    else if (intent) {
      // Only machines this device already trusts; anything else is ignored.
      if (snapshot.machines.some(m=>m.id===intent.open && m.enrollment==="LOCAL_APPROVED")) {
        publish({selected:intent.open});
        queueMicrotask(()=>void run(op=>connect(op,intent.open,1,intent.route)));
      }
    } else if (fragment) {
      try {await loadOffer(fragment);}
      catch {offer=undefined;publish({status:"LINK_INVALID",offer:null});}
    }
  } catch {publish({status:"ERROR",offer:null});offer=undefined;}

  return Object.freeze({
    getSnapshot:()=>snapshot,
    subscribe(fn){if(disposed)return()=>{};listeners.add(fn);return()=>listeners.delete(fn);},
    select(id){
      if(operation || disposed || snapshot.status==="ADMITTED" || offer ||
          !snapshot.machines.some(m=>m.id===id && m.enrollment==="LOCAL_APPROVED"))return;
      publish({selected:id,status:"READY"});
    },
    pair(){
      if(!offer || snapshot.status!=="PAIR_OFFER")return Promise.resolve();
      return run(async op=>{
        const trustedOffer=offer;
        offer=undefined;
        const known=trustedOffer.endpoint.host_id;
        if(snapshot.machines.some(m=>m.id===known && m.enrollment==="LOCAL_APPROVED")){
          publish({status:"ALREADY_PAIRED",offer:null,selected:known});
          return;
        }
        publish({status:"PAIRING",offer:null});
        const client=await getPeer();
        if(op.signal.aborted) {publish({status:"READY"});return;}
        const r=await client.pair(trustedOffer,{confirmed:true,signal:op.signal,
          onCode:code=>{if (!op.signal.aborted && typeof code === "string" && /^[0-9]{6}$/.test(code)) publish({status:"AWAITING_APPROVAL",code});}});
        await reloadMachines();
        const approved=r.status==="LOCAL_APPROVED";
        publish({status:op.signal.aborted && !approved ? "RECONCILIATION_REQUIRED" : r.status,selected:approved?trustedOffer.endpoint.host_id:null});
        if(approved && onOpen && !op.signal.aborted)await connect(op,trustedOffer.endpoint.host_id,SYNC_ATTEMPTS);
      });
    },
    resume(){
      const id=snapshot.selected;
      if(offer || !id || snapshot.status==="ADMITTED")return Promise.resolve();
      return run(op=>connect(op,id,1));
    },
    // Text read from the camera or pasted by the user. Returns whether it was
    // a usable pairing link, so a scanner knows when to stop.
    async readLink(text){
      if(disposed || operation || snapshot.status==="ADMITTED")return false;
      const value=pairingFragmentFromLink(text,origin);
      if(!value){publish({status:"LINK_INVALID"});return false;}
      try {await loadOffer(value);return true;}
      catch {offer=undefined;publish({status:"LINK_INVALID",offer:null});return false;}
    },
    // Local only: allows pairing again after a refused, expired or revoked
    // pairing. The host keeps its own record until its owner removes it.
    forget(id){
      if(!snapshot.machines.some(m=>m.id===id))return Promise.resolve();
      return run(async()=>{
        peer?.close();
        await notifications.remove(id).catch(()=>{});
        await store.forget(id);
        names.remove(id);
        await reloadMachines();
        publish({status:"READY"});
      });
    },
    // Call directly from the tap that asked for it.
    setNotifications(id,on){
      if(offer || snapshot.status==="ADMITTED" || !notifications.supported ||
          !snapshot.machines.some(m=>m.id===id && m.enrollment==="LOCAL_APPROVED"))return Promise.resolve();
      return run(op=>changeNotifications(op,id,on));
    },
    checkConnection(){
      if(!disposed && !operation && snapshot.status==="ADMITTED" && !peer?.active()) publish({status:"OFFLINE"});
    },
    refresh(){
      return run(async()=>{
        await reloadMachines();
        if(snapshot.status==="ADMITTED" && !peer?.active()) publish({status:"OFFLINE"});
      });
    },
    leaveView,
    reloadView(){return reopen(false);},
    openFullPage(){return reopen(true);},
    // What the framed interface says about itself. The caller checks that it
    // came from that frame; the content is still only data.
    viewMessage(note){
      if(!snapshot.view || !note || typeof note!=="object") return Promise.resolve();
      switch(note.type) {
        case "remoteconnect:ready": patchView({ready:true}); break;
        case "remoteconnect:route": if(isRoute(note.route)) patchView({ready:true,route:note.route}); break;
        case "remoteconnect:reconnect":
          if(now()-reconnectedAt<RECONNECT_EVERY) {patchView({lost:true});break;}
          reconnectedAt=now();
          return reopen(false);
        case "remoteconnect:blocked": framing?.block(); return reopen(true);
        case "remoteconnect:leave": leaveView(); break;
        case "remoteconnect:notifications": leaveView(); publish({status:"NOTIFY_HINT"}); break;
      }
      return Promise.resolve();
    },
    cancel(){
      if(disposed)return;
      if(operation){operation.abort();peer?.close();return;}
      offer=undefined;
      peer?.close();
      publish({status:"READY",offer:null,code:null});
    },
    dispose(){if(disposed)return;disposed=true;operation?.abort();peer?.close();listeners.clear();store.close();offer=undefined;},
  });
}
