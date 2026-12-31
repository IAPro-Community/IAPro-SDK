// SPDX-License-Identifier: MIT
// Chromium browsers offer installation once, as an event. It is kept so the
// person can accept it from a button, when they want to.
export function createInstallOffer(scope=globalThis) {
  let offer=null;
  const listeners=new Set();
  const set=next=>{
    if(next===offer)return;
    offer=next;
    listeners.forEach(listener=>listener());
  };
  scope.addEventListener?.("beforeinstallprompt",event=>{event.preventDefault();set(event);});
  scope.addEventListener?.("appinstalled",()=>set(null));
  return Object.freeze({
    subscribe(listener){listeners.add(listener);return ()=>listeners.delete(listener);},
    available:()=>offer!==null,
    async prompt(){
      const current=offer;
      set(null); // a browser accepts each offer only once
      await current?.prompt();
    },
  });
}
