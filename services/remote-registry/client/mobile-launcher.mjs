// Product-neutral mobile launcher state. No credentials or CryptoKeys in
// snapshots. A local approval is not a verified discovery or admitted channel.
import {parsePairingFragment} from "./pairing-offer.mjs";
import {createDiscoveryClient} from "./discovery.mjs";
import {createBrowserPeerClient} from "./browser-peer.mjs";

export async function createMobileLauncher({origin, fragment, store, loadRuntime,
  now = () => Math.floor(Date.now()/1000), makePeer = createBrowserPeerClient, makeDiscovery = createDiscoveryClient}) {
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
      id:row.id, label:"Machine " + row.id.slice(0,12),
      enrollment:row.enrollment, presence:"UNKNOWN",
    })));
    publish({machines,selected:machines.some(m=>m.id===snapshot.selected && m.enrollment==="LOCAL_APPROVED") ? snapshot.selected : null});
  }
  async function getPeer() {
    if (!peer) peer = makePeer({origin,store,discovery:makeDiscovery({expectedOrigin:origin,identityStore:store}),runtime:await loadRuntime(),now});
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
  try {
    await reloadMachines();
    if (fragment) {
      offer = await parsePairingFragment(fragment,origin,now());
      publish({status:"PAIR_OFFER",offer:Object.freeze({hostID:offer.endpoint.host_id,scope:offer.scope,expiresAt:offer.expiresAt})});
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
        publish({status:"PAIRING",offer:null});
        const client=await getPeer();
        if(op.signal.aborted) {publish({status:"READY"});return;}
        const r=await client.pair(trustedOffer,{confirmed:true,signal:op.signal,
          onCode:code=>{if (!op.signal.aborted && typeof code === "string" && /^[0-9]{6}$/.test(code)) publish({status:"AWAITING_APPROVAL",code});}});
        await reloadMachines();
        publish({status:op.signal.aborted && r.status !== "LOCAL_APPROVED" ? "RECONCILIATION_REQUIRED" : r.status,selected:r.status==="LOCAL_APPROVED"?trustedOffer.endpoint.host_id:null});
      });
    },
    resume(){
      const id=snapshot.selected;
      if(offer || !id || snapshot.status==="ADMITTED")return Promise.resolve();
      return run(async op=>{
        publish({status:"CONNECTING"});
        const pin=await store.resolveHostPin(id);
        if(!pin){publish({status:"RECONCILIATION_REQUIRED"});return;}
        const client=await getPeer();
        if(op.signal.aborted){publish({status:"READY"});return;}
        const r=await client.resume(pin,{signal:op.signal});
        if (op.signal.aborted) { client.close(); publish({status:"READY"}); return; }
        publish({status:r.status});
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
