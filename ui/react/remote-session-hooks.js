// SPDX-License-Identifier: MIT
// What the launcher does around the framed computer.
import {useEffect,useState} from "react";

const SLOW_AFTER=20000;

// Only the frame on screen, on the address the computer itself signed.
export const fromFrame=(event,frameWindow,url)=>
  Boolean(frameWindow) && event.source===frameWindow && event.origin===new URL(url).origin;

export function useFrameMessages(frame,url,controller) {
  useEffect(()=>{
    const listen=event=>{if(fromFrame(event,frame.current?.contentWindow,url))void controller.viewMessage(event.data);};
    addEventListener("message",listen);
    return ()=>removeEventListener("message",listen);
  },[frame,url,controller]);
}

// The phone keyboard shrinks only the visual viewport, so the box follows it.
export function useViewportBox(box) {
  useEffect(()=>{
    const viewport=globalThis.visualViewport;
    if(!viewport)return;
    const fit=()=>{
      if(viewport.scale>1.01)return; // zoomed by the person: leave it alone
      box.current?.style.setProperty("--iapro-view-top",viewport.offsetTop+"px");
      box.current?.style.setProperty("--iapro-view-height",viewport.height+"px");
    };
    fit();
    viewport.addEventListener("resize",fit);
    viewport.addEventListener("scroll",fit);
    return ()=>{viewport.removeEventListener("resize",fit);viewport.removeEventListener("scroll",fit);};
  },[box]);
}

// The screen stays on while someone is watching the computer.
export function useWakeLock() {
  useEffect(()=>{
    let lock,done=false;
    const hold=async()=>{
      if(done || document.visibilityState!=="visible")return;
      try {
        lock=await navigator.wakeLock?.request("screen");
        if(done)await lock?.release();
      } catch {/* the system may refuse, for example on a low battery */}
    };
    void hold();
    document.addEventListener("visibilitychange",hold);
    return ()=>{done=true;document.removeEventListener("visibilitychange",hold);lock?.release().catch(()=>{});};
  },[]);
}

// The phone's back gesture leaves the computer instead of leaving the app.
export function useBackToLeave(controller) {
  useEffect(()=>{
    history.pushState({iaproView:true},"");
    const back=()=>controller.leaveView();
    addEventListener("popstate",back);
    return ()=>removeEventListener("popstate",back);
  },[controller]);
}

export function useSlowFrame(generation,ready) {
  const [slow,setSlow]=useState(null);
  useEffect(()=>{
    if(ready)return;
    const timer=setTimeout(()=>setSlow(generation),SLOW_AFTER);
    return ()=>clearTimeout(timer);
  },[generation,ready]);
  return !ready && slow===generation;
}
