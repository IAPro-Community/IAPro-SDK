// Shared production entry source; bundle as browser ESM, leaving /assets/*
// imports external. No runtime dependency on a CDN or product repository.
import {createElement as h} from "react";
import {createRoot} from "react-dom/client";
import {RemoteMobileLauncher} from "./remote-mobile.js";
import {mobileLocale} from "./remote-mobile-locales.js";
import {createInstallOffer} from "./remote-install.js";

// Listening starts with the module: the browser may offer before mounting ends.
const install=createInstallOffer();

// Machine names only label this device's own list. Storage may be blocked;
// the list then falls back to the machine identifier.
const nameKey=id=>"iapro-connect-machine-name:"+id;
const guarded=work=>{try{return work();}catch{return "";}};
const names=Object.freeze({
  get:id=>guarded(()=>localStorage.getItem(nameKey(id))??""),
  set:(id,name)=>guarded(()=>localStorage.setItem(nameKey(id),name)),
  remove:id=>guarded(()=>localStorage.removeItem(nameKey(id))),
});

// A browser that refused the framed computer is not asked again for a while;
// after that an update may have changed its mind.
const fullPageKey="iapro-connect-full-page", askAgainAfter=30*24*60*60*1000;
const framing=Object.freeze({
  allowed:()=>Date.now()-Number(guarded(()=>localStorage.getItem(fullPageKey))||0)>askAgainAfter,
  block:()=>guarded(()=>localStorage.setItem(fullPageKey,String(Date.now()))),
});

export async function mount({config,fragment,loadRuntime}) {
  const {openRemoteIdentityStore}=await import("/assets/identity-store.mjs");
  const {createMobileLauncher}=await import("/assets/mobile-launcher.mjs");
  const {createNotifications}=await import("/assets/notifications.mjs");
  const store=await openRemoteIdentityStore(config.origin);
  let controller;
  try {
    const locale=mobileLocale(navigator.languages);
    controller=await createMobileLauncher({origin:config.origin,fragment,store,loadRuntime,names,framing,
      notifications:createNotifications({language:locale.lang}),
      onOpen:url=>location.assign(url)});
    document.documentElement.lang=locale.lang;
    const standalone=matchMedia("(display-mode: standalone)").matches || navigator.standalone===true;
    const root=createRoot(document.getElementById("root"));
    root.render(h(RemoteMobileLauncher,{controller,productName:config.productName,
      copy:locale.copy,standalone,install,
      installForNotifications:!standalone && /iPhone|iPad|iPod/.test(navigator.userAgent)}));
    // Poll only local state to observe channel closure, not the registry.
    const timer=setInterval(()=>controller.checkConnection(),2000);
    addEventListener("pagehide",()=>{clearInterval(timer);controller.dispose();root.unmount();},{once:true});
    // A notification or link may reuse this page, changing only the fragment.
    addEventListener("hashchange",()=>{if(location.hash)location.reload();});
    // A restored bfcache page has no live controller. Reload the stable URL.
    addEventListener("pageshow",event=>{if(event.persisted)location.reload();});
  } catch(error) {
    controller?.dispose();
    store.close();
    throw error;
  }
}
