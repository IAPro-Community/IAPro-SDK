// Product-neutral mobile launcher state. No credentials or CryptoKeys in
// snapshots. A local approval is not a verified discovery or admitted channel.
import {parsePairingFragment,pairingFragmentFromLink} from "./pairing-offer.mjs";
import {createDiscoveryClient} from "./discovery.mjs";
import {createBrowserPeerClient} from "./browser-peer.mjs";

// Product operation that returns a single-use address of the host interface.
const SESSION_OPERATION = "session.open";
// A device approved seconds ago may not be in the registry yet. Ask again a
// few times, well below the registry rate limit.
const SYNC_ATTEMPTS = 12, SYNC_DELAY = 2500;
const noNames = Object.freeze({get:()=>"",set(){},remove(){}});
const wait = (ms,signal) => new Promise((resolve,reject)=>{
  const timer = setTimeout(resolve,ms);
  signal.addEventListener("abort",()=>{clearTimeout(timer);reject(Error("canceled"));},{once:true});
});

// onOpen receives the verified address of the host interface. Without it the
// launcher stops at the admitted channel.
export async function createMobileLauncher({origin, fragment, store, loadRuntime, onOpen,
  names = noNames, pause = wait, now = () => Math.floor(Date.now()/1000), makePeer = createBrowserPeerClient, makeDiscovery = createDiscoveryClient}) {
  const listeners = new Set();
  let snapshot = Object.freeze({status:"READY", machines:Object.freeze([]), offer:null, code:null, selected:null, pending:false});
  let offer, peer, operation, disposed = false;
  function publish(patch) {
    if (disposed) return;
    snapshot = Object.freeze({...snapshot,...patch});
    for (const fn of [...listeners]) {try {fn();} catch {/* view failure */}}
  }
  async function reloadMachines() {
    const rows = await store.listMachines();
    const machines = Object.freeze(rows.map(row => Object.freeze({
      id:row.id, label:names.get(row.id) || row.id.slice(0,12),
      enrollment:row.enrollment, presence:"UNKNOWN",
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
  async function connect(op,id,attempts) {
    publish({status:"CONNECTING"});
    const pin=await store.resolveHostPin(id);
    if(!pin){publish({status:"RECONCILIATION_REQUIRED"});return;}
    const client=await getPeer();
    let r;
    for(let left=attempts;;left--){
      if(op.signal.aborted){publish({status:"READY"});return;}
      r=await client.resume(pin,{signal:op.signal});
      if(r.status!=="NOT_DISCOVERABLE" || left<=1)break;
      publish({status:"SYNCING"});
      await pause(SYNC_DELAY,op.signal);
    }
    if (op.signal.aborted) { client.close(); publish({status:"READY"}); return; }
    if (r.status!=="ADMITTED" || !onOpen) {publish({status:r.status});return;}
    publish({status:"OPENING"});
    const session=await client.openSession(SESSION_OPERATION);
    // The channel only had to deliver the address.
    client.close();
    if (op.signal.aborted) {publish({status:"READY"});return;}
    if (session.status!=="READY") {publish({status:session.status});return;}
    if (session.machine) {names.set(id,session.machine);await reloadMachines();}
    onOpen(session.url);
  }
  async function loadOffer(value) {
    offer=await parsePairingFragment(value,origin,now());
    publish({status:"PAIR_OFFER",code:null,offer:Object.freeze({hostID:offer.endpoint.host_id,scope:offer.scope,expiresAt:offer.expiresAt})});
  }
  try {
    await reloadMachines();
    if (fragment) {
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
        await store.forget(id);
        names.remove(id);
        await reloadMachines();
        publish({status:"READY"});
      });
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
